//go:build linux

package agentbox

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"

	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/openshell"
	"github.com/leogr/yoloctl/internal/sandbox"
	"github.com/leogr/yoloctl/internal/spaceenv"
)

// Removal uses the original container's Stop/rm results. Cleanup failures name
// the resource and continue; global absence and retained inode proofs are not
// prerequisites for removing a box or later creating the same name.
func (a LiveApplier) prepareNativeContainerRemoval(ctx context.Context, name, cid string, force bool) (_ *NativeContainerRemoval, err error) {
	if !spaceenv.Native() || os.Geteuid() != 0 || os.Getegid() != 0 || a.Client == nil || a.VerifyStorage == nil {
		return nil, errors.New("native removal requires admitted VM-root storage")
	}
	if err = layout.ValidateName("agentbox", name); err != nil {
		return nil, err
	}
	if err = spaceenv.RequireSpace(a.Client.Env()); err != nil {
		return nil, err
	}
	if err = a.VerifyStorage(ctx); err != nil {
		return nil, err
	}
	selected, err := inspectOpenShellRuntime(ctx, a.Client, name, cid)
	var missing *NoRuntimeSelection
	if errors.As(err, &missing) && missing.ContainerID == cid {
		return a.prepareAbandonedFirstStartRemoval(ctx, name, cid, missing, force)
	}
	if err != nil {
		// A selection (current.json, the selected record) that could not be
		// read as expected does not refuse a destroy: with the exact
		// container and the storage confirmed as this box's by the
		// container's own labels, it is one warning and the plain path. A
		// container that cannot be read or is not this box's refuses.
		return a.prepareSelectionPlainRemoval(ctx, name, cid, force, err)
	}
	var ops nativeOperatorSteps
	removed := false
	warn := func(resource string, failure error) {
		if failure != nil {
			slog.Warn(fmt.Sprintf("box %s: %s: %v", name, resource, failure), slog.String("actor", "box"), slog.String("executor", "openshell"))
		}
	}
	closeOwned := func() error {
		if ops != nil {
			return ops.Close()
		}
		return nil
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, closeOwned())
		}
	}()
	verifyStorage := func(check context.Context) error {
		if removed {
			return errors.New("cannot re-inspect a removed native container")
		}
		return a.VerifyStorage(check)
	}
	observe := func(check context.Context) (OpenShellRuntime, error) {
		current, err := inspectOpenShellRuntime(check, a.Client, name, cid)
		if err != nil {
			return OpenShellRuntime{}, err
		}
		if !sameNativeStopBinding(current, selected) {
			return OpenShellRuntime{}, errors.New("native removal original runtime binding changed")
		}
		return current, nil
	}
	ownership := nativeRemovalOwnership{
		verifyStorage: verifyStorage,
		inspect: func(check context.Context) error {
			_, err := observe(check)
			return err
		},
	}
	owned := ownership.verify
	inactive := func(check context.Context, wait func(context.Context, func(context.Context) error) error) error {
		_, d, err := readNativeStopOwnership(check, wait, verifyStorage, observe,
			func(engine context.Context) (*container.Details, error) { return a.Client.Inspect(engine, cid) })
		if err != nil {
			return err
		}
		if d.ID != cid || !nativeInactiveCleanupObservation(d) {
			return errors.New("native removal lacks its acknowledged fixed-CID inactive observation")
		}
		return nil
	}
	if ops, err = a.prepareNativeOperatorCleanup(ctx, name, cid, owned); err != nil {
		return nil, err
	}
	// The SDK callback checks current storage, not a universe-wide absence
	// claim. Stop/inactive/fixed-CID rm retain their actual acknowledgements.
	remaining := a.VerifyStorage
	if err = owned(ctx); err != nil {
		return nil, err
	}
	// The same read scope the removal opens first, now and with nothing
	// withdrawn yet: a stable refusal leaves the holder, forwards, session
	// and container as they are (bug-superseded-generations-block-removal).
	// Nothing in the box's own folders refuses a destroy any more: a refusal
	// of these reads is one warning, and the removal takes the plain path.
	var plainCause error
	if admission := openshell.AdmitNativeContainerRemoval(ctx, selected.Record, selected.Release, cid, owned); admission != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		plainCause = admission // warned once, by the removal itself
	}
	result := &NativeContainerRemoval{cid: cid, close: closeOwned}
	result.describe = func(c context.Context, failure error) error {
		return describeRemovalFailure(c, a.Client.Inspect, a.Client.Env(), name, cid, failure)
	}
	var d *nativeDestroy
	d = &nativeDestroy{
		owned: owned,
		engineStop: func(stop context.Context) error {
			ops.retireListener(stop)
			return a.Client.StopContainerID(stop, cid, force)
		},
		inactive: func(stop context.Context) error {
			if err := inactive(stop, runCallerStep); err != nil {
				return err
			}
			ownership.stopAcknowledged = true
			return nil
		},
		engineRemove: func(remove context.Context) error {
			if err := a.Client.RemoveContainerID(remove, cid); err != nil {
				return err
			}
			removed = true // ONLY this original successful rm response permits absence.
			return nil
		},
		remaining: func(check context.Context) error { return runRuntimeStep(check, remaining) },
		endpoints: func(withdraw context.Context) error {
			// The storage check inside the withdrawal is a guard: its
			// failure is returned, and nothing after it runs.
			checkRemaining := d.guarded(func(check context.Context) error { return runRuntimeStep(check, remaining) })
			// A later create gets a fresh incarnation.
			if err := ops.withdraw(withdraw, removed, checkRemaining); err != nil {
				return err
			}
			warn("public SSH socket could not be removed", removeNativePublicSSHSocket(sandbox.SocketHostPath(name)))
			return nil
		},
		folders: func(c context.Context) error { return nativeRemoveIncarnationFolders(c, selected.Launch.Incarnation) },
		notice:  func(cause error) { nativePlainRemovalNotice(name, cause) },
	}
	today := func(removeCtx context.Context) error {
		// Every guard the protocol runs is recorded: a failed one ends the
		// destroy with no plain path.
		return openshell.RemoveNativeContainer(removeCtx, selected.Record, selected.Release, cid, openshell.NativeContainerRemoval{
			VerifyOwned:    d.guarded(owned),
			Stop:           d.stop,
			VerifyInactive: d.guarded(func(check context.Context) error { return inactive(check, runRuntimeStep) }),
			RemoveContainerID: func(remove context.Context, actual string) error {
				if actual != cid {
					return errors.New("native removal CID changed")
				}
				return d.remove(remove)
			},
			VerifyRemaining:   d.guarded(remaining),
			WithdrawEndpoints: d.withdraw,
		})
	}
	result.remove = func(c context.Context) error { return d.run(c, plainCause, today) }
	return result, nil
}

// nativeDestroy is one destroy's engine stop, engine removal, endpoint
// withdrawal and folder deletion, whichever path makes them: today's removal
// or the plain path. Exactly one engine stop and one engine removal are made;
// one the engine did not confirm is never repeated, and then no file of the
// box is deleted.
type nativeDestroy struct {
	owned        func(context.Context) error
	engineStop   func(context.Context) error
	inactive     func(context.Context) error
	engineRemove func(context.Context) error
	remaining    func(context.Context) error // storage, after the removal
	endpoints    func(context.Context) error
	folders      func(context.Context) error
	notice       func(error)

	stopCalled, stopConfirmed, stopVerified, removeCalled, removed, withdrawn bool
	// guard is the first failed ownership, inactivity or storage check,
	// wherever it ran: in this destroy's own steps or inside today's
	// removal. It is terminal: nothing runs after it, and no plain path.
	guard error
}

// guarded records a failed guard check as terminal for this destroy.
func (d *nativeDestroy) guarded(check func(context.Context) error) func(context.Context) error {
	return func(ctx context.Context) error {
		if err := check(ctx); err != nil {
			if d.guard == nil {
				d.guard = err
			}
			return err
		}
		return nil
	}
}

// stop is the one engine stop, then the inactivity check (storage, identity
// and engine state). Only a stop that both confirmed and verified lets the
// removal go on.
func (d *nativeDestroy) stop(ctx context.Context) error {
	if d.stopCalled {
		return errors.New("native removal already made its one engine stop")
	}
	d.stopCalled = true
	if err := d.engineStop(ctx); err != nil {
		return err
	}
	d.stopConfirmed = true
	if err := d.guarded(d.inactive)(ctx); err != nil {
		return err
	}
	d.stopVerified = true
	return nil
}

func (d *nativeDestroy) remove(ctx context.Context) error {
	if d.removeCalled || d.removed {
		return errors.New("native removal acknowledgement replayed")
	}
	d.removeCalled = true
	if err := d.engineRemove(ctx); err != nil {
		return err
	}
	d.removed = true
	return nil
}

// withdraw verifies the storage again after the removal, then withdraws the
// endpoints. A failed storage check is returned: nothing after it runs.
func (d *nativeDestroy) withdraw(ctx context.Context) error {
	if !d.removed {
		return errors.New("native endpoint withdrawal lacks original rm acknowledgement")
	}
	if err := d.guarded(d.remaining)(ctx); err != nil {
		return err
	}
	if err := d.endpoints(ctx); err != nil {
		return err
	}
	d.withdrawn = true
	return nil
}

// run is the removal: today's, unless a read refused the box's folders
// (plainCause); when today's removal fails after it began, for anything but
// the engine's stop or removal, a failed guard (ownership, inactivity or
// storage) anywhere in it, or a cancelled command, the plain path goes on
// from where it is: only malformed folder contents take it. The cause is
// warned once, here.
func (d *nativeDestroy) run(ctx context.Context, plainCause error, today func(context.Context) error) error {
	if plainCause != nil {
		d.notice(plainCause)
		return d.plain(ctx, plainCause)
	}
	err := today(ctx)
	if d.guard != nil {
		if err == nil {
			return d.guard
		}
		return err
	}
	if err == nil || ctx.Err() != nil || d.stopCalled && !d.stopVerified || d.removeCalled && !d.removed {
		return err
	}
	d.notice(err)
	return d.plain(ctx, err)
}

// plain makes, from where the removal is, the one engine stop, the engine
// removal and the endpoint withdrawal, then deletes both box folders whole.
// Every check that guards the next effect is returned, with nothing after
// it run.
func (d *nativeDestroy) plain(ctx context.Context, cause error) error {
	if d.guard != nil {
		return errors.Join(cause, d.guard)
	}
	if !d.stopCalled {
		if err := d.guarded(d.owned)(ctx); err != nil {
			return err
		}
		if err := d.stop(ctx); err != nil {
			return err
		}
	} else if !d.stopConfirmed {
		return cause
	}
	if !d.removed {
		if d.removeCalled {
			return cause
		}
		if err := d.remove(ctx); err != nil {
			return err
		}
	}
	if !d.withdrawn {
		if err := d.guarded(d.remaining)(ctx); err != nil {
			return err
		}
		if err := d.endpoints(ctx); err != nil {
			if d.guard != nil {
				return err
			}
			slog.Warn(fmt.Sprintf("native endpoints were not withdrawn: %v", err), slog.String("actor", "box"), slog.String("executor", "openshell"))
		}
		d.withdrawn = true
	}
	return d.folders(ctx)
}

// nativePlainRemovalNotice is the one warning when destroy takes the plain
// path: the refusal or failure text of today's removal. Tests replace it.
var nativePlainRemovalNotice = func(name string, cause error) {
	slog.Warn(fmt.Sprintf("box %s: %v; the box is removed without its per-generation checks", name, cause), slog.String("actor", "box"), slog.String("executor", "openshell"))
}

// nativeRemoveIncarnationFolders deletes the removed container's folders;
// tests replace it.
var nativeRemoveIncarnationFolders = openshell.RemoveNativeIncarnationFolders

// Removal retains the caller before Stop acknowledgement. The same original
// ownership callback serves detached retirement and both pre-rm snapshots
// after the acknowledgement, where storage and engine each own their wait.
type nativeRemovalOwnership struct {
	verifyStorage    func(context.Context) error
	inspect          func(context.Context) error
	stopAcknowledged bool
}

func (o *nativeRemovalOwnership) verify(ctx context.Context) error {
	wait := runCallerStep
	if o.stopAcknowledged {
		wait = runRuntimeStep
	}
	if err := wait(ctx, o.verifyStorage); err != nil {
		return err
	}
	return wait(ctx, o.inspect)
}

// Remove the named public endpoint itself. Missing endpoints already satisfy
// this cleanup step; no original inode, mount or global-absence proof is needed.
func removeNativePublicSSHSocket(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("%s is not a socket; left untouched", path)
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
