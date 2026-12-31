package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentboximage"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/imagename"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/storagegc"
	"github.com/leogr/yoloctl/internal/vm/guest"
)

type gcImageClient interface {
	ImagesList(context.Context, string) ([]container.Image, error)
	InspectImages(context.Context, []string) ([]container.ImageDetails, error)
	ListAllFull(context.Context) ([]container.Container, error)
	Inspect(context.Context, string) (*container.Details, error)
	SnapshotParent(context.Context, string) (string, error)
	NativeImageReferences(context.Context, string) (container.NativeImageReference, error)
	ImageRemove(context.Context, string) error
}

func declaredImageReferences(space string) ([]string, error) {
	names, err := agentbox.ListNames(space)
	if err != nil {
		return nil, err
	}
	refs := []string{agentboximage.RefAgentbox}
	for _, name := range names {
		cfg, err := agentbox.Load(space, name)
		if err != nil {
			return nil, fmt.Errorf("load box %s: %w", name, err)
		}
		resolved, _, err := agentbox.ResolvedImage(cfg)
		if err != nil {
			return nil, fmt.Errorf("resolve box %s: %w", name, err)
		}
		refs = append(refs, cfg.Image, resolved)
	}
	return refs, nil
}

// collectImages obtains every declaration and container identity before any
// removal. Callers hold the native space lock, including manual image prune.
func collectImages(ctx context.Context, c gcImageClient, refs []string, out io.Writer, dryRun bool, imageLevel slog.Level, legacyAliases ...string) (int, error) {
	eligibleLegacy := map[string]bool{}
	for _, alias := range legacyAliases {
		name := strings.TrimPrefix(alias, "docker.io/")
		id := name[strings.LastIndex(name, "/")+1:]
		if len(id) != 64 || !imagename.IsPrepared(name, id) || strings.Trim(id, "0123456789abcdef") != "" {
			return 0, fmt.Errorf("invalid legacy cleanup alias %q", alias)
		}
		eligibleLegacy[name+":latest"] = true
	}
	boxes, err := c.ListAllFull(ctx) // includes stopped and non-yoloctl containers
	if err != nil {
		return 0, fmt.Errorf("inventory containers: %w", err)
	}
	parents := map[string]bool{}
	for _, box := range boxes {
		if box.Name == "" {
			native, err := c.NativeImageReferences(ctx, box.ID)
			if err != nil {
				return 0, fmt.Errorf("container inventory has an unnamed entry (ID %q): %w", box.ID, err)
			}
			if native.Image != "" {
				refs = append(refs, native.Image)
			}
			if native.Digest != "" {
				if !storagegc.IsDigestID(native.Digest) {
					return 0, fmt.Errorf("cannot identify image used by container %s", box.ID)
				}
				refs = append(refs, native.Digest)
			}
			if native.SnapshotParent != nil {
				parent := *native.SnapshotParent
				if parent != "" && !storagegc.IsDigestID(parent) {
					return 0, fmt.Errorf("container %s has an unknown snapshot parent", box.ID)
				}
				parents[parent] = true
			}
			continue
		}
		details, err := c.Inspect(ctx, box.Name)
		if err != nil {
			return 0, err
		}
		if details == nil || details.Image == "" {
			return 0, fmt.Errorf("cannot identify image used by container %s", box.Name)
		}
		refs = append(refs, details.Image)
		if storagegc.IsDigestID(details.ImageID) {
			refs = append(refs, details.ImageID)
		} else {
			parent, err := c.SnapshotParent(ctx, box.Name)
			if err != nil {
				return 0, fmt.Errorf("inspect snapshot for container %s: %w", box.Name, err)
			}
			if parent != "" && !storagegc.IsDigestID(parent) {
				return 0, fmt.Errorf("container %s has an unknown snapshot parent", box.Name)
			}
			parents[parent] = true
		}
	}
	listed, err := c.ImagesList(ctx, "")
	if err != nil {
		return 0, err
	}
	var tagged []container.Image
	var imageRefs []string
	for _, img := range listed {
		if img.Repository == "" || img.Tag == "" || img.ID == "" {
			return 0, fmt.Errorf("incomplete image inventory")
		}
		if img.Repository == "<none>" || img.Tag == "<none>" {
			continue
		}
		tagged = append(tagged, img)
		imageRefs = append(imageRefs, img.Repository+":"+img.Tag)
	}
	details, err := c.InspectImages(ctx, imageRefs)
	if err != nil {
		return 0, err
	}
	if len(details) != len(tagged) {
		return 0, fmt.Errorf("incomplete image inspection")
	}
	var images []storagegc.Image
	managed := 0
	for i, img := range tagged {
		ref := img.Repository + ":" + img.Tag
		detail := details[i]
		if len(parents) > 0 {
			if detail.RootFS.Type != "layers" {
				return 0, fmt.Errorf("image %s has unknown rootfs metadata", ref)
			}
			chain, err := storagegc.ChainID(detail.RootFS.Layers)
			if err != nil {
				return 0, err
			}
			if parents[chain] {
				refs = append(refs, detail.ID)
			}
		}
		isManaged := imagename.IsComposed(img.Repository) && detail.Config.Labels["yoloctl.kind"] == "composed"
		isManaged = isManaged || eligibleLegacy[strings.TrimPrefix(ref, "docker.io/")]
		if isManaged {
			managed++
		}
		// nerdctl may return only the inspected tag in RepoTags. Inventory
		// foreign aliases too, so their protected IDs retain composed tags.
		images = append(images, storagegc.Image{Ref: ref, ID: detail.ID,
			Names:   append(detail.RepoTags, detail.RepoDigests...),
			Managed: isManaged})
	}
	remove, err := storagegc.Plan(images, refs)
	if err != nil {
		return 0, err
	}
	removed := 0
	for _, ref := range remove {
		if dryRun {
			_, _ = fmt.Fprintf(out, "would remove %s\n", ref)
			continue
		}
		if err := c.ImageRemove(ctx, ref); err != nil {
			return removed, fmt.Errorf("remove image %s: %w", ref, err)
		}
		removed++
		if eligibleLegacy[strings.TrimPrefix(ref, "docker.io/")] {
			cliLog(imageLevel, logging.Storage, "removed unreferenced legacy prepared image %s", ref)
		} else {
			cliLog(imageLevel, logging.Storage, "removed unreferenced composed image %s", ref)
		}
	}
	if dryRun {
		_, _ = fmt.Fprintf(out, "would prune %d composed image(s); kept %d. No images removed.\n", len(remove), managed-len(remove))
	}
	return removed, nil
}

type storageCollector struct {
	space   string
	disk    func() (storagegc.Disk, error)
	reserve func() buildReserveRead
	images  func(context.Context, []string) (int, error)
	cache   func(context.Context, uint64) error
}

// Automatic cleanup can finish before the first box is declared. Keep the
// images shipped on the current media even then. Explicit prune remains
// independent of the media.
func automaticImageReferences(ctx context.Context, space string, extra []string, seedIDs func(context.Context) ([]string, error)) ([]string, error) {
	refs, err := declaredImageReferences(space)
	if err != nil {
		return nil, err
	}
	ids, err := seedIDs(ctx)
	if err != nil {
		return nil, fmt.Errorf("inventory offline box images: %w", err)
	}
	refs = append(refs, extra...)
	return append(refs, ids...), nil
}

func nativeStorageCollector(space string, out io.Writer, legacyAliases ...string) storageCollector {
	return storageCollector{
		space:   space,
		disk:    storagegc.RootDisk,
		reserve: func() buildReserveRead { return readBuildReserve(space) },
		images: func(ctx context.Context, extra []string) (int, error) {
			refs, err := automaticImageReferences(ctx, space, extra, guest.SeedImageIDs)
			if err != nil {
				return 0, err
			}
			// Build preflight can run inside an operation with structured stdout.
			// Route nerdctl removal output through the same diagnostic stream.
			return collectImages(ctx, container.NewWithOutput(space, out, out), refs, out, false, slog.LevelDebug, legacyAliases...)
		},
		cache: func(ctx context.Context, keep uint64) error {
			if current := spaceenv.Current(); current != nil && current.ServiceManager == "microvm" {
				// A lazy builder with no socket cannot hold reclaimable leases.
				// Cache maintenance must not boot the daemon just to prune it.
				if _, err := os.Lstat("/run/buildkit/buildkitd.sock"); errors.Is(err, os.ErrNotExist) {
					return nil
				} else if err != nil {
					return err
				}
			}
			cmd := exec.CommandContext(ctx, "buildctl", "prune", "--all", "--keep-storage", strconv.FormatUint(keep/1_000_000, 10))
			// BuildKit's byte totals include shared data. Report measured free
			// space instead; do not imply that its output is physical recovery.
			cmd.Stdout, cmd.Stderr = io.Discard, out
			return cmd.Run()
		},
	}
}

func (c storageCollector) collect(ctx context.Context, extra []string) (int, error) {
	before, err := c.disk()
	if err != nil {
		return 0, err
	}
	removed, err := c.images(ctx, extra)
	if err != nil {
		return removed, cleanupRemovalError(removed, fmt.Errorf("storage cleanup stopped: %w", err))
	}
	if removed == 0 && !before.Low() {
		return 0, nil
	}
	keep := before.CacheBudget()
	if before.Low() {
		keep = 0 // pressure pass may drop all unused cache, never live resources
	}
	if err := c.cache(ctx, keep); err != nil {
		return removed, cleanupRemovalError(removed, fmt.Errorf("prune unused build cache: %w", err))
	}
	after, err := c.disk()
	if err != nil {
		return removed, cleanupRemovalError(removed, err)
	}
	cliInfo(logging.Storage, "storage cleanup: %d obsolete image(s) removed; root free %.1f GiB (was %.1f GiB)", removed, gib(after.Available), gib(before.Available))
	return removed, nil
}

func cleanupRemovalError(removed int, err error) error {
	switch removed {
	case 0:
		return err
	case 1:
		return fmt.Errorf("%w (1 image already removed)", err)
	default:
		return fmt.Errorf("%w (%d images already removed)", err, removed)
	}
}

func (c storageCollector) beforeBuild(ctx context.Context, refs []string, out io.Writer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	disk, err := c.disk()
	if err != nil {
		return fmt.Errorf("measure VM storage before build: %w", err)
	}
	reserve := buildReserveRead{}
	if c.reserve != nil {
		reserve = c.reserve()
	}
	if reserve.Err != nil {
		cliWarn(logging.Storage, "%s: %v", reserve.description(), reserve.Err)
	}
	if !disk.Low() {
		return nil
	}
	cliNotice(logging.Storage, "VM disk space is low; cleaning unused images and build cache before the build")
	removed, err := c.collect(ctx, refs)
	if cause := ctx.Err(); cause != nil {
		return cleanupRemovalError(removed, cause)
	}
	if err != nil {
		return err
	}
	disk, err = c.disk()
	if err != nil {
		return err
	}
	// containerd can release snapshots shortly after tag/cache deletion. Give
	// that reclamation one wait to reach the measured admission reserve.
	deadline := time.NewTimer(2 * time.Minute)
	defer deadline.Stop()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
waiting:
	for !reserve.Reserve.Admits(disk) {
		select {
		case <-ctx.Done():
			return cleanupRemovalError(removed, ctx.Err())
		case <-deadline.C:
			break waiting
		case <-tick.C:
			disk, err = c.disk()
			if err != nil {
				return err
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return cleanupRemovalError(removed, err)
	}
	if !reserve.Reserve.Admits(disk) {
		return fmt.Errorf("VM system disk has %.1f GiB free after cleanup; at least %.1f GiB is required before a build or pull (%s); retained images and box data were preserved; on the host, see %s, adjust the cap with yoloctl space storage set %s, or increase the VM system disk; %s", gib(disk.Available), gib(reserve.Reserve.AdmissionFree(disk)), reserve.description(), storageUsageCommand(c.space), c.space, storageCacheRemedy(c.space))
	}
	return nil
}

func gib(n uint64) float64 { return float64(n) / float64(1024*storagegc.MiB) }
