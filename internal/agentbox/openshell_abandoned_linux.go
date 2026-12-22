//go:build linux

package agentbox

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"

	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/openshell"
	"github.com/leogr/yoloctl/internal/openshellrelease"
	"github.com/leogr/yoloctl/internal/operator"
	"github.com/leogr/yoloctl/internal/sandbox"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"golang.org/x/sys/unix"
)

// A create killed after its container exists and before the box's first
// current.json leaves a box that start, destroy and recreate could not read
// (bug-first-prepare-cut-box-stuck). Destroy and recreate admit it as an
// abandoned first start and perform create's own cleanup for it; start,
// policy restart and reads say what they found.

// abandonedFirstStartEnv is what the admission and the removal use. The live
// applier supplies the engine, the VM-root runtime folder and the box's
// socket directory; tests supply recording fakes.
type abandonedFirstStartEnv struct {
	current           spaceenv.Context
	inspect           func(context.Context, string) (*container.Details, error)
	admitFolder       func(context.Context, string, openshell.HelperLaunch) (abandonedFolder, error)
	openSocket        func(string) (abandonedSocket, error)
	verifyStorage     func(context.Context) error
	removeContainerID func(context.Context, string) error
	removeEndpoint    func(operator.Endpoint) error
	removeFolders     func(context.Context, string) error
	stopContainerID   func(context.Context, string) error
	// operatorCleanup prepares the ordinary removal's operator steps with
	// the given ownership check (prepareNativeOperatorCleanup).
	operatorCleanup func(ctx context.Context, name, cid string, owned func(context.Context) error) (nativeOperatorSteps, error)
	notice          func(string)
}

// abandonedFolder is the admitted runtime folder
// (openshell.NativeAbandonedFirstStart).
type abandonedFolder interface {
	Verify(context.Context) error
	RemoveAfterContainerRemoval(context.Context) error
	Close() error
}

// abandonedSocket is the box's socket directory, held from the admission.
type abandonedSocket interface {
	// Check refuses when the directory holds a session socket.
	Check() error
	Remove() error
	Close() error
}

type nativeSocketDirectory struct {
	name string
	open func(string) (*os.File, error)
	file *os.File // nil: the directory did not exist at the admission
}

// openAbandonedSocket opens the box's socket directory for the admission.
// /run/yoloctl is a tmpfs, so a VM stop since the cut removed the directory
// while the container survived; a missing directory holds no session socket.
func openAbandonedSocket(open func(string) (*os.File, error), name string) (abandonedSocket, error) {
	file, err := open(name)
	if errors.Is(err, unix.ENOENT) {
		return nativeSocketDirectory{name: name, open: open}, nil
	}
	if err != nil {
		return nil, err
	}
	return nativeSocketDirectory{name: name, open: open, file: file}, nil
}

// Check also requires that the directory is still the one admitted, as
// create's leftover check does: the same directory, or still none.
func (s nativeSocketDirectory) Check() error {
	current, err := s.open(s.name)
	if s.file == nil {
		switch {
		case errors.Is(err, unix.ENOENT):
			return nil
		case err == nil:
			_ = current.Close()
			return errors.New("the box's socket directory appeared after it was checked")
		default:
			return err
		}
	}
	if err != nil {
		return err
	}
	defer func() { _ = current.Close() }()
	before, err := s.file.Stat()
	if err != nil {
		return err
	}
	if after, err := current.Stat(); err != nil || !os.SameFile(before, after) {
		return errors.New("the box's socket directory changed after it was checked")
	}
	switch err := verifyForwardSocket(s.file); {
	case errors.Is(err, unix.ENOENT):
		return nil
	case err == nil:
		return errors.New("its socket directory holds a session socket, which only a started box has")
	default:
		return fmt.Errorf("its socket directory could not be read as holding no session socket (%v)", err)
	}
}

func (s nativeSocketDirectory) Remove() error {
	if s.file == nil {
		return nil
	}
	return removeOwnedNativeSSHSocket(s.file)
}

func (s nativeSocketDirectory) Close() error {
	if s.file == nil {
		return nil
	}
	return s.file.Close()
}

func (a LiveApplier) abandonedFirstStartEnv(force bool) (abandonedFirstStartEnv, error) {
	current := spaceenv.Current()
	if current == nil || os.Geteuid() != 0 || os.Getegid() != 0 || a.Client == nil {
		return abandonedFirstStartEnv{}, errors.New("abandoned first start admission requires native VM-root infrastructure")
	}
	return abandonedFirstStartEnv{
		current: *current,
		inspect: a.Client.Inspect,
		admitFolder: func(ctx context.Context, name string, launch openshell.HelperLaunch) (abandonedFolder, error) {
			artifacts, err := openshell.RuntimeDirectory(launch.Qualification)
			if err != nil {
				return nil, err
			}
			manifest, err := readRuntimeMetadata(filepath.Join(artifacts, "qualification.json"), 0o444)
			if err != nil {
				return nil, err
			}
			release, err := openshellrelease.LoadRecorded(manifest, launch.Qualification)
			if err != nil {
				return nil, err
			}
			if helper, err := release.Helper(runtime.GOARCH); err != nil || helper.BinarySHA256 != launch.HelperSHA256 {
				return nil, errors.New("the box's container does not select its qualified helper")
			}
			admitted, err := openshell.AdmitAbandonedFirstStart(ctx, openshell.AbandonedFirstStartIdentity{
				Space: current.Space, DiskID: current.DiskID, DiskUUID: current.DiskUUID, Box: name, Launch: launch, UID: current.UID, GID: current.GID,
			}, release)
			if err != nil {
				return nil, err
			}
			return admitted, nil
		},
		openSocket: func(name string) (abandonedSocket, error) {
			return openAbandonedSocket(openForwardSocketDirectory, name)
		},
		verifyStorage:     a.VerifyStorage,
		removeContainerID: a.Client.RemoveContainerID,
		removeEndpoint:    operator.RemoveEndpoint,
		removeFolders:     openshell.RemoveNativeIncarnationFolders,
		stopContainerID: func(ctx context.Context, cid string) error {
			return a.Client.StopContainerID(ctx, cid, force)
		},
		operatorCleanup: a.prepareNativeOperatorCleanup,
		notice: func(text string) {
			slog.Warn(text, slog.String("actor", "box"), slog.String("executor", "openshell"))
		},
	}, nil
}

// abandonedFirstStart is an admitted box: its container as inspected, its
// runtime folder and its socket directory, held open.
type abandonedFirstStart struct {
	details *container.Details
	launch  openshell.HelperLaunch
	folder  abandonedFolder
	socket  abandonedSocket
}

func (s *abandonedFirstStart) Close() error {
	return errors.Join(s.folder.Close(), s.socket.Close())
}

// admitAbandonedFirstStart is the one read-only admission, for start's text
// and for the removal alike. It refuses unless the exact container cid is
// this box's inactive native container, its folder holds only what create's
// reservation and a first preparation write, and its socket directory holds
// no session socket.
func admitAbandonedFirstStart(ctx context.Context, env abandonedFirstStartEnv, name, cid string) (*abandonedFirstStart, error) {
	d, err := env.inspect(ctx, cid)
	if err != nil {
		return nil, err
	}
	launch, err := abandonedFirstStartContainer(env.current, name, cid, d)
	if err != nil {
		return nil, err
	}
	folder, err := env.admitFolder(ctx, name, launch)
	if err != nil {
		return nil, err
	}
	socket, err := env.openSocket(name)
	if err != nil {
		return nil, errors.Join(err, folder.Close())
	}
	admitted := &abandonedFirstStart{details: d, launch: launch, folder: folder, socket: socket}
	if err := socket.Check(); err != nil {
		return nil, errors.Join(err, admitted.Close())
	}
	return admitted, nil
}

// nativeBoxContainer checks the inspected container as
// validateOpenShellRuntime does, without a record: this box's ordinary
// native container, bound to its control folder and socket directory.
func nativeBoxContainer(current spaceenv.Context, name, cid string, d *container.Details) (openshell.HelperLaunch, error) {
	if d == nil || d.ID != cid || !nativeLowerHex(cid, 32) || d.Privileged == nil || *d.Privileged {
		return openshell.HelperLaunch{}, errors.New("the box's container is not its exact ordinary native container")
	}
	launch, ok := openShellRuntimeEvidence(d)
	if !ok || launch.Protocol != openshell.HelperProtocol {
		return openshell.HelperLaunch{}, errors.New("the box's container has incomplete native launch evidence")
	}
	control := filepath.Join(current.DiskMount, "runtime", "openshell", "containers", launch.Incarnation)
	if d.Name != name || d.Labels[LabelSpace] != current.Space || d.Labels[LabelAgentbox] != name || d.Labels[openshell.LabelControlRoot] != control {
		return openshell.HelperLaunch{}, errors.New("the box's container belongs to another space, box or control folder")
	}
	sockets := 0
	for _, mount := range d.Mounts {
		if mount.Destination == sandbox.SocketDirContainer {
			sockets++
			if mount.Source != sandbox.SocketDirHost(name) || mount.ReadOnly {
				return openshell.HelperLaunch{}, errors.New("the box's container has a different socket directory bind")
			}
		}
	}
	if sockets != 1 {
		return openshell.HelperLaunch{}, errors.New("the box's container lacks its socket directory bind")
	}
	return launch, nil
}

// abandonedFirstStartContainer is nativeBoxContainer of an inactive
// container: what create's cleanup after a failed first start finds.
func abandonedFirstStartContainer(current spaceenv.Context, name, cid string, d *container.Details) (openshell.HelperLaunch, error) {
	launch, err := nativeBoxContainer(current, name, cid, d)
	if err != nil {
		return launch, err
	}
	if !nativeInactiveCleanupObservation(d) {
		return openshell.HelperLaunch{}, errors.New("the box's container is running or its state could not be confirmed")
	}
	return launch, nil
}

// abandonedFirstStartRefusal is a refusal to treat a box without its
// current.json as an abandoned first start. It keeps what the read found,
// which may be a finding or a read that failed, and claims no more.
func abandonedFirstStartRefusal(missing *NoRuntimeSelection, reason error) error {
	return fmt.Errorf("%w; it could not be confirmed as an interrupted first start: %w", missing, reason)
}

// prepareAbandonedFirstStartRemoval is destroy's and recreate's route for a
// box without current.json. Its effects are create's cleanup after a failed
// first start: the exact container, the operator endpoint, the socket and the
// runtime folder. No holder, forward or namespace exists to withdraw.
func (a LiveApplier) prepareAbandonedFirstStartRemoval(ctx context.Context, name, cid string, missing *NoRuntimeSelection, force bool) (*NativeContainerRemoval, error) {
	env, err := a.abandonedFirstStartEnv(force)
	if err != nil {
		return nil, &RemovalAdmissionRefusal{Box: name, Err: abandonedFirstStartRefusal(missing, err)}
	}
	return prepareAbandonedFirstStartRemoval(ctx, env, name, cid, missing)
}

// prepareSelectionPlainRemoval is destroy's and recreate's route for a box
// whose selection could not be read: the plain path when the container is
// this box's, else the selection's own error.
func (a LiveApplier) prepareSelectionPlainRemoval(ctx context.Context, name, cid string, force bool, cause error) (*NativeContainerRemoval, error) {
	if ctx.Err() != nil {
		return nil, cause
	}
	env, err := a.abandonedFirstStartEnv(force)
	if err != nil {
		return nil, cause
	}
	return prepareSelectionPlainRemoval(ctx, env, name, cid, cause)
}

func prepareSelectionPlainRemoval(ctx context.Context, env abandonedFirstStartEnv, name, cid string, cause error) (*NativeContainerRemoval, error) {
	launch, _, err := abandonedPlainIdentity(ctx, env, name, cid)
	if err != nil {
		return nil, cause
	}
	removal, err := prepareNativePlainRemoval(ctx, env, name, cid, launch, cause)
	if err != nil {
		return nil, errors.Join(cause, err)
	}
	return removal, nil
}

// abandonedRemovalProgress records only what this call's own rm returned.
type abandonedRemovalProgress struct {
	removeAttempted, removeAcknowledged bool
}

func prepareAbandonedFirstStartRemoval(ctx context.Context, env abandonedFirstStartEnv, name, cid string, missing *NoRuntimeSelection) (*NativeContainerRemoval, error) {
	admitted, err := admitAbandonedFirstStart(ctx, env, name, cid)
	if err != nil {
		if ctx.Err() != nil {
			return nil, err
		}
		// Destroy and recreate are the person's consent: unexpected contents
		// of the folder or the socket directory are one warning and the
		// plain path, once the exact container and the storage are this
		// box's. An uncertain engine or storage identity still refuses.
		launch, _, identity := abandonedPlainIdentity(ctx, env, name, cid)
		if identity != nil {
			return nil, &RemovalAdmissionRefusal{Box: name, Err: abandonedFirstStartRefusal(missing, errors.Join(err, identity))}
		}
		refusal := abandonedFirstStartRefusal(missing, err)
		removal, err := prepareNativePlainRemoval(ctx, env, name, cid, launch, refusal)
		if err != nil {
			return nil, &RemovalAdmissionRefusal{Box: name, Err: errors.Join(refusal, err)}
		}
		return removal, nil
	}
	endpoint := operator.Endpoint{Box: name, Incarnation: admitted.details.Labels[operator.IncarnationLabel]}
	var progress abandonedRemovalProgress
	result := &NativeContainerRemoval{cid: cid, close: admitted.Close}
	result.describe = func(describeCtx context.Context, failure error) error {
		return describeAbandonedRemovalFailure(describeCtx, env, name, cid, progress, failure)
	}
	result.remove = func(removeCtx context.Context) error {
		// Everything the admission read, again, before the one engine effect.
		if err := env.verifyStorage(removeCtx); err != nil {
			return err
		}
		if err := admitted.folder.Verify(removeCtx); err != nil {
			return err
		}
		if err := admitted.socket.Check(); err != nil {
			return err
		}
		observed, err := env.inspect(removeCtx, cid)
		if err != nil {
			return err
		}
		launch, err := abandonedFirstStartContainer(env.current, name, cid, observed)
		if err != nil {
			return err
		}
		if launch != admitted.launch {
			return errors.New("the box's container changed after it was checked")
		}
		if err := removeCtx.Err(); err != nil {
			return err
		}
		// As in the removal protocol: one rm under its own fail-safe, detached
		// from the caller; a cut-off rm is a lost reply, never retried, and
		// nothing after it runs.
		cleanup := newDetachedCleanup(removeCtx)
		progress.removeAttempted = true
		if err := cleanup.step(func(step context.Context) error { return env.removeContainerID(step, cid) }); err != nil {
			if cleanup.cutOff.Load() {
				return &NativeEffectsUncertain{Cause: fmt.Errorf("native removal of box %s's container was not acknowledged; no retry: %w", name, err)}
			}
			return fmt.Errorf("native removal CID removal: %w", err)
		}
		progress.removeAcknowledged = true
		// After the rm ACK, create's own leftover check and cleanup order:
		// storage, the folder and the socket directory, then the endpoint,
		// the socket and the folder.
		if err := cleanup.step(env.verifyStorage); err != nil {
			return err
		}
		if err := cleanup.step(admitted.folder.Verify); err != nil {
			return err
		}
		if err := admitted.socket.Check(); err != nil {
			return err
		}
		if endpoint.Incarnation != "" {
			if err := env.removeEndpoint(endpoint); err != nil {
				return err
			}
		}
		if err := admitted.socket.Remove(); err != nil {
			return err
		}
		if err := cleanup.step(admitted.folder.RemoveAfterContainerRemoval); err != nil {
			return err
		}
		env.notice(abandonedFirstStartNotice(name))
		return nil
	}
	return result, nil
}

// abandonedPlainIdentity is what the plain path needs before any effect: the
// storage verified and the exact container this box's native one, by its
// own labels, launch evidence and binds. It may be running.
func abandonedPlainIdentity(ctx context.Context, env abandonedFirstStartEnv, name, cid string) (openshell.HelperLaunch, *container.Details, error) {
	if err := env.verifyStorage(ctx); err != nil {
		return openshell.HelperLaunch{}, nil, err
	}
	d, err := env.inspect(ctx, cid)
	if err != nil {
		return openshell.HelperLaunch{}, nil, err
	}
	launch, err := nativeBoxContainer(env.current, name, cid, d)
	return launch, d, err
}

// prepareNativePlainRemoval removes a box whose own folders could not be
// read as expected (no current.json with unexpected contents, or a
// selection that could not be read): one warning (at the removal, not at a
// preflight), one engine stop and one engine removal of the exact
// container, each confirmed, then the endpoint, the socket and both box
// folders by the container's incarnation label. A stop or removal that is
// not confirmed, a container that is not inactive after the stop, or
// storage that cannot be verified after the removal ends it with no file
// deleted.
func prepareNativePlainRemoval(ctx context.Context, env abandonedFirstStartEnv, name, cid string, launch openshell.HelperLaunch, cause error) (*NativeContainerRemoval, error) {
	// The ordinary removal's operator steps, owned by the container's own
	// labels: its live listener is retired before the stop and its
	// registrations are withdrawn after the rm.
	owned := func(check context.Context) error {
		observed, _, err := abandonedPlainIdentity(check, env, name, cid)
		if err == nil && observed != launch {
			err = errors.New("the box's container changed after it was checked")
		}
		return err
	}
	ops, err := env.operatorCleanup(ctx, name, cid, owned)
	if err != nil {
		return nil, err
	}
	var progress abandonedRemovalProgress
	result := &NativeContainerRemoval{cid: cid, close: ops.Close}
	result.describe = func(describeCtx context.Context, failure error) error {
		return describeAbandonedRemovalFailure(describeCtx, env, name, cid, progress, failure)
	}
	result.remove = func(removeCtx context.Context) error {
		nativePlainRemovalNotice(name, cause)
		observed, d, err := abandonedPlainIdentity(removeCtx, env, name, cid)
		if err != nil {
			return err
		}
		if observed != launch {
			return errors.New("the box's container changed after it was checked")
		}
		endpoint := operator.Endpoint{Box: name, Incarnation: d.Labels[operator.IncarnationLabel]}
		if err := removeCtx.Err(); err != nil {
			return err
		}
		cleanup := newDetachedCleanup(removeCtx)
		ops.retireListener(cleanup.ctx)
		if err := cleanup.step(func(step context.Context) error { return env.stopContainerID(step, cid) }); err != nil {
			if cleanup.cutOff.Load() {
				return &NativeEffectsUncertain{Cause: fmt.Errorf("native stop of box %s's container was not acknowledged; no retry: %w", name, err)}
			}
			return fmt.Errorf("native removal stop: %w", err)
		}
		var stopped *container.Details
		if err := cleanup.step(func(step context.Context) (err error) { stopped, err = env.inspect(step, cid); return err }); err != nil {
			return err
		}
		if again, err := nativeBoxContainer(env.current, name, cid, stopped); err != nil || again != launch || !nativeInactiveCleanupObservation(stopped) {
			return errors.Join(errors.New("the box's container is not this box's stopped container after its stop"), err)
		}
		progress.removeAttempted = true
		if err := cleanup.step(func(step context.Context) error { return env.removeContainerID(step, cid) }); err != nil {
			if cleanup.cutOff.Load() {
				return &NativeEffectsUncertain{Cause: fmt.Errorf("native removal of box %s's container was not acknowledged; no retry: %w", name, err)}
			}
			return fmt.Errorf("native removal CID removal: %w", err)
		}
		progress.removeAcknowledged = true
		if err := cleanup.step(env.verifyStorage); err != nil {
			return err
		}
		if err := ops.withdraw(cleanup.ctx, true, env.verifyStorage); err != nil {
			return err
		}
		if endpoint.Incarnation != "" {
			if err := env.removeEndpoint(endpoint); err != nil {
				env.notice(fmt.Sprintf("box %s: operator endpoint was not removed: %v", name, err))
			}
		}
		if socket, err := env.openSocket(name); err != nil {
			env.notice(fmt.Sprintf("box %s: socket directory could not be opened: %v", name, err))
		} else {
			if err := socket.Remove(); err != nil {
				env.notice(fmt.Sprintf("box %s: public SSH socket could not be removed: %v", name, err))
			}
			_ = socket.Close()
		}
		return cleanup.step(func(step context.Context) error { return env.removeFolders(step, launch.Incarnation) })
	}
	return result, nil
}

// describeAbandonedRemovalFailure says what a failed removal left, from this
// call's own rm result, or from the exact container's state when the engine
// refused the rm. A lost rm reply stays unknown and is returned as it is.
func describeAbandonedRemovalFailure(ctx context.Context, env abandonedFirstStartEnv, name, cid string, progress abandonedRemovalProgress, failure error) error {
	if failure == nil {
		return nil
	}
	var uncertain *NativeEffectsUncertain
	switch {
	case errors.As(failure, &uncertain):
		return failure
	case progress.removeAcknowledged:
		// With the container gone, recreate creates the box and destroy
		// removes it; destroy names the runtime folder it leaves.
		return fmt.Errorf("%w. Box %s's container was removed; the rest of its interrupted first start's cleanup was not finished, and its runtime folder was left in place. yoloctl box recreate %s --space %s creates the box again; yoloctl box destroy %s --space %s removes it", failure, name, name, env.current.Space, name, env.current.Space)
	case !progress.removeAttempted:
		return fmt.Errorf("%w. Box %s was not removed", failure, name)
	}
	d, err := env.inspect(ctx, cid)
	if err == nil && d != nil && d.ID == cid && nativeInactiveCleanupObservation(d) {
		return fmt.Errorf("%w. Box %s was not removed; its container is still there, stopped", failure, name)
	}
	return fmt.Errorf("%w. Box %s's container may or may not have been removed; its state could not be confirmed. yoloctl box show %s --space %s shows it", failure, name, name, env.current.Space)
}

func abandonedFirstStartNotice(name string) string {
	return fmt.Sprintf("Box %s's first start had been interrupted before it finished; its container and runtime folder were removed.", name)
}

// describeMissingRuntimeSelection is what start, policy restart and a
// session start say for a box without current.json. They name recreate only
// when the removal's own admission holds now; otherwise they keep what the
// admission found.
func (a LiveApplier) describeMissingRuntimeSelection(ctx context.Context, missing *NoRuntimeSelection) error {
	env, err := a.abandonedFirstStartEnv(false)
	if err != nil {
		return abandonedFirstStartRefusal(missing, err)
	}
	return describeMissingRuntimeSelection(ctx, env, missing)
}

func describeMissingRuntimeSelection(ctx context.Context, env abandonedFirstStartEnv, missing *NoRuntimeSelection) error {
	admitted, err := admitAbandonedFirstStart(ctx, env, missing.Box, missing.ContainerID)
	if err != nil {
		return abandonedFirstStartRefusal(missing, err)
	}
	if err := admitted.Close(); err != nil {
		return abandonedFirstStartRefusal(missing, err)
	}
	return fmt.Errorf("%w: its first start was interrupted before it finished. yoloctl box recreate %s --space %s creates it again", missing, missing.Box, env.current.Space)
}
