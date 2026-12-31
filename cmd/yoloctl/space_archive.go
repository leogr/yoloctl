package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/atomicfile"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/hostcatalog"
	"github.com/leogr/yoloctl/internal/hostdefinitions"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/session"
	"github.com/leogr/yoloctl/internal/spacearchive"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/strictyaml"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/leogr/yoloctl/internal/vmapi"
	"github.com/leogr/yoloctl/pkg/prettylog"
	"github.com/leogr/yoloctl/pkg/prettylog/stepview"
	"github.com/spf13/cobra"
)

func newSpaceExportCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "export SPACE ARCHIVE.tar.gz", Short: "Back up declarations and native account state", Long: `Create a private, versioned tar.gz backup containing box/account declarations,
account secrets, native agent files, selected audit rule sources/selection and
declared managed chat data. Audit tools/logs are excluded and restore stays disabled.
Managed room credentials are regenerated on import. User-defined host catalogs
and settings are in a distinct verified part for review on import. Host projects,
VM images, container contents, ephemeral workdirs and running sessions are excluded.
Native sockets and profile-declared process artifacts are omitted; saved agent
history and settings remain. Absolute links within an agent's native state
become relative archive links. Other external links fail with their entry name.
Boxes and any managed chat service must be stopped, or pass --stop to stop
them. They stay stopped. A stopped VM is temporarily started for a verified export and stopped again afterward.
The archive contains credentials in plaintext (gzip is not encryption). Existing
output files are never overwritten. A leading ~/ in the archive path expands
to your home directory.`, Args: cobra.ExactArgs(2), RunE: func(cmd *cobra.Command, args []string) error {
		return cliOperation(cmd, "Exporting space "+args[0], "Exported space "+args[0], args[0], func() error { return exportSpace(cmd, args) })
	}}
	cmd.Flags().Bool("stop", false, "Stop running boxes and managed chat before taking the consistent backup")
	return cmd
}
func newSpaceImportCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "import SPACE [ARCHIVE.tar.gz]", Short: "Restore a backup into a new space", Long: `Validate a space archive, allocate a fresh native disk and restore declarations
and account files. Managed chat data and desired membership are retained with
new room identities and credentials; runtime application remains pending.
A VM-service room restores as a service on Firecracker or on freshly
provisioned Lima. Open the room explicitly to start its server.
Selected audit rule source/order/selection is retained, with auditing disabled;
tools/logs are excluded and explicit audit enable revalidates the restored rules.
SPACE must not exist and its name must use 1–16 ASCII characters.
Choose the destination VM backend with --backend. A Lima import uses this
host's Lima home for new spaces. Boxes stay stopped. Their images are built
or pulled when you explicitly start them.
Review the separate host definitions first. Use --preview for a read-only
review and --preview --json for a decision plan. Pass explicit choices with
--host-plan FILE on unattended imports. Version-1 backups use local catalogs.
To resume a pending host import at a terminal, rerun with the original archive
and options and confirm the recorded choices. To abandon it, use --abandon=keep
or --abandon=restore without the archive once the destination space is absent.
Host projects must already exist.
Recorded host grants are reused; --workdir remaps the original default workdir,
and --mount-map OLD=NEW remaps other host paths. Native file ownership is adjusted
to the importing developer. Partial imports retain private recovery state; use
space start to resume or space destroy to discard that new space. A leading ~/
in the archive path expands to your home directory.`, Args: validateSpaceImportArgs, RunE: func(cmd *cobra.Command, args []string) error {
		if preview, _ := cmd.Flags().GetBool("preview"); preview {
			return importSpace(cmd, args)
		}
		if abandon, _ := cmd.Flags().GetString("abandon"); abandon != "" {
			return importSpace(cmd, args)
		}
		if hostUID() == 0 {
			return asUserError(rootSpaceRefusal("import", runtime.GOOS))
		}
		return cliOperation(cmd, "Importing space "+args[0], "Imported space "+args[0]+"; start boxes explicitly", args[0], func() error { return importSpace(cmd, args) })
	}}
	cmd.Flags().String("backend", vmhost.DefaultBackend(), "Destination VM backend: lima or firecracker")
	cmd.Flags().String("vm-image", "", "Optional prepared Firecracker image override (otherwise prepared locally)")
	trialImageHelp(cmd)
	cmd.Flags().String("workdir", "", "Replacement path for the archived default host workdir")
	cmd.Flags().StringArray("mount-map", nil, "Remap a host path prefix: OLD=NEW (repeatable)")
	cmd.Flags().Bool("no-start", false, "Stop the restored VM after importing (boxes always remain stopped)")
	cmd.Flags().Bool("preview", false, "Review the archive and host definitions without publishing changes")
	cmd.Flags().Bool("json", false, "With --preview, print a JSON review including the decision plan")
	cmd.Flags().String("host-plan", "", "Read explicit host definition decisions from a reviewed plan file")
	cmd.Flags().String("abandon", "", "Keep or restore published host definitions for a pending import: keep | restore")
	return cmd
}

func validateSpaceImportArgs(cmd *cobra.Command, args []string) error {
	abandon, _ := cmd.Flags().GetString("abandon")
	preview, _ := cmd.Flags().GetBool("preview")
	plan, _ := cmd.Flags().GetString("host-plan")
	asJSON, _ := cmd.Flags().GetBool("json")
	if asJSON && !preview || preview && abandon != "" || abandon != "" && plan != "" {
		return errors.New("use --json with --preview and use --abandon as a separate action")
	}
	if abandon != "" {
		if abandon != "keep" && abandon != "restore" {
			return errors.New("--abandon must be keep or restore")
		}
		return cobra.ExactArgs(1)(cmd, args)
	}
	return cobra.ExactArgs(2)(cmd, args)
}

func exportSpace(cmd *cobra.Command, args []string) (result error) {
	name := args[0]
	release, err := lockHostLifecycle(cmd, name)
	if err != nil {
		return err
	}
	defer release()
	boot, err := loadRequiredSpaceBootstrap(name)
	if err != nil {
		return err
	}
	if boot.Initializing || boot.Import != nil {
		return errors.New("finish space initialization before exporting")
	}
	if g := boot.DataDiskGrow; g != nil {
		return fmt.Errorf("a data disk grow %s → %s is pending; start the space to finish it, then stop it, before exporting", diskBytesLabel(g.From), diskBytesLabel(g.To))
	}
	target, err := expandUserPath(args[1])
	if err != nil {
		return err
	}
	if _, err := os.Lstat(target); err == nil {
		return errors.New("archive output already exists")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	host, err := writeHostPart(cmd.Context())
	if err != nil {
		return err
	}
	defer func() { _ = host.Close() }()
	inst, found, err := findSpaceInstance(cmd.Context(), name)
	if err != nil {
		return err
	}
	wasRunning := found && inst.Status == "Running"
	restoreBeforeStart := !found || inst.Status == "Stopped"
	// A host-only resume reopens admission without restarting the controller or
	// interrupting unrelated read/attach streams. A previously stopped VM is
	// returned to its original stopped state even if temporary startup fails.
	restoreVMState := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		var recovery error
		if wasRunning {
			recovery = controllerControl(ctx, boot, "control.resume", cmd.ErrOrStderr())
		} else {
			recovery = stopControllerSpace(ctx, boot, cmd.ErrOrStderr(), false)
		}
		if recovery != nil {
			result = errors.Join(result, fmt.Errorf("restore VM state after export: %w", recovery))
		}
	}
	if restoreBeforeStart {
		defer restoreVMState()
	}
	if err := startControllerSpace(askAboutFolders(cmd), boot, false, nil, cmd.ErrOrStderr()); err != nil {
		return err
	}
	if !restoreBeforeStart {
		defer restoreVMState()
	}
	if err := controllerControl(cmd.Context(), boot, "control.drain", cmd.ErrOrStderr()); err != nil {
		return err
	}
	stopBoxes, _ := cmd.Flags().GetBool("stop")
	if stopBoxes {
		if err := runStopWorkloads(cmd.Context(), name, cmd.ErrOrStderr(), stopWorkloadsRequest{Progress: true, Export: true}); err != nil {
			return err
		}
	}
	state, err := openArchivePart()
	if err != nil {
		return err
	}
	defer func() { _ = state.Close() }()
	action := "export-store"
	if stopBoxes {
		action = "export-store-stop-chat"
	}
	progress := spaceExportProgress{view: stepview.Current(), interval: 5 * time.Second}
	if step, ok := cmd.Context().Value(cliStepContextKey{}).(*prettylog.Step); ok && progress.view != nil {
		progress.stepID = step.ID()
		progress.interval = 100 * time.Millisecond
	}
	const receiving = "Receiving space data"
	progress.report(receiving, 0, 0)
	var received int64
	dst := spacearchive.CountWrites(state, func(n int64) {
		received += n
		progress.report(receiving, received, 0)
	})
	if err := nativeInfrastructure(cmd.Context(), name, action, nil, dst, cmd.ErrOrStderr()); err != nil {
		return err
	}
	if err := writeExclusiveArchive(target, func(w io.Writer) error {
		if err := spacearchive.WriteWithProgress(cmd.Context(), w, *boot, state, host, progress.archive); err != nil {
			return err
		}
		progress.show("Publishing archive")
		return nil
	}); err != nil {
		return err
	}
	cliInfo(logging.Host, "exported space %s to %s; archive includes account credentials", name, target)
	return nil
}

// spaceExportProgress coalesces updates from the copy loops. Phase changes
// and completion of each measured pass are visible without a timer tick.
type spaceExportProgress struct {
	view     *stepview.View
	stepID   string
	interval time.Duration
	phase    string
	last     time.Time
}

func (p *spaceExportProgress) archive(phase spacearchive.ArchivePhase, done, total int64) {
	label := "Checking space data"
	if phase == spacearchive.Writing {
		label = "Writing archive"
	}
	p.report(label, done, total)
}

func (p *spaceExportProgress) report(phase string, done, total int64) {
	now := time.Now()
	if phase == p.phase && (total == 0 || done < total) && now.Sub(p.last) < p.interval {
		return
	}
	p.phase, p.last = phase, now
	label := phase + " · " + humanBytes(uint64(done))
	if total > 0 {
		label += fmt.Sprintf(" / %s (%d%%)", humanBytes(uint64(total)), 100*done/total)
	}
	p.show(label)
}

func (p *spaceExportProgress) show(label string) {
	if p.stepID != "" {
		p.view.Progress(p.stepID, label)
		return
	}
	cliInfo(logging.Host, "%s", label)
}

// openArchivePart returns a private temporary file for unpacked space data. It
// has no name, so the system frees it also when the command is killed.
func openArchivePart() (*os.File, error) {
	f, err := os.CreateTemp("", "yoloctl-archive-")
	if err != nil {
		return nil, err
	}
	if err := os.Remove(f.Name()); err != nil {
		return nil, errors.Join(err, f.Close())
	}
	return f, nil
}

func writeExclusiveArchive(path string, write func(io.Writer) error) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".yoloctl-export-")
	if err != nil {
		return err
	}
	defer func() { _ = f.Close(); _ = os.Remove(f.Name()) }()
	if err := write(f); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	// Link publishes atomically without replacing an existing backup or symlink.
	if err := os.Link(f.Name(), path); err != nil {
		return err
	}
	if err := atomicfile.SyncDir(filepath.Dir(path)); err != nil {
		return &atomicfile.CommitError{Err: err}
	}
	return nil
}

func importSpace(cmd *cobra.Command, args []string) error {
	name := args[0]
	if err := layout.ValidateName("space", name); err != nil {
		return asUserError(err)
	}
	if abandon, _ := cmd.Flags().GetString("abandon"); abandon != "" {
		return abandonHostImport(cmd, name, abandon)
	}
	if err := validateImportDestination(cmd, name); err != nil {
		return err
	}
	sourcePath := args[1]
	if sourcePath == "~" || strings.HasPrefix(sourcePath, "~/") {
		expanded, err := expandUserPath(sourcePath)
		if err != nil {
			return err
		}
		sourcePath = expanded
	}
	// Open without waiting for a writer on a FIFO; the descriptor check below
	// admits only regular archives. A symlink to a regular archive still works.
	source, err := os.OpenFile(sourcePath, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer func() { _ = source.Close() }()
	info, err := source.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("space archive must be a regular file")
	}
	scratch, err := os.MkdirTemp("", "yoloctl-import-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(scratch) }()
	state, err := openArchivePart()
	if err != nil {
		return err
	}
	defer func() { _ = state.Close() }()
	host, err := openArchivePart()
	if err != nil {
		return err
	}
	defer func() { _ = host.Close() }()
	manifest, seed, err := spacearchive.ReadWithHost(cmd.Context(), source, state, host)
	if err != nil {
		return err
	}
	if err := checkImportMappings(cmd, manifest, seed); err != nil {
		return err
	}
	preview, _ := cmd.Flags().GetBool("preview")
	var request *hostSpaceImport
	if manifest.HostDefinitions != nil {
		request, err = configureHostImport(cmd, name, scratch, manifest, seed, host)
		if err != nil || preview {
			return err
		}
	} else if plan, _ := cmd.Flags().GetString("host-plan"); plan != "" {
		return asUserError(errors.New("this archive has no host definitions"))
	} else if preview {
		if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
			return json.NewEncoder(cmd.OutOrStdout()).Encode(hostdefinitions.Review{})
		}
		_, err := fmt.Fprintln(cmd.OutOrStdout(), "Version 1 backup · no host definitions")
		return err
	}
	release, err := lockHostLifecycle(cmd, name)
	if err != nil {
		return err
	}
	defer release()
	if err := validateImportDestination(cmd, name); err != nil {
		return err
	}
	root, err := hostdefinitions.CanonicalRoot()
	if err != nil {
		return err
	}
	var boot *spaceconfig.Bootstrap
	notices := map[string]string{}
	var receipt *hostdefinitions.Receipt
	var lock *hostcatalog.Lock
	if request == nil {
		if prior, err := hostdefinitions.LoadReceipt(root, name); err == nil && prior.Pending() {
			return asUserError(errors.New("a host import is pending; resume the reviewed archive or abandon it explicitly"))
		} else if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		boot, err = prepareImportedSpaceWith(cmd, name, manifest, seed, importPreparation{notices: notices})
	} else {
		lock, err = hostcatalog.Acquire(cmd.Context(), root)
		if err != nil {
			return err
		}
		defer func() {
			if lock != nil {
				_ = lock.Close()
			}
		}()
		boot, receipt, err = request.prepare(cmd, lock, name, scratch, manifest, seed, notices)
		if receipt != nil {
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), "Host import receipt", receipt.Path(lock.Root()))
		}
	}
	if err != nil {
		return err
	}
	// Validate all archive content, identities and grants before publishing any
	// owned destination state. Native image selection is explicit lifecycle work.
	boot.Import = &spaceconfig.ImportState{SHA256: manifest.StateSHA256, Size: manifest.StateSize}
	if err := saveControllerSeed(name, seed); err != nil {
		return err
	}
	dir, err := layout.SpaceBundleDir(name)
	if err != nil {
		return err
	}
	if _, err := state.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if err := publishImportState(dir, state); err != nil {
		return fmt.Errorf("stage import state: %w", err)
	}
	if err := boot.Save(); err != nil {
		return err
	}
	if lock != nil {
		if err := lock.Close(); err != nil {
			return err
		}
		lock = nil
	}
	if err := vmhost.New().CreateAccountDisk(cmd.Context(), boot.DiskID); err != nil {
		return fmt.Errorf("allocate import disk; recovery bootstrap retained: %w", err)
	}
	if err := startControllerSpace(cmd.Context(), boot, false, seed, cmd.ErrOrStderr()); err != nil {
		return importStartError(cmd.Context(), boot, err)
	}
	if err := retireControllerSeed(name); err != nil {
		return err
	}
	if receipt != nil {
		if err := completeHostImport(cmd.Context(), root, boot); err != nil {
			return err
		}
	}
	noStart, _ := cmd.Flags().GetBool("no-start")
	if noStart {
		if err := stopControllerSpace(cmd.Context(), boot, cmd.ErrOrStderr(), false); err != nil {
			return err
		}
	}
	cliInfo(logging.Host, "imported space %s using %s; accounts and declarations restored; start boxes explicitly", name, boot.VM.Backend)
	if noStart && len(notices) > 0 {
		cliNotice(logging.Host, "%s", vmapi.SpaceStoppedError(name).Error())
	}
	names := make([]string, 0, len(notices))
	for key := range notices {
		names = append(names, key)
	}
	sort.Strings(names)
	for _, key := range names {
		cliWarn(logging.Host, "%s", notices[key])
	}
	return nil
}

// Before bootstrap publication the host lifecycle lock excludes another
// importer. A previous interruption may have left the private payload behind.
func publishImportState(dir string, state io.Reader) error {
	const payload, staging = "import-state.tar", ".import-state-staging"
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	for _, name := range []string{payload, staging} {
		info, err := root.Lstat(name)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
			return fmt.Errorf("previous import file %s is not a private regular file", name)
		}
		if name == staging {
			if err := root.Remove(staging); err != nil {
				return err
			}
		}
	}
	pending, err := root.OpenFile(staging, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer func() { _ = root.Remove(staging) }()
	_, copyErr := io.Copy(pending, state)
	var syncErr error
	if copyErr == nil {
		syncErr = pending.Sync()
	}
	if err := errors.Join(copyErr, syncErr, pending.Close()); err != nil {
		return err
	}
	if err := root.Rename(staging, payload); err != nil {
		return err
	}
	bundle, err := root.Open(".")
	if err != nil {
		return err
	}
	defer func() { _ = bundle.Close() }()
	return bundle.Sync()
}

type importPreparation struct {
	notices      map[string]string
	diskID       string
	checkCatalog func(*spaceconfig.Config) error
}

func prepareImportedSpace(cmd *cobra.Command, name string, m spacearchive.Manifest, seed *controller.StoreBundle) (*spaceconfig.Bootstrap, error) {
	return prepareImportedSpaceWith(cmd, name, m, seed, importPreparation{})
}

func importedVMSettings(saved spaceconfig.VMSettings, backend string) spaceconfig.VMSettings {
	saved.Backend = backend
	if saved.SharedFileMemory != "" && !vmhost.SupportsSharedFileMemory(backend) {
		cliWarn(logging.Host, "The imported shared file memory choice %q will not apply to this space. The selected VM does not support this setting.", saved.SharedFileMemory)
		saved.SharedFileMemory = ""
	}
	return saved
}

func prepareImportedSpaceWith(cmd *cobra.Command, name string, m spacearchive.Manifest, seed *controller.StoreBundle, options importPreparation) (*spaceconfig.Bootstrap, error) {
	mappings := map[string]string{}
	requested, _ := cmd.Flags().GetStringArray("mount-map")
	if workdir, _ := cmd.Flags().GetString("workdir"); workdir != "" {
		requested = append(requested, seed.Settings.DefaultWorkdir+"="+workdir)
	}
	for _, value := range requested {
		old, next, ok := strings.Cut(value, "=")
		if !ok || !filepath.IsAbs(old) || filepath.Clean(old) != old {
			return nil, errors.New("mount map must be an absolute OLD=NEW path pair")
		}
		if _, exists := mappings[old]; exists {
			return nil, errors.New("duplicate import path mapping")
		}
		canonical, exists, err := canonicalizeTypedPath(next)
		if err != nil {
			return nil, err
		}
		if !exists {
			return nil, fmt.Errorf("import destination path %s does not exist", canonical)
		}
		mappings[old] = canonical
	}
	keys := make([]string, 0, len(mappings))
	for k := range mappings {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return len(keys[i]) > len(keys[j]) })
	remap := func(p string) string {
		for _, old := range keys {
			if moved, ok := mapHostPath(p, old, mappings[old]); ok {
				return moved
			}
		}
		return p
	}
	workdir := remap(seed.Settings.DefaultWorkdir)
	legacy, err := spaceconfig.New(name, workdir, seed.Settings.DefaultAccount)
	if err != nil {
		return nil, err
	}
	legacy.AccountDiskInitializing = true
	if options.diskID != "" {
		legacy.AccountDiskID = options.diskID
	}
	boot, _, err := spaceconfig.Split(legacy, os.Getuid(), os.Getgid(), rand.Text())
	if err != nil {
		return nil, err
	}
	backend, _ := cmd.Flags().GetString("backend")
	boot.VM = importedVMSettings(m.Bootstrap.VM, backend)
	if err := boot.SelectNewLimaHome(); err != nil {
		return nil, err
	}
	boot.Mounts = nil
	for _, mount := range m.Bootstrap.Mounts {
		mount.Source = remap(mount.Source)
		canonical, exists, err := canonicalizeMountArg(mount.Source)
		if err != nil {
			return nil, err
		}
		if !exists {
			return nil, fmt.Errorf("host grant %s is missing; use --mount-map OLD=NEW", mount.Source)
		}
		if err := requireFolderToShare(canonical); err != nil {
			return nil, err
		}
		if canonical != mount.Source {
			return nil, errors.New("import grant resolves through a different host alias; map it explicitly")
		}
		if err := rejectSpaceHostPath(canonical, legacy); err != nil {
			return nil, err
		}
		boot.Mounts = append(boot.Mounts, mount)
	}
	if err := checkFolderSlots(boot, "import", ""); err != nil {
		return nil, asUserError(err)
	}
	seed.Settings.Audit = seed.Settings.Audit.DisabledForImport() // Rule sources persist; enablement never does.
	seed.Settings.Name = name
	seed.Settings.DefaultWorkdir = workdir
	imported, err := seed.Settings.Compose(boot)
	if err != nil {
		return nil, err
	}
	for key, raw := range seed.Boxes {
		cfg, err := agentbox.ParseManifest(raw)
		if errors.Is(err, agentbox.ErrSchemaOne) {
			return nil, spacearchive.ErrSchemaOne
		}
		if err != nil {
			return nil, err
		}
		cfg.Triggers, err = rebindTriggers(cfg.Triggers, cfg.Space, name, remap)
		if err != nil {
			return nil, fmt.Errorf("box %s triggers: %w", key, err)
		}
		cfg.Space = name
		noticeIgnoredWorkdirSource(cmd.Context(), cfg)
		if cfg.Workdir.Mode == agentbox.WorkdirModeHost {
			cfg.Workdir.Source = remap(cfg.Workdir.Canonical)
			cfg.Workdir.Canonical = cfg.Workdir.Source
		}
		for i := range cfg.Mounts {
			if !cfg.Mounts[i].IsTmpfs() {
				cfg.Mounts[i].Source = remap(cfg.Mounts[i].Source)
			}
		}
		if options.checkCatalog == nil {
			if err := validateImportedGrants(cfg, imported); err != nil {
				return nil, err
			}
			if err := requireResolvableManifestWithGrants(cmd.Context(), cfg, imported); err != nil {
				return nil, fmt.Errorf("box %s needs destination catalogs: %w", key, err)
			}
			if notice := storedModelNotice(cfg); notice != "" && options.notices != nil {
				options.notices[key] = notice
			}
			if err := rejectAccountRootBinds(cfg); err != nil {
				return nil, err
			}
		}
		raw, err = strictyaml.Marshal(cfg)
		if err != nil {
			return nil, err
		}
		seed.Boxes[key] = raw
	}
	if options.checkCatalog != nil {
		if err := options.checkCatalog(imported); err != nil {
			return nil, err
		}
	}
	// Image resolution can install media. Check the folders and catalogs first.
	image, _ := cmd.Flags().GetString("vm-image")
	boot.VM.Image, err = vmhost.ResolveImage(cmd.Context(), boot.VM.Backend, image)
	if err != nil {
		return nil, err
	}
	if err := seed.ReidentifyImportedChat(boot.DiskID, boot.VM.Backend); err != nil {
		return nil, err
	}
	boot.Bundle, err = controller.ExecutableIdentity()
	if err != nil {
		return nil, err
	}
	if err := boot.Validate(); err != nil {
		return nil, err
	}
	if _, err := seed.Documents(boot); err != nil {
		return nil, err
	}
	return boot, nil
}

type restoreRequest struct {
	Context spaceenv.Context        `json:"context"`
	State   spaceconfig.ImportState `json:"state"`
	Backend string                  `json:"backend"`
}

func restoreControllerSpace(ctx context.Context, boot *spaceconfig.Bootstrap, c spaceenv.Context, errw io.Writer) error {
	dir, err := layout.SpaceBundleDir(boot.Name)
	if err != nil {
		return err
	}
	// Do not follow a substituted staging file. The digest is verified again in
	// the guest before any account directory is published.
	f, err := openImportState(dir)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	raw, err := json.Marshal(restoreRequest{Context: c, State: *boot.Import, Backend: boot.VM.Backend})
	if err != nil {
		return err
	}
	command := vmhost.Connect(boot.Name).GuestTool(ctx, session.VMBinaryPath, "restore-store")
	command.Stdin = io.MultiReader(bytes.NewReader(append(raw, '\n')), f)
	flush := vmhost.Notices(errw).AttachTool(ctx, command)
	defer flush()
	return command.Run()
}

// checkImportMappings refuses a --mount-map whose OLD covers no host folder of
// the backup. It would change nothing, and on the same host the new space
// would then share the original project.
func checkImportMappings(cmd *cobra.Command, m spacearchive.Manifest, seed *controller.StoreBundle) error {
	requested, _ := cmd.Flags().GetStringArray("mount-map")
	if len(requested) == 0 {
		return nil
	}
	vmState, err := layout.AccountStateRoot()
	if err != nil {
		return err
	}
	var folders []string
	add := func(p string) string {
		if filepath.IsAbs(p) && !pathWithinRoot(p, vmState) {
			folders = append(folders, p)
		}
		return p
	}
	add(seed.Settings.DefaultWorkdir)
	for _, mount := range m.Bootstrap.Mounts {
		add(mount.Source)
	}
	for _, raw := range seed.Boxes {
		cfg, err := agentbox.ParseManifest(raw)
		if err != nil {
			return nil // the import names this box and its problem
		}
		if cfg.Workdir.IsHost() {
			add(cfg.Workdir.Canonical)
		}
		for _, mount := range cfg.Mounts {
			add(mount.Source)
		}
		if _, err := rebindTriggers(cfg.Triggers, cfg.Space, cfg.Space, add); err != nil {
			return nil // as above
		}
	}
	slices.Sort(folders)
	folders = slices.Compact(folders)
	for _, value := range requested {
		old, _, ok := strings.Cut(value, "=")
		if !ok || !filepath.IsAbs(old) || filepath.Clean(old) != old {
			continue // the import refuses its form
		}
		if slices.ContainsFunc(folders, func(p string) bool { _, ok := mapHostPath(p, old, old); return ok }) {
			continue
		}
		var list strings.Builder
		for _, folder := range folders {
			list.WriteString("  " + quoteImportLine(folder) + "\n")
		}
		text := fmt.Sprintf("--mount-map %s: this backup has no such host folder. Nothing was imported.\nIts host folders are:\n%sRun the import again with one of them, or a folder above it, as OLD.",
			quoteImportLine(old), list.String())
		return asUserError(errors.New(text))
	}
	return nil
}

// importStartError words a failed first start of an import. Making the space
// smaller is advised only while space set can do it: with a stopped VM, or
// with none because the backend refused the size.
func importStartError(ctx context.Context, boot *spaceconfig.Bootstrap, cause error) error {
	name := boot.Name
	if requireResourceVMStopped(ctx, boot) == nil || importTooLargeForVM(ctx, boot) {
		return fmt.Errorf("import incomplete; new space retained. If this computer is smaller than the old one, run yoloctl space set %s --cpus N --memory SIZE first. Then use space start %s, or space destroy %s to discard it: %w", name, name, name, cause)
	}
	return fmt.Errorf("import incomplete; new space retained; inspect then use space start %s or space destroy %s: %w", name, name, cause)
}

// mapHostPath moves a host path from the folder old to next. The account state
// in the VM is no host path.
func mapHostPath(p, old, next string) (string, bool) {
	state, err := layout.AccountStateRoot()
	if err != nil || !filepath.IsAbs(p) || pathWithinRoot(p, state) || !pathWithinRoot(p, old) {
		return p, false
	}
	return filepath.Join(next, strings.TrimPrefix(p, old)), true
}

func validateImportedGrants(cfg *agentbox.Config, space *spaceconfig.Config) error {
	check := func(p string, writable bool) error {
		canonical, _, err := canonicalizeMountArg(p)
		if err != nil {
			return err
		}
		if canonical != p {
			return fmt.Errorf("imported bind %s changed its host alias; remap it explicitly", p)
		}
		if err := rejectSpaceHostPath(p, space); err != nil {
			return err
		}
		grant, ok := space.GrantFor(p)
		if !ok || writable && !grant.Writable {
			return fmt.Errorf("imported box %s bind is outside its space grants", cfg.Name)
		}
		return nil
	}
	if cfg.Workdir.IsHost() {
		if err := check(cfg.Workdir.Canonical, cfg.WorkdirWritable()); err != nil {
			return err
		}
	}
	for _, m := range cfg.Mounts {
		if dest := managedStateDest(cfg); m.IsTmpfs() || dest != "" && m.Target == dest {
			continue
		}
		if err := check(m.Source, !m.ReadOnly); err != nil {
			return err
		}
	}
	return nil
}
