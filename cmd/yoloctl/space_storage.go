package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxcache"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/spacetelemetry"
	"github.com/leogr/yoloctl/internal/storagegc"
	"github.com/leogr/yoloctl/internal/timefmt"
	"github.com/spf13/cobra"
)

// spaceStorageMethod is the read behind `space storage` and the space view's
// system disk details. It takes no lock and never changes anything.
const spaceStorageMethod = "space.storage"

// spaceStorageTimeout bounds one measurement inside the VM, below the space
// view's popup deadline. containerd walks only the boxes' writable layers.
const spaceStorageTimeout = time.Minute

// Disposable runtime directories on the system disk, beside the snapshots.
const (
	containerdContentDir = "/var/lib/containerd/io.containerd.content.v1.content"
	buildkitStateDir     = "/var/lib/buildkit"
)

// storageDisk is one filesystem. Used counts the filesystem reserve, as the
// space view's gauges do.
type storageDisk struct {
	Total uint64 `json:"total"`
	Free  uint64 `json:"free"`
	Used  uint64 `json:"used"`
}

// storageBox is one container's writable layer: everything the box wrote
// outside its mounts, stopped containers included.
type storageBox struct {
	Name       string           `json:"name"`
	Container  string           `json:"container"`
	Running    bool             `json:"running"`
	Declared   bool             `json:"declared"` // a box of this space, not another container
	Bytes      *uint64          `json:"bytes"`    // nil means unmeasured or shared, never zero
	SharedWith string           `json:"shared_with,omitempty"`
	Cache      *storageBoxCache `json:"cache,omitempty"`
}

// storageBoxCache is separate from the writable layer. Missing Bytes means
// not measured unless InLayer explicitly identifies an older unbound box.
type storageBoxCache struct {
	Bytes   *uint64 `json:"bytes"`
	InLayer bool    `json:"in_layer"`
}

// storageImages is unpacked image layers plus the downloaded and built
// blobs they came from.
type storageImages struct {
	Bytes  uint64 `json:"bytes"`
	Layers uint64 `json:"layers"`
	Blobs  uint64 `json:"blobs"`
}

// storageBuild is BuildKit's cache: its snapshots in containerd (it runs the
// containerd worker) and its own state directory.
type storageBuild struct {
	Bytes     uint64 `json:"bytes"`
	Snapshots uint64 `json:"snapshots"`
	State     uint64 `json:"state"`
}

type storageError struct {
	Item   string `json:"item"`
	Reason string `json:"reason"`
}

// storageReport partitions the system disk. Each snapshot is counted once,
// so boxes + separate caches + images + buildkit + other == system.used. An unavailable part
// is null with its reason in errors; other is then null too, never a
// remainder that silently absorbs it.
type storageReport struct {
	BuildReserve *storageBuildReserve `json:"build_reserve"`
	MeasuredAt   time.Time            `json:"measured_at"`
	System       *storageDisk         `json:"system"`
	Data         *storageDisk         `json:"data"`
	Boxes        []storageBox         `json:"boxes"`
	Images       *storageImages       `json:"images"`
	BuildKit     *storageBuild        `json:"buildkit"`
	Other        *uint64              `json:"other"`
	Errors       []storageError       `json:"errors"`
}

// storageSource reads the VM. Its functions are replaceable so the
// partition can be tested without one.
type storageSource struct {
	reserve       func() buildReserveRead
	dataMount     string
	statfs        func(string) (spacetelemetry.Usage, error)
	declared      func() ([]string, error)
	containers    func(context.Context) ([]container.Container, error)
	snapshotKeys  func(context.Context, []string) (map[string]string, error)
	snapshotUsage func(context.Context, string) (uint64, error)
	snapshots     func(context.Context) (map[string]uint64, error)
	dirUsage      func(context.Context, string) (uint64, error)
	cacheBound    func(context.Context, storageBox) (bool, error)
}

func nativeStorageSource(space string) storageSource {
	c := container.NewWithOutput(space, io.Discard, io.Discard)
	dataMount := ""
	if current := spaceenv.Current(); current != nil {
		dataMount = current.DiskMount
	}
	return storageSource{
		reserve:       func() buildReserveRead { return readBuildReserve(space) },
		dataMount:     dataMount,
		statfs:        spacetelemetry.StatfsUsage,
		declared:      func() ([]string, error) { return agentbox.ListNames(space) },
		containers:    func(ctx context.Context) ([]container.Container, error) { return c.List(ctx, "") },
		snapshotKeys:  c.ContainerSnapshots,
		snapshotUsage: c.SnapshotUsage,
		snapshots:     c.SnapshotUsages,
		dirUsage:      diskUsage,
		cacheBound: func(ctx context.Context, box storageBox) (bool, error) {
			details, err := c.Inspect(ctx, box.Name)
			if err != nil {
				return false, err
			}
			if box.Container == "" || !strings.HasPrefix(details.ID, box.Container) {
				return false, errors.New("container changed while measuring its cache")
			}
			return agentbox.CacheBound(box.Name, details)
		},
	}
}

func storageDiskOf(u spacetelemetry.Usage) *storageDisk {
	return &storageDisk{Total: u.Total, Free: min(u.Free, u.Total), Used: u.Used()}
}

func collectSpaceStorage(ctx context.Context, src storageSource, now time.Time) *storageReport {
	ctx, cancel := context.WithTimeout(ctx, spaceStorageTimeout)
	defer cancel()
	r := &storageReport{MeasuredAt: now.UTC(), Boxes: []storageBox{}, Errors: []storageError{}}
	fail := func(item string, err error) { r.Errors = append(r.Errors, storageError{item, err.Error()}) }
	if u, err := src.statfs("/"); err != nil {
		fail("system", err)
	} else {
		r.System = storageDiskOf(u)
	}
	reserve := buildReserveRead{}
	if src.reserve != nil {
		reserve = src.reserve()
	} else {
		reserve.Reserve, _ = storagegc.ParseReserve(nil)
	}
	if reserve.Err != nil {
		fail("build reserve", fmt.Errorf("%s: %w", reserve.description(), reserve.Err))
	}
	if r.System != nil {
		r.BuildReserve = reserve.report(storagegc.Disk{Total: r.System.Total, Available: r.System.Free})
	}
	if src.dataMount == "" {
		fail("data", errors.New("data disk mount unknown"))
	} else if u, err := src.statfs(src.dataMount); err != nil {
		fail("data", err)
	} else {
		r.Data = storageDiskOf(u)
	}

	complete := true
	owned := map[string]bool{}
	boxesKnown, allKeyed := false, true
	if containers, err := src.containers(ctx); err != nil {
		fail("boxes", err)
	} else if keys, err := src.snapshotKeys(ctx, containerNames(containers)); err != nil {
		fail("boxes", err)
	} else {
		boxesKnown = true
		declared := map[string]bool{}
		// Declarations only label containers; they never change the sums.
		if names, err := src.declared(); err != nil {
			fail("declarations", err)
			if src.cacheBound != nil {
				complete = false
			}
		} else {
			for _, n := range names {
				declared[n] = true
			}
		}
		pending := map[string]bool{}
		for _, c := range containers {
			if key, ok := container.SnapshotFor(keys, c.ID); ok {
				pending[key] = true
			}
		}
		cachePending := 0
		if src.cacheBound != nil {
			for _, c := range containers {
				if declared[c.Name] {
					cachePending++
				}
			}
		}
		counted := map[string]string{}
		for _, c := range containers {
			box := storageBox{Name: c.Name, Container: c.ID, Running: strings.HasPrefix(c.Status, "Up"), Declared: declared[c.Name]}
			key, ok := container.SnapshotFor(keys, c.ID)
			if !ok {
				fail("box "+c.Name, errors.New("no overlayfs writable layer found"))
				complete, allKeyed = false, false
				r.Boxes = append(r.Boxes, box)
				continue
			}
			owned[key] = true
			if first, shared := counted[key]; shared {
				box.SharedWith = first
				r.Boxes = append(r.Boxes, box)
				continue
			}
			counted[key] = c.Name
			// Give each unique layer a share of what remains, reserving one
			// share for global image/cache observations and response delivery.
			deadline, _ := ctx.Deadline()
			budget := max(time.Duration(0), time.Until(deadline)/time.Duration(len(pending)+cachePending+1))
			measureCtx, stop := context.WithTimeout(ctx, budget)
			var size uint64
			var err error
			if measureCtx.Err() != nil {
				err = measureCtx.Err()
			} else {
				size, err = src.snapshotUsage(measureCtx, key)
			}
			stop()
			delete(pending, key)
			if err != nil {
				fail("box "+c.Name, err)
				complete = false
			} else {
				box.Bytes = &size
			}
			r.Boxes = append(r.Boxes, box)
		}
		slices.SortStableFunc(r.Boxes, func(a, b storageBox) int {
			if a.Bytes == nil && b.Bytes != nil {
				return 1
			}
			if a.Bytes != nil && b.Bytes == nil {
				return -1
			}
			if a.Bytes != nil && b.Bytes != nil && *a.Bytes != *b.Bytes {
				if *a.Bytes > *b.Bytes {
					return -1
				}
				return 1
			}
			return strings.Compare(a.Name, b.Name)
		})
	}
	if !boxesKnown {
		complete = false
	}

	// Measure separately bound cache trees before the global walks, sharing
	// the remaining budget. Unknown cache bytes must not enter the remainder.
	if src.cacheBound != nil {
		pending := 0
		for _, box := range r.Boxes {
			if box.Declared {
				pending++
			}
		}
		for i := range r.Boxes {
			box := &r.Boxes[i]
			if !box.Declared {
				continue
			}
			box.Cache = &storageBoxCache{}
			deadline, _ := ctx.Deadline()
			budget := max(time.Duration(0), time.Until(deadline)/time.Duration(pending+1))
			measureCtx, stop := context.WithTimeout(ctx, budget)
			bound, err := src.cacheBound(measureCtx, *box)
			if err == nil {
				if !bound {
					box.Cache.InLayer = true
				} else {
					var path string
					path, err = boxcache.Path(box.Name)
					if err == nil {
						var size uint64
						size, err = src.dirUsage(measureCtx, path)
						if err == nil {
							box.Cache.Bytes = &size
						}
					}
				}
			}
			stop()
			pending--
			if err != nil {
				fail("box "+box.Name+" caches", err)
				complete = false
			}
		}
	}

	// A global scan can still be slow; it no longer consumes the budget
	// before containers have been keyed and independently measured.
	var usages map[string]uint64
	err := ctx.Err()
	if err == nil {
		usages, err = src.snapshots(ctx)
	}
	if err != nil {
		fail("snapshots", err)
		complete = false
	}
	dirUsage := func(path string) (uint64, error) {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		return src.dirUsage(ctx, path)
	}
	blobs, blobsErr := dirUsage(containerdContentDir)
	if blobsErr != nil {
		fail("images", blobsErr)
		complete = false
	}
	state, stateErr := dirUsage(buildkitStateDir)
	if stateErr != nil {
		fail("buildkit", stateErr)
		complete = false
	}
	// Without the containers' keys, a writable layer would be counted as
	// build cache; leave both unavailable instead.
	if usages != nil && boxesKnown {
		var layers, cache uint64
		for key, size := range usages {
			switch {
			case owned[key]:
			case strings.HasPrefix(key, "sha256:"): // committed image layers are named by ChainID
				layers += size
			default: // BuildKit records, views and transient unpacks
				cache += size
			}
		}
		if blobsErr == nil {
			r.Images = &storageImages{Bytes: layers + blobs, Layers: layers, Blobs: blobs}
		}
		// An unkeyed container's layer would land in the build cache.
		if stateErr == nil && allKeyed {
			r.BuildKit = &storageBuild{Bytes: cache + state, Snapshots: cache, State: state}
		}
	}
	if complete && r.System != nil && r.Images != nil && r.BuildKit != nil {
		sum := r.Images.Bytes + r.BuildKit.Bytes
		for _, b := range r.Boxes {
			if b.Bytes != nil {
				sum += *b.Bytes
			}
			if b.Cache != nil && b.Cache.Bytes != nil {
				sum += *b.Cache.Bytes
			}
		}
		// Parts measured a moment apart can exceed the filesystem's total
		// while files change; the remainder is then nothing, not negative.
		other := r.System.Used - min(sum, r.System.Used)
		r.Other = &other
	}
	return r
}

func containerNames(cs []container.Container) []string {
	out := make([]string, 0, len(cs))
	for _, c := range cs {
		out = append(out, c.Name)
	}
	return out
}

var storageViewSource = nativeStorageSource

func runSpaceStorageView(ctx context.Context, space string, out io.Writer) error {
	report := collectSpaceStorage(ctx, storageViewSource(space), time.Now())
	if err := ctx.Err(); err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(report)
}

func newSpaceStorageCmd() *cobra.Command {
	var asJSON bool
	var disk string
	cmd := &cobra.Command{
		Use:   "storage [SPACE]",
		Short: "Show what fills the VM's system and data disks",
		Long: `Measures the space's two VM disks and what fills the system disk.
With --disk data it measures only what fills the data disk instead.

The system disk holds boxes, images and build caches: the guest OS, image
layers, BuildKit's cache and every box's own files (its home, /tmp, /var/tmp
and anything else written outside its mounts). It is rebuilt with the VM.
The data disk holds accounts and box settings and is kept across VM rebuilds.

Build admission requires min(20% of the system disk, storage.build_reserve_max),
whose default cap is 10GiB. Change it on a running space with:

  yoloctl space storage set dev --build-reserve-max 12GiB

Use none for uncapped 20%, or 0GiB for no free-space admission reserve.
Cleanup still starts below 20%, and its failures/cancellation still refuse
the build. This is not a quota and does not limit writes inside boxes.

Each box's writable layer is measured by containerd, stopped boxes included.
Its caches row measures the whole VM-local directory bound at
/home/sandbox/.cache, on its mount. Older boxes say "in the layer" without
the bind. Failed reads say "not measured" and leave the remainder unavailable.
Boxes are measured before global image/cache totals, each within its share of
the time budget. Completed measurements remain visible if another walk is slow;
unmeasured boxes say unavailable, and shared layers are counted once.
The rest is image layers and their downloaded blobs, BuildKit's cache, and
"guest OS and other" (the remainder, including the filesystem reserve and
ephemeral workdirs). A part that cannot be measured is reported as
unavailable rather than folded into the remainder.

--disk data ranks what fills the data disk: one row per account and agent
whose native state is on it, whether or not a box uses it now, then the
declarations (space, box and account settings) and "other data and
filesystem reserve" (controller records, other files and ext4 overhead).
It counts allocated blocks without following symlinks or leaving the disk.
A file linked from two accounts counts once, for the first in name order
whose measurement finished. It runs no container or BuildKit inventory.
A part that cannot be measured says why; the remainder is then unavailable.

Use the tool's cache command in the box that owns the bytes, for example:

  yoloctl box exec BOX -- go clean -cache
  yoloctl box exec BOX -- go clean -modcache
  yoloctl box exec BOX -- npm cache clean --force
  yoloctl box exec BOX -- python3 -m pip cache purge

These remove rebuildable caches; later builds may rebuild or download again.
The tool must be installed and its cache path allowed by the box's policy.
For a box with a separate /home/sandbox/.cache bind, stop it and use
  yoloctl box cache clear BOX
Ordinary recreate keeps that separate cache; only explicit
  yoloctl box recreate --clear-cache BOX
clears it while recreating. Caches inside an older box's writable layer still
require the tool command or recreation; clearing a separate cache does not
remove files from the layer.
Removing files inside a box, recreating a box, or yoloctl image prune can
also free space. Recreate discards all files in the container's writable
layer, not just caches; preserve anything needed outside bind mounts first.
The space view warns
below 4 GiB free (15% of a smaller disk) or from 85% used, and marks the disk
critical below 2 GiB (10%) or from 95%.

  yoloctl space storage
  yoloctl space storage dev --json
  yoloctl space storage dev --disk data`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if operator, err := loadOperatorClient(); err != nil {
				return err
			} else if operator != nil {
				return asUserError(errors.New("box operator cannot read space storage"))
			}
			space, err := resolveSpacePositional(args)
			if err != nil {
				return err
			}
			if disk != "system" && disk != spaceStorageDataDisk {
				return asUserError(fmt.Errorf("--disk must be system or data, not %q", disk))
			}
			ctx := cmd.Context()
			boot, err := checkControllerSpace(ctx, space)
			if err != nil {
				return err
			}
			if disk == spaceStorageDataDisk {
				var report dataStorageReport
				flags := map[string][]string{spaceStorageDiskFlag: {spaceStorageDataDisk}}
				err = controllerJSON(ctx, boot, spaceStorageMethod, nil, flags, &report, cmd.ErrOrStderr())
				if cause := ctx.Err(); cause != nil {
					return cause
				}
				if err != nil {
					return err
				}
				if asJSON {
					enc := json.NewEncoder(cmd.OutOrStdout())
					enc.SetIndent("", "  ")
					return enc.Encode(report)
				}
				return writeDataStorage(cmd.OutOrStdout(), space, &report, time.Now())
			}
			var report storageReport
			err = controllerJSON(ctx, boot, spaceStorageMethod, nil, nil, &report, cmd.ErrOrStderr())
			if cause := ctx.Err(); cause != nil {
				return cause
			}
			if err != nil {
				return err
			}
			if asJSON {
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent("", "  ")
				return enc.Encode(report)
			}
			return writeSpaceStorage(cmd.OutOrStdout(), space, &report, time.Now())
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "Emit JSON instead of the human-readable view")
	cmd.Flags().StringVar(&disk, "disk", "system", "Disk to break down: system or data")
	cmd.AddCommand(newSpaceStorageSetCmd())
	return cmd
}

func writeSpaceStorage(w io.Writer, space string, r *storageReport, now time.Time) error {
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	disk := func(label string, d *storageDisk, about string) {
		if d == nil || d.Total == 0 {
			_, _ = fmt.Fprintf(tw, "%s\tunavailable\t%s\n", label, about)
			return
		}
		u := spacetelemetry.Usage{Total: d.Total, Free: d.Free}
		mark := ""
		switch u.Pressure() {
		case spacetelemetry.DiskWarn:
			mark = "  ⚠ low"
		case spacetelemetry.DiskCritical:
			mark = "  ✖ almost full"
		}
		_, _ = fmt.Fprintf(tw, "%s\t%s of %s used, %s free (%.0f%%)%s\t%s\n", label, humanBytes(d.Used), humanBytes(d.Total), humanBytes(d.Free),
			100*float64(d.Used)/float64(d.Total), mark, about)
	}
	_, _ = fmt.Fprintf(tw, "SPACE\t%s\n", space)
	disk("SYSTEM DISK", r.System, "boxes, images, build caches")
	disk("DATA DISK", r.Data, "accounts & box settings (kept across VM rebuilds)")
	_, _ = fmt.Fprintf(tw, "BUILD RESERVE\t%s\n", describeBuildReserve(r.BuildReserve))
	_, _ = fmt.Fprintln(tw)
	_, _ = fmt.Fprintln(tw, "SYSTEM DISK\tSIZE\tWHAT")
	labelled := !slices.ContainsFunc(r.Errors, func(e storageError) bool { return e.Item == "declarations" })
	for _, b := range r.Boxes {
		what := "box"
		switch {
		case !labelled:
			what = "container"
		case !b.Declared:
			what = "container (not a box of this space)"
		}
		if b.Running {
			what += ", running"
		} else {
			what += ", stopped"
		}
		size := "unavailable"
		if b.Bytes != nil {
			size = humanBytes(*b.Bytes)
		} else if b.SharedWith != "" {
			size = "shared"
			what += "; counted with " + b.SharedWith
		}
		_, _ = fmt.Fprintf(tw, "  %s\t%s\t%s\n", b.Name, size, what)
		if b.Cache != nil {
			cacheSize := "not measured"
			cacheWhat := b.Name + "; separate cache kept on recreate"
			if b.Cache.InLayer {
				cacheWhat = b.Name + "; included in writable layer"
				cacheSize = "in the layer"
			} else if b.Cache.Bytes != nil {
				cacheSize = humanBytes(*b.Cache.Bytes)
			}
			_, _ = fmt.Fprintf(tw, "    caches\t%s\t%s\n", cacheSize, cacheWhat)
		}
	}
	if r.Images != nil {
		_, _ = fmt.Fprintf(tw, "  images\t%s\tlayers %s, downloaded blobs %s\n", humanBytes(r.Images.Bytes), humanBytes(r.Images.Layers), humanBytes(r.Images.Blobs))
	} else {
		_, _ = fmt.Fprintf(tw, "  images\tunavailable\t\n")
	}
	if r.BuildKit != nil {
		_, _ = fmt.Fprintf(tw, "  build cache\t%s\tBuildKit\n", humanBytes(r.BuildKit.Bytes))
	} else {
		_, _ = fmt.Fprintf(tw, "  build cache\tunavailable\t\n")
	}
	if r.Other != nil {
		_, _ = fmt.Fprintf(tw, "  guest OS and other\t%s\tremainder, filesystem reserve included\n", humanBytes(*r.Other))
	} else {
		_, _ = fmt.Fprintf(tw, "  guest OS and other\tunavailable\tnot every part could be measured\n")
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	for _, e := range r.Errors {
		_, _ = fmt.Fprintf(w, "unavailable: %s: %s\n", e.Item, e.Reason)
	}
	_, err := fmt.Fprintf(w, "cache remedies: %s\nmeasured %s\n", storageCacheRemedy(space), timefmt.Clock(r.MeasuredAt.Local(), now, "15:04:05"))
	return err
}
