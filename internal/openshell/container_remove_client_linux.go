package openshell

import (
	"context"
	"errors"
	"fmt"
)

// NativeContainerRemoval belongs to the admitted infrastructure lifecycle
// caller. Each read proves current storage plus actual fixed-CID/record/bind
// ownership or complete remaining consumers. VerifyRemaining cannot inspect an
// already removed CID or depend on private records intentionally being deleted.
// Endpoints have separate original descriptor/registration ownership; their
// withdrawal callback must preserve every failed/lost response, never sweep by
// box name. Holders and forwards are the separately acknowledged caller prefix.
type NativeContainerRemoval struct {
	VerifyOwned       func(context.Context) error
	Stop              func(context.Context) error
	VerifyInactive    func(context.Context) error
	RemoveContainerID func(context.Context, string) error
	VerifyRemaining   func(context.Context) error
	WithdrawEndpoints func(context.Context) error
}

// RemoveNativeContainer composes existing native proofs and original-call
// effects for the ENTIRE selected incarnation, including historical generations.
// It is not failed-create rollback, a per-generation Stop or recovery/adoption.
// One Stop and one nonforced full-CID rm belong to this invocation. Replacement
// artifacts/image/ENTRYPOINT must be qualified by the caller before admission
// to destructive recreate, and the caller must withhold completion on error.
func RemoveNativeContainer(ctx context.Context, selected RuntimeRecord, release QualifiedRelease, cid string, owner NativeContainerRemoval) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if owner.VerifyOwned == nil || owner.Stop == nil || owner.VerifyInactive == nil || owner.RemoveContainerID == nil || owner.VerifyRemaining == nil || owner.WithdrawEndpoints == nil {
		return errors.New("native container removal requires complete actual owner/engine/remaining/endpoint callbacks")
	}
	err := withNativeRemovalReadScope(ctx, selected, release, cid, owner.VerifyOwned, func(scope *nativeRemovalReadScope) (err error) {
		// The removal's own scope is checked before the retirement is
		// prepared, so that nothing between the preparation and the stop
		// can fail but a cancellation or the ownership of the container.
		if _, err := newNativeContainerRemovalAttempt(nativeContainerRemovalScope{cid: cid, currentGeneration: selected.Generation, records: scope.ownership.records()}); err != nil {
			return err
		}
		retirement, err := prepareNativeContainerRetirement(ctx, scope, owner.VerifyInactive)
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, retirement.Close()) }()
		var namespace *nativeNamespaceCleanup
		var runtime *nativeRuntimeCleanup
		original := nativeContainerRemovalScope{cid: cid, currentGeneration: selected.Generation, records: scope.ownership.records()}
		actions := nativeContainerRemovalActions{
			// The retirement is prepared: a later check that fails is one
			// warning and the removal goes on, so that its one Stop ACK
			// still reaches the continuation (PLAN-r11 "Destroy"). The
			// ownership of the exact container and the storage still refuse.
			qualify:  warnBeforeStop(owner.VerifyOwned, scope.check),
			stop:     owner.Stop,
			inactive: owner.VerifyInactive,
			refresh:  retirement.refreshAfterStop,
			retire: func(c context.Context, ack *nativeContainerStopACK) error {
				if err := retirement.retireAfterStop(c, ack); err != nil {
					return err
				}
				var err error
				namespace, err = prepareNativeNamespaceCleanup(c, retirement, ack)
				if err != nil {
					return err
				}
				// Both exact snapshots precede rm while the original Stop token
				// is live; neither can reconstruct lost effects afterward.
				runtime, err = prepareNativeRuntimeCleanup(c, namespace, ack)
				return err
			},
			remove: func(c context.Context) error {
				if !retirement.retired || namespace == nil || runtime == nil || runtime.namespace != namespace {
					return errors.New("native rm lacks original complete retirement/metadata snapshots")
				}
				return owner.RemoveContainerID(c, cid)
			},
			remaining: owner.VerifyRemaining,
			namespaceMetadata: func(c context.Context, ack *nativeContainerRemoveACK) error {
				return namespace.removeAfterACK(c, ack, owner.VerifyRemaining)
			},
			runtimeMetadata: func(c context.Context, ack *nativeContainerRemoveACK) error {
				if err := ack.coversInventory(retirement.full, cid, true); err != nil {
					return err
				}
				if namespace == nil || !namespace.completed || namespace.failure != nil {
					return errors.New("native endpoint withdrawal lacks original namespace removal completion")
				}
				// Leftover re-checks are notices, never conditions (decision #3):
				// endpoint withdrawal and private metadata removal each run and
				// report their own result.
				for _, check := range []func() error{
					func() error {
						return scope.checkInfrastructure(c, func(check context.Context) error {
							return runRuntimeWait(check, owner.VerifyRemaining)
						})
					},
					func() error { return retirement.full.Check(c) },
					func() error { return verifyNativeNamespaceCleanupBare(c, scope) },
					func() error { return runtime.checkClearedNamespaces(c) },
				} {
					if err := check(); err != nil {
						nativeRemovalNotice(fmt.Errorf("native removal leftover check: %w", err))
					}
				}
				// A failed endpoint withdrawal is its storage guard: the
				// private metadata is not removed after it.
				if err := owner.WithdrawEndpoints(c); err != nil {
					return err
				}
				return runtime.removeAfterACK(c, ack, owner.VerifyRemaining)
			},
		}
		return completeNativeContainerRemoval(ctx, original, actions)
	})
	// Each step's own error decides (decision #3); only a typed lost-result
	// error is uncertain.
	return err
}

// AdmitNativeContainerRemoval opens and closes the same read scope that
// RemoveNativeContainer opens first: the ownership read of every generation,
// the namespace snapshot of an unconfined box (under the namespace lock,
// released on return) and the scope's own check. It writes, renames, deletes
// and signals nothing. Callers run it before their first effect so a stable
// refusal (a size bound, a record cap, an unexpected stable member, a
// namespace orphan) leaves the box as it was. Refusals that only the
// complete read after Stop can see are still reported by the removal.
func AdmitNativeContainerRemoval(ctx context.Context, selected RuntimeRecord, release QualifiedRelease, cid string, verifyOwned func(context.Context) error) error {
	if verifyOwned == nil {
		return errors.New("native removal admission requires the actual ownership callback")
	}
	return withNativeRemovalReadScope(ctx, selected, release, cid, verifyOwned, func(*nativeRemovalReadScope) error { return nil })
}

// warnBeforeStop is the check before a prepared removal's stop: ownership
// (the exact container and the storage) is returned, and any other failure
// of the full check is one warning, so that the stop and the continuation
// of the prepared retirement still run.
func warnBeforeStop(owned, check func(context.Context) error) func(context.Context) error {
	return func(ctx context.Context) error {
		if err := owned(ctx); err != nil {
			return err
		}
		if err := check(ctx); err != nil {
			if ctx.Err() != nil {
				return err
			}
			nativeRemovalNotice(fmt.Errorf("native removal check before its stop: %w; the removal goes on", err))
		}
		return nil
	}
}
