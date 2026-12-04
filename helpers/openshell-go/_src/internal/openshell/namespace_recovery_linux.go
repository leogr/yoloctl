package openshell

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

// A same-boot pin that a dead process left mid-step is settled from what the
// VM kernel shows now, under the incarnation lock and after this call's fresh
// exact Stop, the way a different-boot pin already is. The recorded phase only
// narrows which observed states are accepted; it never stands in for one. By
// the protocol's fixed order it also tells which earlier effects a row may omit.
// What the kernel showed before this call is kept apart from what this call did:
// the verified start below is never a pinRetirementProgress acknowledgement.

type pinRecoveryContinuation int

const (
	recoverNothing          pinRecoveryContinuation = iota // zero value: not a recovery
	recoverCompletion                                      // nothing is left to remove
	recoverPartial                                         // the existing partial suffix
	recoverDirectoryUnmount                                // the full suffix's directory-unmount tail
	recoverFull                                            // the existing full suffix
)

// pinRecoveryRow is one accepted (recorded phase, observed state) pair.
type pinRecoveryRow struct {
	continuation pinRecoveryContinuation
	// next is the phase the dead process would have written next, published
	// first when the observation shows its recorded attempt took effect.
	next                       namespacePinPhase
	recordDirectory, recordPin bool // next records the observed directory or pin mount ID
	// policyByOrder: on this pin-absent row the protocol's fixed order proves
	// that no policy table was applied, or that its absence was verified.
	policyByOrder bool
	schema        int // marker schema, as namespaceRetiredBindingFromMetadata selects it
}

// pinRecoveryView is the exact observed mapping, without descriptors.
type pinRecoveryView struct {
	directoryMount                   uint64
	directoryBound, directoryPrivate bool
	namespaceMount                   uint64
}

func recoveryViewOf(v nativePinMountView) pinRecoveryView {
	return pinRecoveryView{v.directoryMount, v.directoryBound, v.directoryPrivate, v.namespaceMount}
}

// pinRecoveryStart is the verified start: built from this call's observation
// under the incarnation lock before the Stop, and compared again after the
// inactive check. Every other retirement entry carries the zero value.
type pinRecoveryStart struct {
	row                        pinRecoveryRow
	pinAbsent, directoryAbsent bool
	view                       pinRecoveryView
}

func (s pinRecoveryStart) recovering() bool { return s.row.continuation != recoverNothing }

// pinRecoveryHooks are the recovery's additions to the same-boot hooks.
type pinRecoveryHooks struct {
	publishNext   func() error
	makePrivate   func() error
	verifyPrivate func(context.Context) error
	complete      func(context.Context, pinRetirementProgress) error
}

// selectPinRecoveryRow is the stage table. Where the record holds a mount ID,
// the observed ID must equal it. Any other pair is refused.
func selectPinRecoveryRow(state namespacePinRecord, view nativePinMountView, nativeMount uint64) (pinRecoveryStart, bool) {
	v := recoveryViewOf(view)
	d, pin := state.DirectoryMountID, state.PinMountID
	if nativeMount == 0 || v.directoryMount == 0 || d != 0 && d == nativeMount || pin != 0 && (pin == d || pin == nativeMount) {
		return pinRecoveryStart{}, false
	}
	bare := !v.directoryBound && !v.directoryPrivate && v.namespaceMount == 0 && v.directoryMount == nativeMount && view.namespace == nil
	bound := v.directoryBound && v.namespaceMount == 0 && v.directoryMount != nativeMount && view.namespace == nil
	private := bound && v.directoryPrivate
	pinned := v.directoryBound && v.directoryPrivate && v.namespaceMount != 0 && v.namespaceMount != v.directoryMount && v.namespaceMount != nativeMount
	recordedDirectory := d != 0 && v.directoryMount == d
	recordedPin := pin != 0 && v.namespaceMount == pin
	phase := state.Phase
	in := func(phases ...namespacePinPhase) bool {
		for _, p := range phases {
			if phase == p {
				return true
			}
		}
		return false
	}
	var row pinRecoveryRow
	switch {
	case bare && in(pinPlanned, pinDirectoryBindAttempt):
		row = pinRecoveryRow{continuation: recoverCompletion, policyByOrder: true, schema: 2}
	case bound && phase == pinDirectoryBindAttempt:
		row = pinRecoveryRow{continuation: recoverPartial, next: pinDirectoryBound, recordDirectory: true, policyByOrder: true, schema: 2}
	case bound && recordedDirectory && in(pinDirectoryBound, pinDirectoryPrivateAttempt, pinPartialPrivateAttempt):
		row = pinRecoveryRow{continuation: recoverPartial, policyByOrder: true, schema: 2}
		if private && phase == pinDirectoryPrivateAttempt {
			row.next = pinDirectoryPrivate
		}
		if private && phase == pinPartialPrivateAttempt {
			row.next = pinPartialPrivate
		}
	case private && recordedDirectory && in(pinDirectoryPrivate, pinPartialPrivate, pinNamespaceBindAttempt, pinPartialUnmountAttempt):
		row = pinRecoveryRow{continuation: recoverPartial, policyByOrder: true, schema: 2}
	case pinned && recordedDirectory && phase == pinNamespaceBindAttempt:
		row = pinRecoveryRow{continuation: recoverFull, next: pinPresent, recordPin: true, schema: 1}
	case pinned && recordedDirectory && recordedPin && in(pinRetiring, pinTableAbsent, pinUnmountAttempt):
		row = pinRecoveryRow{continuation: recoverFull, schema: 1}
	case private && recordedDirectory && in(pinUnmountAttempt, pinUnmounted, pinDirectoryUnmountAttempt):
		row = pinRecoveryRow{continuation: recoverDirectoryUnmount, policyByOrder: true, schema: 1}
		if phase == pinUnmountAttempt {
			row.next = pinUnmounted
		}
	case bare && in(pinDirectoryUnmountAttempt, pinDirectoryUnmounted):
		row = pinRecoveryRow{continuation: recoverCompletion, policyByOrder: true, schema: 1}
		if phase == pinDirectoryUnmountAttempt {
			row.next = pinDirectoryUnmounted
		}
	case bare && in(pinPartialUnmountAttempt, pinPartialUnmounted):
		row = pinRecoveryRow{continuation: recoverCompletion, policyByOrder: true, schema: 2}
		if phase == pinPartialUnmountAttempt {
			row.next = pinPartialUnmounted
		}
	default:
		return pinRecoveryStart{}, false
	}
	return pinRecoveryStart{row: row, pinAbsent: v.namespaceMount == 0, directoryAbsent: !v.directoryBound, view: v}, true
}

// pinRecoveryRefusal keeps the same-boot guard's text and adds its remedy.
func pinRecoveryRefusal(space string) error {
	return fmt.Errorf("namespace retirement refuses incomplete or previously interrupted cleanup without independent completion evidence; a cold boot settles it: yoloctl space stop %s, then yoloctl space start %s (this ends every session in the space)", space, space)
}

// observePinRecoveryStart makes the verified start's observation. The caller
// holds the incarnation lock; no effect happens here.
func observePinRecoveryStart(ctx context.Context, files *namespacePinFiles, k pinKernel, state namespacePinRecord, nativeMount uint64) (pinRecoveryStart, error) {
	var start pinRecoveryStart
	found := false
	if err := runRuntimeWait(ctx, func(check context.Context) error {
		view, err := k.observe(check, files)
		if err != nil {
			return err
		}
		defer func() { _ = view.Close() }()
		start, found = selectPinRecoveryRow(state, *view, nativeMount)
		return nil
	}); err != nil {
		return pinRecoveryStart{}, err
	}
	if !found {
		return pinRecoveryStart{}, pinRecoveryRefusal(files.record.Launch.Binding.Space)
	}
	return start, nil
}

// nextState is the publication of the phase the dead process would have
// written next, with the mount ID this call observed. It is this call's write.
func (s pinRecoveryStart) nextState(state namespacePinRecord) (namespacePinRecord, error) {
	if !s.recovering() || s.row.next == "" || s.row.recordDirectory && state.DirectoryMountID != 0 || s.row.recordPin && state.PinMountID != 0 {
		return namespacePinRecord{}, errors.New("namespace recovery has no publication for its verified start")
	}
	next := state
	next.Phase = s.row.next
	if s.row.recordDirectory {
		next.DirectoryMountID = s.view.directoryMount
	}
	if s.row.recordPin {
		next.PinMountID = s.view.namespaceMount
	}
	return next, nil
}

// validatePinRecoveryStage accepts exactly the verified start changed by this
// call's own acknowledged effects: a private propagation change, the pin
// unmount, and the directory unmount, after which only the bare native base is.
func validatePinRecoveryStage(view nativePinMountView, start pinRecoveryStart, nativeMount uint64, p pinRetirementProgress, private bool) error {
	if !start.recovering() || nativeMount == 0 {
		return errors.New("namespace recovery stage lacks its verified start")
	}
	want := start.view
	if private {
		want.directoryPrivate = true
	}
	if p.pinUnmountAcknowledged {
		want.namespaceMount = 0
	}
	if p.directoryUnmountAcknowledged {
		want = pinRecoveryView{directoryMount: nativeMount}
	}
	if recoveryViewOf(view) != want || want.namespaceMount == 0 && view.namespace != nil {
		return errors.New("namespace recovery mount mapping differs from its verified start and this call's acknowledged effects")
	}
	return nil
}

// recoveredPartialProgress maps the partial suffix's acknowledgements onto the
// retirement progress the container-wide stage check reads: its one unmount is
// the directory unmount. The private change is not an inventory effect.
func recoveredPartialProgress(q partialPinProgress) pinRetirementProgress {
	return pinRetirementProgress{stopAttempted: q.stopAttempted, stopAcknowledged: q.stopAcknowledged, directoryUnmountAttempted: q.unmountAttempted, directoryUnmountAcknowledged: q.unmountAcknowledged}
}

// runPinRecovery is the standalone Stop path for a recovered record.
func runPinRecovery(ctx context.Context, start pinRecoveryStart, h pinRetirementHooks, r pinRecoveryHooks) (p pinRetirementProgress, err error) {
	if !start.recovering() || h.beforeStop == nil || h.stop == nil {
		return p, errors.New("incomplete native namespace recovery protocol")
	}
	if err := ctx.Err(); err != nil {
		return p, err
	}
	if err := h.beforeStop(ctx); err != nil {
		return p, err
	}
	p.stopAttempted = true
	if err := h.stop(ctx); err != nil {
		return p, &NativeEffectsUncertain{Cause: err}
	}
	p.stopAcknowledged = true
	return continueRecoveredPinRetirement(context.WithoutCancel(ctx), start, h, r, p)
}

// continueRecoveredPinRetirement runs a row's continuation after this call's
// Stop ACK. The partial and full suffixes are the existing sequences; only the
// marker writer differs. Each resumed effect only removes, and the check hook
// runs before every effect. It never calls stop or retries a failed effect.
func continueRecoveredPinRetirement(cleanup context.Context, start pinRecoveryStart, h pinRetirementHooks, r pinRecoveryHooks, p pinRetirementProgress) (pinRetirementProgress, error) {
	if !start.recovering() || p != (pinRetirementProgress{stopAttempted: true, stopAcknowledged: true}) || h.check == nil || h.persist == nil || h.retire == nil || h.verifyTable == nil || h.unmountPin == nil || h.verifyPinGone == nil || h.unmountDirectory == nil || h.verifyDirectoryGone == nil || r.publishNext == nil || r.makePrivate == nil || r.verifyPrivate == nil || r.complete == nil {
		return p, errors.New("namespace recovery suffix lacks this call's original Stop, verified start or complete callbacks")
	}
	check := func() error {
		if err := cleanup.Err(); err != nil {
			return err
		}
		return h.check(cleanup, p)
	}
	fail := func(cause error) (pinRetirementProgress, error) { return p, &NativeEffectsUncertain{Cause: cause} }
	// The post-Stop, post-inactive observation must equal the verified start.
	if err := check(); err != nil {
		return fail(err)
	}
	if start.row.next != "" {
		if err := r.publishNext(); err != nil {
			return fail(err)
		}
		if err := check(); err != nil {
			return fail(err)
		}
	}
	h.complete = func(q pinRetirementProgress) error { return r.complete(cleanup, q) }
	switch start.row.continuation {
	case recoverFull:
		return continueAcknowledgedPinRetirement(cleanup, false, h, p)
	case recoverDirectoryUnmount:
		return continuePinDirectoryUnmount(cleanup, h, p)
	case recoverPartial:
		partial := partialPinHooks{
			check:         func(c context.Context, q partialPinProgress) error { return h.check(c, recoveredPartialProgress(q)) },
			persist:       h.persist,
			makePrivate:   r.makePrivate,
			verifyPrivate: r.verifyPrivate,
			unmount:       h.unmountDirectory,
			verifyBare:    h.verifyDirectoryGone,
		}
		q, err := continueAcknowledgedPartialPinRetirement(cleanup, true, !start.view.directoryPrivate, partial, partialPinProgress{stopAttempted: true, stopAcknowledged: true})
		p = recoveredPartialProgress(q)
		if err != nil {
			return p, err
		}
		if !q.ready {
			return fail(errors.New("recovered partial suffix omitted its bare re-observation"))
		}
	case recoverCompletion:
	default:
		return fail(errors.New("unknown namespace recovery continuation"))
	}
	// The last check above was the bare re-observation.
	if err := h.complete(p); err != nil {
		return fail(err)
	}
	p.completed = true
	return p, nil
}

// publishRecoveredRetired is the third marker writer, beside publishRetired and
// publishKnownUnboundRetired, which keep their original-call checks. It writes
// the existing marker format. A subresource is covered by this call's
// acknowledgement, or by the verified start having it absent while the bare
// post-Stop observation still has it absent. On a pin-absent row the policy
// table is covered by the protocol's fixed order. Losing access through the
// mount alone is not evidence that the namespace has ceased to exist. A zero
// verified start has no row schema, so the binding check below refuses it.
func (f *namespacePinFiles) publishRecoveredRetired(start pinRecoveryStart, p pinRetirementProgress, bare nativePinMountView, nativeMount uint64) error {
	if !p.stopAttempted || !p.stopAcknowledged || p.completed || p.policyAttempted != p.policyAcknowledged || p.pinUnmountAttempted != p.pinUnmountAcknowledged || p.directoryUnmountAttempted != p.directoryUnmountAcknowledged {
		return errors.New("recovered namespace marker lacks this call's Stop or complete effect acknowledgements")
	}
	if !p.pinUnmountAcknowledged && !start.pinAbsent || !p.directoryUnmountAcknowledged && !start.directoryAbsent || !p.policyAcknowledged && (!start.row.policyByOrder || !start.pinAbsent) {
		return errors.New("recovered namespace marker lacks coverage of its pin, directory or policy table")
	}
	if nativeMount == 0 || bare.directoryBound || bare.directoryPrivate || bare.namespaceMount != 0 || bare.namespace != nil || bare.directoryMount != nativeMount {
		return errors.New("recovered namespace marker lacks a bare post-Stop observation")
	}
	if err := f.checkUnchanged(); err != nil {
		return err
	}
	binding, err := pinRetirementBinding(f)
	if err != nil || binding.Schema != start.row.schema {
		return errors.Join(err, errors.New("recovered namespace marker differs from its row's terminal binding"))
	}
	raw, err := json.Marshal(binding)
	if err != nil {
		return err
	}
	identity, err := writePinFileAtIdentity(int(f.directory.Fd()), "retired.json", raw, false, f.lock.uid, f.lock.gid)
	if err != nil {
		return err
	}
	f.retiredPublication = &namespacePinPublication{identity: identity, raw: bytes.Clone(raw)}
	return nil
}
