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
	"time"

	"github.com/leogr/yoloctl/internal/accountstate"
	"github.com/leogr/yoloctl/internal/boxtemplate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/lima"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/recipe"
	"github.com/leogr/yoloctl/internal/session"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/spaceenv"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/leogr/yoloctl/internal/vmapi"
	"golang.org/x/sys/unix"
)

// shareMounts gives the saved shares their places, once none of them lies in
// yoloctl's own storage.
func shareMounts(boot *spaceconfig.Bootstrap) ([]vmhost.Mount, error) {
	var mounts []vmhost.Mount
	identity := &spaceconfig.Config{AccountDiskID: boot.DiskID}
	for _, m := range boot.Mounts {
		if err := rejectExistingSpaceHostPath(m.Source, identity); err != nil {
			return nil, err
		}
		mounts = append(mounts, vmhost.Mount{Location: m.Source, Writable: m.Writable})
	}
	return placeShares(mounts), nil
}

func controllerMounts(boot *spaceconfig.Bootstrap) ([]vmhost.Mount, error) {
	mounts, err := shareMounts(boot)
	if err != nil {
		return nil, err
	}
	root, err := layout.ConfigRoot()
	if err != nil {
		return nil, err
	}
	for _, kind := range []string{"agents", "features", "capabilities", boxtemplate.TemplateCatalog, recipe.Catalog} {
		path := filepath.Join(root, kind)
		if err := os.MkdirAll(path, 0o700); err != nil {
			return nil, err
		}
		if st, err := os.Lstat(path); err != nil || !st.IsDir() {
			return nil, fmt.Errorf("catalog %s must be a directory, not a symlink", path)
		}
		canonical, err := filepath.EvalSymlinks(path)
		if err != nil {
			return nil, err
		}
		mounts = append(mounts, vmhost.Mount{Location: canonical, MountPoint: filepath.Join(spaceenv.CatalogRoot, kind), Uncached: true})
	}
	return mounts, nil
}

var deployControllerInfrastructure = nativeInfrastructure
var pingDeployedController = controllerControl

func nativeInfrastructure(ctx context.Context, space, action string, input any, out, errw io.Writer) error {
	cmd := vmhost.ShellCommand(ctx, space, "sudo", session.VMBinaryPath, "controller-internal", action)
	if input != nil {
		raw, err := json.Marshal(input)
		if err != nil {
			return err
		}
		cmd.Stdin = bytes.NewReader(raw)
	}
	stderr, flush := infraStderr(errw, action)
	defer flush()
	cmd.Stdout = out
	stop := lima.AttachDiagnosticStderr(ctx, cmd, stderr)
	defer stop()
	return cmd.Run()
}

// callHostController does not boot or install anything. Host lifecycle is the
// only place that can select a deployment or bring a stopped space online.
func callHostController(ctx context.Context, boot *spaceconfig.Bootstrap, req controller.Request, streams controller.ClientIO) error {
	bridge := vmhost.ShellCommand(ctx, boot.Name, "sudo", session.VMBinaryPath, "controller-internal", "connect")
	flush := attachControllerBridgeStderr(ctx, bridge, req, streams)
	defer flush()
	streams.DialExecMirror = func(ctx context.Context) (io.ReadWriteCloser, error) {
		bridge := vmhost.ShellCommand(ctx, boot.Name, "sudo", session.VMBinaryPath, "controller-internal", "connect")
		bridge.Stderr = io.Discard
		return controller.StartTransport(bridge)
	}
	conn, err := controller.StartTransport(bridge)
	if err != nil {
		return &controller.BeforeRequestError{Cause: err}
	}
	hello := controller.Hello{Protocol: controller.ProtocolVersion, Bundle: boot.Bundle, Space: boot.Name, Generation: boot.Generation}
	return controller.Call(ctx, conn, hello, req, streams)
}

var controllerSpaceLookup = findSpaceInstance

func controllerSpaceBootstrap(space string) (*spaceconfig.Bootstrap, error) {
	boot, err := loadRequiredSpaceBootstrap(space)
	if err != nil {
		return nil, err
	}
	if boot.ImageUpdate != nil {
		return nil, vmhost.PendingImageUpdate(boot)
	}
	identity, err := controller.ExecutableIdentity()
	if err != nil {
		return nil, err
	}
	if boot.Bundle != identity {
		return nil, asUserError(errors.New(selectedBuildRemedy(space, boot.Bundle, identity)))
	}
	return boot, nil
}

// selectedBuildRemedy says that a space selects another controller build
// than this CLI, and how to use the selected one or select this one.
func selectedBuildRemedy(space, bundle, identity string) string {
	return fmt.Sprintf("Space %s selects controller bundle %s. This CLI is %s. Use the selected build or run yoloctl space upgrade %s on the host to switch builds and update box declarations.", space, bundle, identity, space)
}

func checkControllerSpace(ctx context.Context, space string) (*spaceconfig.Bootstrap, error) {
	boot, err := controllerSpaceBootstrap(space)
	if err != nil {
		return nil, err
	}
	inst, found, err := controllerSpaceLookup(ctx, space)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if inst.Status == "Paused" && inst.StatusDetail != "" {
		return nil, asUserError(errors.New(inst.StatusDetail))
	}
	if !found || inst.Status != "Running" {
		return nil, asUserError(controllerSpaceNotRunning{space: space, stopped: inst.Status == "Stopped" && found, missing: !found})
	}
	return boot, nil
}

func controllerControl(ctx context.Context, boot *spaceconfig.Bootstrap, method string, errw io.Writer) error {
	return callHostController(ctx, boot, controller.Request{
		ID: rand.Text(), Method: method, Space: boot.Name, Dash: -1,
	}, controller.ClientIO{Out: io.Discard, Err: errw})
}

// A replacement VM may be running before its controller was installed. Only
// an explicit inactive/failed service result permits deployment after a failed
// drain; an unavailable or active controller must retain its operation boundary.
func drainControllerForDeployment(drain func(io.Writer) error, state func() ([]byte, error), errw io.Writer) error {
	var log bytes.Buffer
	if err := drain(&log); err != nil {
		raw, probeErr := state()
		if probeErr != nil {
			return fmt.Errorf("cannot establish controller state: %w", probeErr)
		}
		switch string(bytes.TrimSpace(raw)) {
		case "inactive", "failed":
			return nil
		default:
			_, _ = io.Copy(errw, &log)
			return fmt.Errorf("running controller is unavailable; refusing to interrupt its operations: %w", err)
		}
	}
	return nil
}

// startControllerSpace runs only under the host lifecycle lock. initialize is
// a one-time seed from creation or an explicit import, never host desired
// state for an already activated controller.
func startControllerSpace(ctx context.Context, boot *spaceconfig.Bootstrap, update bool, initialize *controller.StoreBundle, errw io.Writer) error {
	if boot.ImageUpdate != nil {
		return vmhost.PendingImageUpdate(boot)
	}
	return cliRunStep(ctx, "Starting controller", func(ctx context.Context) error {
		return startControllerSpaceImpl(ctx, boot, update, initialize, errw)
	})
}

// These seams keep boot-authority race tests independent of a live hypervisor.
type controllerDeploymentVM interface {
	AccountDisk(context.Context, string) (*vmhost.DiskInfo, error)
	CreateAccountDisk(context.Context, string) error
	RequireAccountDisk(context.Context, string, string) error
	AccountDiskBlank(context.Context, string) (bool, error)
	CreateWithSpec(context.Context, string, vmhost.Spec) error
	SetResources(context.Context, string, vmapi.Resources) error
	SetInstanceMounts(string, []vmhost.Mount) error
	SetAccountDisk(string, string, bool) error
	Start(context.Context, string) error
}

var newDeploymentVM = func() controllerDeploymentVM { return vmhost.New() }
var lookupDeploymentVM = findSpaceInstance

// Seams for the deployment's companion install and its first account-storage
// request, which runs in that companion.
var (
	installControllerBinary = func(ctx context.Context, space string) error {
		return session.EnsureVMBinary(ctx, container.New(space))
	}
	initializeAccountDisk = accountstate.ExecuteForDisk
)

// installAndInitializeDisk installs this build's companion in the started VM,
// then initializes a data disk whose UUID is not known yet through it: the
// companion serves the request. The UUID is saved, with the format permission
// revoked first, only once the disk reported it.
func installAndInitializeDisk(ctx context.Context, boot *spaceconfig.Bootstrap, vm controllerDeploymentVM) error {
	if boot.DiskUUID == "" && !boot.Initializing {
		return errors.New("data disk has no initialization authority")
	}
	if err := cliRunStep(ctx, "Installing controller binary", func(ctx context.Context) error { return installControllerBinary(ctx, boot.Name) }); err != nil {
		return err
	}
	if boot.DiskUUID != "" {
		return nil
	}
	disk, err := initializeAccountDisk(ctx, boot.Name, boot.DiskID, boot.DiskUUID, boot.UID, boot.GID, accountstate.Request{Action: "initialize"})
	if err != nil {
		return err
	}
	if disk.UUID == "" {
		return errors.New("data disk did not report its UUID")
	}
	if err := vm.SetAccountDisk(boot.Name, boot.DiskID, false); err != nil {
		return err
	}
	boot.DiskUUID, boot.Initializing = disk.UUID, false
	return boot.Save()
}

// Only the explicit image-update transaction may deploy a selected checkpoint.
func startControllerSpaceImpl(ctx context.Context, boot *spaceconfig.Bootstrap, update bool, initialize *controller.StoreBundle, errw io.Writer) error {
	if err := validateInstancePaths(boot.VM.Backend, boot.Name); err != nil {
		return asUserError(err)
	}
	if boot.VM.Backend != "firecracker" {
		if err := checkSpaceOpenShellImage(ctx, boot); err != nil {
			return err
		}
	}
	identity, err := controller.ExecutableIdentity()
	if err != nil {
		return err
	}
	if boot.Bundle != "" && boot.Bundle != identity && !update {
		return asUserError(fmt.Errorf("Space %s selects a different controller build. Use the selected build or run yoloctl space upgrade %s on the host to switch builds and update box declarations.", boot.Name, boot.Name)) //nolint:staticcheck // approved sentence
	}
	vm := newDeploymentVM()
	if boot.Initializing && boot.DiskUUID == "" && initialize != nil {
		disk, err := vm.AccountDisk(ctx, boot.DiskID)
		if err != nil {
			return err
		}
		if disk == nil {
			dir, err := vmhost.AccountDiskDir(boot.DiskID)
			if err != nil {
				return err
			}
			// A creation cut short can leave the folder without its disk.
			if err := unix.Rmdir(dir); err != nil && !errors.Is(err, os.ErrNotExist) {
				return errors.New("pending disk metadata exists but is unreadable; inspect it before retrying")
			}
			if err := vm.CreateAccountDisk(ctx, boot.DiskID); err != nil {
				return err
			}
		}
	}
	if err := vm.RequireAccountDisk(ctx, boot.Name, boot.DiskID); err != nil {
		return err
	}
	inst, found, err := lookupDeploymentVM(ctx, boot.Name)
	if err != nil {
		return err
	}
	if inst.Status == "Paused" && inst.StatusDetail != "" {
		return asUserError(errors.New(inst.StatusDetail))
	}
	running := found && inst.Status == "Running"
	if running {
		if err := checkSpaceOpenShellImage(ctx, boot); err != nil {
			return err
		}
	}
	if !running {
		if err := checkSharedFolders(ctx, boot); err != nil {
			return err
		}
	}
	if running && boot.Bundle != "" {
		if boot.Bundle == identity && !update {
			// A healthy matching controller needs no rewrites or restart.
			if err := controllerControl(ctx, boot, "control.ping", io.Discard); err == nil {
				if initialize != nil {
					var raw bytes.Buffer
					if err := nativeInfrastructure(ctx, boot.Name, "store-state", nil, &raw, errw); err != nil {
						return err
					}
					var state controller.StoreState
					if err := json.Unmarshal(raw.Bytes(), &state); err != nil {
						return err
					}
					digest, err := initialize.Digest(boot)
					if err != nil || !state.Activated || digest != state.Digest {
						return errors.New("active initialization checkpoint differs; recovery required")
					}
				}
				return nil
			}
		}
		if err := drainControllerForDeployment(func(log io.Writer) error {
			return drainBeforeDeployment(ctx, boot, log)
		}, func() ([]byte, error) {
			return vmhost.ControllerService(ctx, boot.Name, "state").Output()
		}, errw); err != nil {
			return err
		}
	}
	mounts, err := controllerMounts(boot)
	if err != nil {
		return err
	}
	if !running {
		format := false
		if boot.Initializing && boot.DiskUUID == "" {
			format, err = vm.AccountDiskBlank(ctx, boot.DiskID)
			if err != nil {
				return fmt.Errorf("check pending data disk initialization: %w", err)
			}
		}
		if !found {
			if boot.VM.Backend == "firecracker" {
				cliInfo(logging.Host, "formatting the %s system disk…", diskLabel(boot.VM.Disk))
			}
			if err := cliRunStep(ctx, "Preparing VM system disk", func(ctx context.Context) error {
				return vm.CreateWithSpec(ctx, boot.Name, vmhost.Spec{Mounts: mounts, DiskID: boot.DiskID, Format: format, CPUs: boot.VM.CPUs, Memory: boot.VM.Memory, Disk: boot.VM.Disk, Image: boot.VM.Image})
			}); err != nil {
				return err
			}
			if err := bootConfiguredVM(ctx, boot, vm, mounts); err != nil {
				return err
			}
		} else if err := bootExistingVM(ctx, boot, vm, mounts, format); err != nil {
			return err
		}
		if err := checkSpaceOpenShellImage(ctx, boot); err != nil {
			var mismatch *spaceVMCompatibilityError
			if found && inst.Status == "Stopped" && errors.As(err, &mismatch) {
				return &bootedRetainedVMError{err}
			}
			return err
		}
	}
	if err := installAndInitializeDisk(ctx, boot, vm); err != nil {
		return err
	}
	selectBuild := func() {
		if boot.Bundle != identity {
			boot.Bundle, boot.Generation = identity, rand.Text()
		}
	}
	// A new VM has this build's program now. Select it before the chat
	// download: a later upgrade deploys the saved selection with that program.
	if err := provisionLimaChat(ctx, boot, func() error {
		selectBuild()
		return boot.Save()
	}, errw); err != nil {
		return err
	}
	selectBuild()
	root, err := controllerConfigRoot()
	if err != nil {
		return err
	}
	restoredImport := boot.Import != nil
	if restoredImport {
		if err := restoreControllerSpace(ctx, boot, boot.Context(root), errw); err != nil {
			return err
		}
		boot.Import = nil
	}
	// Publish boot authority before opening guest admission. A failed deployment
	// retains the bootstrap and initialization seed for explicit lifecycle retry.
	if err := boot.Save(); err != nil {
		return err
	}
	if err := deployInitializedController(ctx, boot, root, initialize, errw); err != nil {
		return err
	}
	if restoredImport {
		if err := completeHostImport(ctx, root, boot); err != nil {
			_, _ = fmt.Fprintf(errw, "Host import receipt still needs completion: %v\n", err)
		}
	}
	return nil
}

func provisionLimaChat(ctx context.Context, boot *spaceconfig.Bootstrap, pending func() error, errw io.Writer) error {
	if boot.VM.Backend != "lima" && boot.VM.Backend != "" {
		return nil
	}
	if err := lima.ProvisionChat(ctx, boot.Name, pending, errw); err != nil {
		return fmt.Errorf("provision Lima chat profile: %w. If provisioning keeps failing, %s", err, limaChatReplacementRemedy(boot.Name))
	}
	return nil
}

// bootedRetainedVMError records a typed compatibility failure discovered
// after this invocation booted an existing stopped VM, before deployment.
type bootedRetainedVMError struct{ error }

func (e *bootedRetainedVMError) Unwrap() error { return e.error }

func bootExistingVM(ctx context.Context, boot *spaceconfig.Bootstrap, vm controllerDeploymentVM, mounts []vmhost.Mount, format bool) error {
	if err := vm.SetInstanceMounts(boot.Name, mounts); err != nil {
		return err
	}
	if err := vm.SetAccountDisk(boot.Name, boot.DiskID, format); err != nil {
		return err
	}
	return bootConfiguredVM(ctx, boot, vm, mounts)
}

func bootConfiguredVM(ctx context.Context, boot *spaceconfig.Bootstrap, vm controllerDeploymentVM, mounts []vmhost.Mount) error {
	if err := applySpaceBootResources(ctx, boot, vm); err != nil {
		return err
	}
	if err := checkSharedFolders(onlyLookAtFolders(ctx), boot); err != nil {
		return err
	}
	if err := vmhost.CheckBootFolders(boot.VM.Backend, mounts); err != nil {
		return err
	}
	return startSpaceVM(ctx, boot, vm)
}

func controllerConfigRoot() (string, error) {
	root, err := layout.ConfigRoot()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(root)
}

func deployInitializedController(ctx context.Context, boot *spaceconfig.Bootstrap, root string, initialize *controller.StoreBundle, errw io.Writer) error {
	deployment := controllerDeployment{Context: boot.Context(root), Initialize: initialize}
	if err := cliRunStep(ctx, "Deploying controller", func(ctx context.Context) error {
		return deployControllerInfrastructure(ctx, boot.Name, "deploy", deployment, io.Discard, errw)
	}); err != nil {
		return err
	}
	return waitControllerReady(ctx, func(probe context.Context) error {
		return pingDeployedController(probe, boot, "control.ping", io.Discard)
	})
}

// Controller readiness is a silent, total installation budget, not a measure
// of guest progress. Each individual diagnostic ping keeps its ordinary bound.
const controllerReadyTimeout = 2 * time.Minute

func waitControllerReady(ctx context.Context, ping func(context.Context) error) error {
	readyCtx, cancel := context.WithTimeout(ctx, controllerReadyTimeout)
	defer cancel()
	for {
		if err := readyCtx.Err(); err != nil {
			return fmt.Errorf("controller did not become ready: %w", err)
		}
		probe, stop := context.WithTimeout(readyCtx, vmhost.GuestProbeTimeout)
		err := ping(probe)
		stop()
		// Cancellation wins even if the transport returned a simultaneous success.
		if cause := readyCtx.Err(); cause != nil {
			return fmt.Errorf("controller did not become ready: %w", errors.Join(cause, err))
		}
		if err == nil || controller.RefusedAsOlder(err) {
			return err
		}
		select {
		case <-readyCtx.Done():
			return fmt.Errorf("controller did not become ready: %w", errors.Join(readyCtx.Err(), err))
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// The calls a space stop makes into the VM. Tests replace them.
var (
	spaceStopControl   = controllerControl
	spaceStopWorkloads = runStopWorkloads
	gracefulVMStop     = func(ctx context.Context, name string) error { return vmhost.New().Stop(ctx, name) }
)

// stopControllerSpace stops the space's boxes and VM. progress shows each box
// stop as a step inside the caller's step (space stop); destroy, recreate and
// export's restore of a stopped VM keep their output as it was.
//
// The boxes stop once the space is closed, also beside an operation that goes
// on. Their stop has no limit but ctx. The drain call stays open until the VM
// is off: given up, it would reopen the space beside the stops.
func stopControllerSpace(ctx context.Context, boot *spaceconfig.Bootstrap, errw io.Writer, progress bool) error {
	inst, found, err := findSpaceInstance(ctx, boot.Name)
	if err != nil || !found || inst.Status == "Stopped" {
		return err
	}
	if inst.Status == "Paused" && inst.StatusDetail != "" {
		return asUserError(errors.New(inst.StatusDetail))
	}
	drain := startSpaceDrain(ctx, boot)
	defer func() {
		// A drain that ends before it drained reopens the space by itself.
		if drain.end() == nil && ctx.Err() != nil {
			reopenStoppedSpace(ctx, boot, errw)
		}
	}()
	err = drain.spaceClosed(ctx, boot, errw)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		cliWarn(logging.Host, "controller drain unavailable: %v", err)
	} else {
		// Root-only cleanup is callable after admission closes.
		err := spaceStopWorkloads(ctx, boot.Name, errw, stopWorkloadsRequest{Progress: progress})
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			cliWarn(logging.Host, "workload cleanup failed: %v", err)
		}
	}
	graceful, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if err := cliRunStep(graceful, "Stopping VM", func(ctx context.Context) error { return gracefulVMStop(ctx, boot.Name) }); err == nil || errors.Is(err, vmapi.ErrHostStoragePaused) {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	cliWarn(logging.Host, "graceful shutdown failed; forcing VM stop; unflushed writes may be lost")
	return cliRunStep(ctx, "Forcing VM stop", func(ctx context.Context) error { return forceVMStop(ctx, boot.Name) })
}

// spaceDrain is a drain call that goes on while its caller works. log and err
// belong to the call until done is closed.
type spaceDrain struct {
	cancel context.CancelFunc
	done   chan struct{}
	log    bytes.Buffer
	err    error
}

func startSpaceDrain(ctx context.Context, boot *spaceconfig.Bootstrap) *spaceDrain {
	ctx, cancel := context.WithCancel(ctx)
	d := &spaceDrain{cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(d.done)
		d.err = spaceStopControl(ctx, boot, "control.drain", &d.log)
	}()
	return d
}

// end ends the call and returns its result: nil when the space was drained.
func (d *spaceDrain) end() error {
	d.cancel()
	<-d.done
	return d.err
}

// spaceClosed waits until the space takes no new operations: the drain
// succeeded, or it still waits for one and the controller answers that it is
// in maintenance. A busy controller and a VM that answers nothing look the same
// from here, so it asks again until two minutes are over.
func (d *spaceDrain) spaceClosed(ctx context.Context, boot *spaceconfig.Bootstrap, errw io.Writer) error {
	ended := func() error {
		_, _ = io.Copy(errw, &d.log)
		return d.err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	select {
	case <-d.done:
		return ended()
	case <-time.After(90 * time.Second):
	}
	for {
		try, stop := context.WithTimeout(ctx, vmhost.GuestProbeTimeout)
		err := spaceStopControl(try, boot, "control.ping", io.Discard)
		stop()
		var refused *controller.ExitError
		closed := errors.As(err, &refused) && refused.Message == controller.InMaintenance
		select {
		case <-d.done:
			return ended()
		default:
		}
		if closed {
			return nil
		}
		// A plain answer means that the drain has not arrived yet.
		select {
		case <-d.done:
			return ended()
		case <-ctx.Done():
			if err == nil {
				err = ctx.Err()
			}
			return err
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// reopenStoppedSpace takes commands again after a stop that ended before its
// VM did. The caller has left, so the call has a time limit of its own.
func reopenStoppedSpace(ctx context.Context, boot *spaceconfig.Bootstrap, errw io.Writer) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
	defer cancel()
	inst, found, err := findSpaceInstance(ctx, boot.Name)
	if err == nil {
		if !found || inst.Status != "Running" {
			return
		}
		err = spaceStopControl(ctx, boot, "control.resume", errw)
	}
	if err != nil {
		cliWarn(logging.Host, "the controller stays in maintenance; start the space to reopen it: %v", err)
	}
}

// drainBeforeDeployment drains the running controller before this build is
// installed. A released older controller refuses this build's hello before it
// reads a request; it is drained in its own protocol, so its operations still
// finish first, as in an upgrade between builds of one protocol. Every other
// request, this drain's first attempt included, uses callHostController.
func drainBeforeDeployment(ctx context.Context, boot *spaceconfig.Bootstrap, log io.Writer) error {
	err := controllerControl(ctx, boot, "control.drain", log)
	if !controller.RefusedAsOlder(err) {
		return err
	}
	bridge := vmhost.ShellCommand(ctx, boot.Name, "sudo", session.VMBinaryPath, "controller-internal", "connect")
	flush := lima.AttachFilteredStderrContext(ctx, bridge, log, nil)
	defer flush()
	conn, err := controller.StartTransport(bridge)
	if err != nil {
		return err
	}
	hello := controller.Hello{Bundle: boot.Bundle, Space: boot.Name, Generation: boot.Generation}
	return controller.DrainOlder(ctx, conn, hello, rand.Text(), log)
}
