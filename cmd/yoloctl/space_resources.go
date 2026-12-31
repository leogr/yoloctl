package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/strictyaml"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/leogr/yoloctl/internal/vmapi"
	"github.com/spf13/cobra"
)

// Resource changes are host lifecycle operations. They never start or replace
// a VM, contact its controller, or change controller/disk identity.
var (
	lookupResourceSpace = findSpaceInstance
	applyVMResources    = func(ctx context.Context, name string, r vmapi.Resources) error {
		return vmhost.New().SetResources(ctx, name, r)
	}
	selectResourceMemory = resolveSpaceMemory
)

type spaceResourceDocument struct {
	NestedVirtualization string `yaml:"-"`
	CPUs                 int    `yaml:"cpus"`
	Memory               string `yaml:"memory"`
	Disk                 string `yaml:"disk"`
	// DataDisk grows the data disk; NoBackup (set only) skips the copy.
	DataDisk string `yaml:"data_disk"`
	NoBackup bool   `yaml:"-"`
	// LayerCompression (set only) is the bootstrap value: "" or "gzip".
	LayerCompression string `yaml:"-"`
}

type spaceResourceSnapshot struct {
	boot *spaceconfig.Bootstrap
	data []byte
	info os.FileInfo
}

func newSpaceSetCmd() *cobra.Command {
	trial, hint, diskDrivers := spaceSetHelp()
	cmd := &cobra.Command{
		Use:   "set [SPACE]",
		Short: "Change a stopped space's VM settings",
		Long: `Change VM boot resources without replacing its disks or containers.
The space must already be stopped. Start it explicitly after the change.
--memory auto recalculates RAM from current host headroom and saves a concrete
allocation. --cpus takes an explicit CPU count. Omit it to keep the saved
count, or use --cpus auto when creating a new space.
--disk only grows the VM system disk and is saved now; it applies
at the next space recreate, which replaces that disk (images, containers and
box files) anyway. --image-layer-compression chooses how newly built image
layers are stored inside the VM: none (default; faster builds and refreshes,
more disk) or gzip (less disk); it applies from the next space start and does
not recompress existing layers. --nested-virtualization auto|on|off controls
Lima's next boot. Off silences Lima's unsupported-system notice in auto mode.
An omitted flag preserves its current value.

  yoloctl space set default --memory auto --cpus 8
  yoloctl space start default
  yoloctl space set default --disk 50GiB
  yoloctl space recreate default`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !slices.ContainsFunc(spaceSettingFlags, cmd.Flags().Changed) {
				return asUserError(errors.New(hint))
			}
			compression, _ := cmd.Flags().GetString("image-layer-compression")
			if cmd.Flags().Changed("image-layer-compression") && compression != "none" && compression != spaceenv.ImageLayerGzip {
				return asUserError(fmt.Errorf("--image-layer-compression must be none or gzip, not %q", compression))
			}
			name, err := resolveSpacePositional(args)
			if err != nil {
				return err
			}
			return changeSpaceResources(cmd, name, nil, func(d *spaceResourceDocument) {
				if cmd.Flags().Changed("cpus") {
					d.CPUs, _ = cmd.Flags().GetInt("cpus")
				}
				if cmd.Flags().Changed("memory") {
					d.Memory, _ = cmd.Flags().GetString("memory")
				}
				if cmd.Flags().Changed("disk") {
					d.Disk, _ = cmd.Flags().GetString("disk")
				}
				if cmd.Flags().Changed("data-disk") {
					d.DataDisk, _ = cmd.Flags().GetString("data-disk")
				}
				if cmd.Flags().Changed("nested-virtualization") {
					d.NestedVirtualization, _ = cmd.Flags().GetString("nested-virtualization")
				}
				d.NoBackup, _ = cmd.Flags().GetBool("no-backup")
				if cmd.Flags().Changed("image-layer-compression") {
					d.LayerCompression = ""
					if compression == spaceenv.ImageLayerGzip {
						d.LayerCompression = spaceenv.ImageLayerGzip
					}
				}
			})
		},
	}
	cmd.Flags().Int("cpus", 0, "Explicit VM CPU count (omit to keep the current allocation)")
	cmd.Flags().String("memory", "", "VM RAM: auto (host-aware 4–16 GiB) or an explicit size such as 8GiB")
	cmd.Flags().String("disk", "", "VM system disk size in whole GiB, such as 50GiB; only grows, applies at the next space recreate")
	cmd.Flags().String("data-disk", "", "Data disk size in whole GiB, such as 20GiB; only grows, offline at the next space start, after a cheap copy of the disk ("+diskDrivers+")")
	cmd.Flags().String("nested-virtualization", "", "Nested virtualization: auto, on or off; applies at the next start")
	cmd.Flags().String("shared-file-memory", "", "Shared folders at the next start (libkrun only, default "+spaceconfig.DefaultSharedFileMemory+"). "+
		"allow — Lets programs use files as shared memory as usual, but if two spaces or your computer and a space edit the same file at once, changes can be lost without warning and a database can be damaged. "+
		"refuse — Prevents lost edits through shared memory only, but some programs may fail even to read a SQLite database in WAL mode, so keep it on the space's own disk.")
	cmd.Flags().Lookup("shared-file-memory").Hidden = !trial
	cmd.Flags().Bool("no-backup", false, "With --data-disk, grow without the pre-grow copy when the host filesystem cannot make one; export the space first")
	cmd.Flags().String("image-layer-compression", "", "Newly built image layers inside the VM: none (default; faster, more disk) or gzip (less disk); applies from the next space start")
	wrapHostLogCommand(cmd, logging.Host)
	return cmd
}

func layerCompressionLabel(value string) string {
	if value == "" {
		return "none"
	}
	return value
}

func newSpaceEditCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "edit [SPACE]",
		Short: "Edit a stopped space's CPU, memory and system disk allocation in $EDITOR",
		Long: `Open a private temporary YAML containing only cpus, memory and disk in
$EDITOR (default vi). Memory may be auto or an explicit size such as 8GiB;
disk only grows and applies at the next space recreate.
The space must be stopped. Editing does not hold the lifecycle lock; saving
refuses concurrent changes or a VM that started while the editor was open.
Other space settings and identities cannot be changed here.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name, err := resolveSpacePositional(args)
			if err != nil {
				return err
			}
			return editSpaceResources(cmd, name, runEditor)
		},
	}
	wrapHostLogCommand(cmd, logging.Host)
	return cmd
}

func readSpaceResourceSnapshot(name string) (spaceResourceSnapshot, error) {
	var s spaceResourceSnapshot
	dir, err := layout.SpaceBundleDir(name)
	if err != nil {
		return s, err
	}
	s.data, s.info, err = safepath.ReadFileInfo(dir, "space.yaml", 1<<20)
	if err != nil {
		return s, classifySpaceBootstrapError(name, err)
	}
	s.boot, err = spaceconfig.ParseBootstrap(s.data)
	if err == nil && s.boot.Name != name {
		err = errors.New("bootstrap space identity mismatch")
	}
	return s, err
}

func requireResourceSpaceStopped(ctx context.Context, boot *spaceconfig.Bootstrap) error {
	if boot.Initializing || boot.Import != nil || boot.ImageUpdate != nil {
		return errors.New("finish pending space initialization, import or image recovery before changing resources")
	}
	return requireResourceVMStopped(ctx, boot)
}

func requireResourceVMStopped(ctx context.Context, boot *spaceconfig.Bootstrap) error {
	instance, found, err := lookupResourceSpace(ctx, boot.Name)
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		return fmt.Errorf("cannot establish stopped VM state: %w", err)
	}
	if !found {
		return asUserError(fmt.Errorf("space %s has no VM; run yoloctl space start %s, then yoloctl space stop %s, and repeat this command", boot.Name, boot.Name, boot.Name))
	}
	if instance.Status != "Stopped" {
		return asUserError(fmt.Errorf("space %s must have a stopped VM; run yoloctl space stop %s first", boot.Name, boot.Name))
	}
	return nil
}

// importTooLargeForVM reports an unfinished import whose size the backend
// refuses before it creates a VM. No start can create one until space set
// changes the size.
func importTooLargeForVM(ctx context.Context, boot *spaceconfig.Bootstrap) bool {
	if boot.Import == nil || vmhost.ValidateBootSize(boot.VM) == nil {
		return false
	}
	_, found, err := lookupResourceSpace(ctx, boot.Name)
	return err == nil && ctx.Err() == nil && !found
}

func inspectSpaceResources(ctx context.Context, boot *spaceconfig.Bootstrap, doc spaceResourceDocument, errw io.Writer) (spaceconfig.VMSettings, error) {
	want := vmhost.ResourceChange{
		CPUs: doc.CPUs, Memory: doc.Memory, Disk: doc.Disk, NestedVirtualization: doc.NestedVirtualization,
	}
	next, err := vmhost.InspectResources(boot, want, vmhost.ResourceInputs{
		BackingAvailable: measureSpaceBacking,
		Memory:           func(value string) (string, error) { return selectResourceMemory(ctx, value, errw) },
		Warn:             func(message string) { cliWarn(logging.Host, "%s", message) },
	})
	if errors.As(err, new(vmhost.InvalidResource)) {
		return next, asUserError(err)
	}
	return next, err
}

func changeSpaceResources(cmd *cobra.Command, name string, expected *spaceResourceSnapshot, edit func(*spaceResourceDocument)) (err error) {
	release, err := lockHostLifecycle(cmd, name)
	if err != nil {
		return err
	}
	defer release()
	current, err := readSpaceResourceSnapshot(name)
	if err != nil {
		return err
	}
	if expected != nil && (!os.SameFile(current.info, expected.info) || !bytes.Equal(current.data, expected.data)) {
		return errors.New("space changed while editing; reopen space edit before saving")
	}
	choice := current.boot.VM.SharedFileMemory
	if cmd.Flags().Changed("shared-file-memory") {
		if !vmhost.SupportsSharedFileMemory(current.boot.VM.Backend) {
			return asUserError(errors.New("This space does not support --shared-file-memory. Nothing changed. To change other settings, omit this flag.")) //nolint:staticcheck // shown to the person as written
		}
		choice, _ = cmd.Flags().GetString("shared-file-memory")
		if !spaceconfig.ValidSharedFileMemory(choice) {
			return asUserError(errors.New("set --shared-file-memory to allow or refuse"))
		}
	}
	// A rejected first boot can retain initialization/import checkpoints. The
	// advertised off remedy changes only its boot preference, never resources,
	// disk state, checkpoints or the instance file, and never starts the VM.
	if (current.boot.Initializing || current.boot.Import != nil) && current.boot.ImageUpdate == nil && onlyNestedOffRequested(cmd) {
		if err := requireResourceVMStopped(cmd.Context(), current.boot); err != nil {
			return err
		}
		current.boot.VM.NestedVirtualization = "off"
		if err := current.boot.Save(); err != nil {
			return err
		}
		cliInfo(logging.Host, "space %s: nested virtualization off saved; initialization/import remains pending; start explicitly with yoloctl space start %s", name, name)
		return nil
	}
	// An archive can ask for more CPUs or memory than this computer has. Its
	// VM then never boots, and only a new size lets the import finish.
	requireStopped, noVM := requireResourceSpaceStopped, false
	if current.boot.Import != nil && current.boot.ImageUpdate == nil && onlyFlagsRequested(cmd, "cpus", "memory") {
		requireStopped, noVM = requireResourceVMStopped, importTooLargeForVM(cmd.Context(), current.boot)
	}
	if !noVM {
		if err := requireStopped(cmd.Context(), current.boot); err != nil {
			return err
		}
	}
	if cmd.Flags().Changed("shared-file-memory") {
		if err := vmhost.CheckSharedFileMemory(current.boot); err != nil {
			return err
		}
	}
	// A grow that finished at the last start is recorded first.
	if err := settleDataDiskGrow(current.boot); err != nil {
		return err
	}
	doc := spaceResourceDocument{CPUs: current.boot.VM.CPUs, Memory: current.boot.VM.Memory, Disk: current.boot.VM.Disk, DataDisk: dataDiskSetting(current.boot), LayerCompression: current.boot.ImageLayerCompression, NestedVirtualization: current.boot.VM.NestedVirtualization}
	edit(&doc)
	next, err := inspectSpaceResources(cmd.Context(), current.boot, doc, cmd.ErrOrStderr())
	if err != nil {
		return err
	}
	next.SharedFileMemory = choice
	choiceChanged := choice != current.boot.VM.SharedFileMemory
	diskChanged := next.Disk != current.boot.VM.Disk
	compressionChanged := doc.LayerCompression != current.boot.ImageLayerCompression
	if next != current.boot.VM || compressionChanged {
		current.boot.VM = next
		current.boot.ImageLayerCompression = doc.LayerCompression
		// Desired settings are durable before the adapter is updated. Explicit
		// start reapplies them before boot after an interrupted/failed update.
		if err := current.boot.Save(); err != nil {
			return err
		}
		if choiceChanged {
			// A later adapter or disk error must carry the saved choice even in quiet mode.
			saved := fmt.Sprintf("space %s: --shared-file-memory %s saved for the next start", name, choice)
			defer func() {
				if err != nil {
					err = fmt.Errorf("%s. %w", saved, err)
				} else {
					cliInfo(logging.Host, "%s", saved)
				}
			}()
		}
	}
	r := vmapi.Resources{CPUs: next.CPUs, Memory: next.Memory}
	if !noVM { // else the next start creates the VM with the saved size
		if err := applyVMResources(cmd.Context(), name, r); err != nil {
			return fmt.Errorf("VM resources saved but not applied; inspect the error, then retry space set or run space start %s: %w", name, err)
		}
	}
	cliInfo(logging.Host, "space %s: %d CPUs, %s RAM; remains stopped (start with yoloctl space start %s)\n", name, r.CPUs, r.Memory, name)
	if compressionChanged {
		cliInfo(logging.Host, "space %s: image layer compression %s saved; it applies to images built after the next yoloctl space start %s\n", name, layerCompressionLabel(doc.LayerCompression), name)
	}
	if diskChanged {
		cliInfo(logging.Host, "space %s: disk %s saved; it applies at the next yoloctl space recreate %s (the VM keeps its current disk until then)\n", name, next.Disk, name)
	}
	if g := current.boot.DataDiskGrow; g != nil && g.Phase == spaceconfig.GrowRequested {
		// Only --data-disk retries a grow. The editor also carries the
		// saved target, possibly written in different units.
		size, err := spaceconfig.DataDiskBytes(doc.DataDisk)
		if err == nil && size == g.To && !cmd.Flags().Changed("data-disk") {
			return nil
		}
	} else if doc.DataDisk == dataDiskSetting(current.boot) {
		return nil
	}
	return growSpaceDataDisk(current.boot, doc.DataDisk, doc.NoBackup)
}

func editSpaceResources(cmd *cobra.Command, name string, editor func(context.Context, string) error) error {
	release, err := lockHostLifecycle(cmd, name)
	if err != nil {
		return err
	}
	before, err := readSpaceResourceSnapshot(name)
	if err == nil {
		err = requireResourceSpaceStopped(cmd.Context(), before.boot)
	}
	release()
	if err != nil {
		return err
	}
	raw, err := strictyaml.Marshal(spaceResourceDocument{CPUs: before.boot.VM.CPUs, Memory: before.boot.VM.Memory, Disk: before.boot.VM.Disk, DataDisk: dataDiskSetting(before.boot)})
	if err != nil {
		return err
	}
	raw = append([]byte("# VM boot resources only. The space must remain stopped.\n# memory: auto recalculates host-aware RAM; cpus is a positive integer.\n# disk: whole GiB, only grows; it applies at the next space recreate.\n# data_disk: whole GiB, only grows, offline at the next space start after a\n# cheap copy (use space set --data-disk --no-backup when none is possible).\n"), raw...)
	tmp, err := os.CreateTemp("", "yoloctl-space-edit-*.yaml")
	if err != nil {
		return err
	}
	path, retain := tmp.Name(), false
	defer func() {
		if !retain {
			_ = os.Remove(path)
		}
	}()
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := editor(cmd.Context(), path); err != nil {
		retain = true
		return fmt.Errorf("edits kept at %s: %w", path, err)
	}
	edited, err := safepath.ReadFile(filepath.Dir(path), filepath.Base(path), 64<<10)
	if err != nil {
		retain = true
		return fmt.Errorf("edits kept at %s: %w", path, err)
	}
	if bytes.Equal(raw, edited) {
		cliInfo(logging.Host, "no changes")
		return nil
	}
	var doc spaceResourceDocument
	if err := strictyaml.Decode(edited, &doc); err != nil {
		retain = true
		return fmt.Errorf("edits kept at %s: %w", path, err)
	}
	// The editor document has only resource fields; keep settings not exposed there.
	if err := changeSpaceResources(cmd, name, &before, func(d *spaceResourceDocument) {
		compression, nested := d.LayerCompression, d.NestedVirtualization
		*d = doc
		d.LayerCompression, d.NestedVirtualization = compression, nested
	}); err != nil {
		retain = true
		return fmt.Errorf("edits kept at %s: %w", path, err)
	}
	return nil
}

func onlyNestedOffRequested(cmd *cobra.Command) bool {
	value, err := cmd.Flags().GetString("nested-virtualization")
	return err == nil && value == "off" && onlyFlagsRequested(cmd, "nested-virtualization")
}

var spaceSettingFlags = []string{"cpus", "memory", "disk", "data-disk", "image-layer-compression", "nested-virtualization", "shared-file-memory"}

// onlyFlagsRequested reports that the command changes something, and nothing
// beyond the named settings.
func onlyFlagsRequested(cmd *cobra.Command, names ...string) bool {
	if cmd.Flags().Changed("no-backup") {
		return false
	}
	requested := false
	for _, flag := range spaceSettingFlags {
		if cmd.Flags().Changed(flag) {
			if !slices.Contains(names, flag) {
				return false
			}
			requested = true
		}
	}
	return requested
}

func trialAvailable() bool {
	return slices.ContainsFunc(vmhost.BackendNames(), vmhost.SupportsSharedFileMemory)
}

func spaceSetHelp() (trial bool, hint, diskDrivers string) {
	const options = "specify --cpus, --memory, --disk, --data-disk, --image-layer-compression"
	if trialAvailable() {
		return true, options + ", --nested-virtualization or --shared-file-memory", "Firecracker or libkrun"
	}
	return false, options + " or --nested-virtualization", "Firecracker"
}
