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
	"github.com/leogr/yoloctl/internal/operator"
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
		return a.prepareAbandonedFirstStartRemoval(ctx, name, cid, missing)
	}
	if err != nil {
		return nil, err
	}
	projection, err := a.Client.NativeOperatorProjection(ctx, cid, name)
	if err != nil {
		return nil, err
	}
	choice, err := projection.Selection()
	if err != nil {
		return nil, err
	}
	// Keep the selected box/CID association before any lifecycle effects.
	if choice.ContainerID != cid || choice.Box != name {
		return nil, errors.New("native operator projection differs from original CID/box")
	}
	var registrations *operator.RegistrationInventory
	var retained *nativeOperatorRegistrationRemoval
	var live *operator.RegistrationIdentity
	listenerRetired := false
	removed := false
	warn := func(resource string, failure error) {
		if failure != nil {
			slog.Warn(fmt.Sprintf("box %s: %s: %v", name, resource, failure), slog.String("actor", "box"), slog.String("executor", "openshell"))
		}
	}
	closeOwned := func() error {
		if registrations != nil {
			warn("operator inventory observer could not be closed", registrations.Close())
		}
		if retained != nil {
			warn("operator registration cleanup could not be closed", retained.Close())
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
	// Discover registrations to withdraw, without turning unavailable or missing
	// bookkeeping into a cleanup fence. Each actual withdrawal still reports
	// its own result; no post-cleanup census is required.
	registrations, err = operator.ObserveRegistrationInventory(ctx, a.VerifyStorage)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			warn("operator registrations could not be listed for cleanup", err)
		}
		err = nil
	}
	if registrations != nil {
		identities, e := registrations.IdentitiesForBox(name, "")
		if e != nil {
			warn("operator registrations could not be selected for cleanup", e)
		} else {
			if choice.Enabled {
				live = liveNativeOperatorIdentity(identities, choice.Endpoint)
			}
			if len(identities) != 0 {
				retained, e = prepareNativeOperatorRegistrationRemoval(ctx, identities, owned)
				warn("operator registrations could not be prepared for cleanup", e)
			}
		}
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
	if err = openshell.AdmitNativeContainerRemoval(ctx, selected.Record, selected.Release, cid, owned); err != nil {
		return nil, &RemovalAdmissionRefusal{Box: name, Err: err}
	}
	result := &NativeContainerRemoval{cid: cid, close: closeOwned}
	result.describe = func(c context.Context, failure error) error {
		return describeRemovalFailure(c, a.Client.Inspect, name, cid, failure)
	}
	removeNativeContainer := func(removeCtx context.Context) error {
		return openshell.RemoveNativeContainer(removeCtx, selected.Record, selected.Release, cid, openshell.NativeContainerRemoval{
			VerifyOwned: owned,
			Stop: func(stop context.Context) error {
				if live != nil && !listenerRetired {
					// One use, never retried. As on the old path, this step's
					// own error is a notice and the removal continues.
					listenerRetired = true
					if err := operator.RetireNativeListener(stop, *live); err != nil {
						slog.Warn(fmt.Sprintf("box %s: operator listener %s was not retired: %v", name, live.Incarnation, err), slog.String("actor", "box"), slog.String("executor", "openshell"))
					}
				}
				if err := a.Client.StopContainerID(stop, cid, force); err != nil {
					return err
				}
				if err := inactive(stop, runCallerStep); err != nil {
					return err
				}
				ownership.stopAcknowledged = true
				return nil
			},
			VerifyInactive: func(check context.Context) error { return inactive(check, runRuntimeStep) },
			RemoveContainerID: func(remove context.Context, actual string) error {
				if actual != cid || removed {
					return errors.New("native removal CID changed or acknowledgement replayed")
				}
				if err := a.Client.RemoveContainerID(remove, cid); err != nil {
					return err
				}
				removed = true // ONLY this original successful rm response permits absence.
				return nil
			},
			VerifyRemaining: remaining,
			WithdrawEndpoints: func(withdraw context.Context) error {
				if !removed {
					return errors.New("native endpoint withdrawal lacks original rm acknowledgement")
				}
				checkRemaining := func(check context.Context) error { return runRuntimeStep(check, remaining) }
				if err := checkRemaining(withdraw); err != nil {
					return err
				}
				if retained != nil {
					// Each registration's own withdrawal result decides; a
					// leftover is named, never a re-scan condition. A later
					// create gets a fresh incarnation.
					if err := retained.withdraw(withdraw, removed, checkRemaining); err != nil {
						slog.Warn(fmt.Sprintf("box %s: operator registration was not fully removed: %v", name, err), slog.String("actor", "box"), slog.String("executor", "openshell"))
					}
				}
				warn("public SSH socket could not be removed", removeNativePublicSSHSocket(sandbox.SocketHostPath(name)))
				return nil
			},
		})
	}
	result.remove = removeNativeContainer
	return result, nil
}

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
