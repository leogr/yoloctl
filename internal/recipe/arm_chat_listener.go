package recipe

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/leogr/yoloctl/internal/agentprofile"
)

const unsupportedArmListener = "This recipe needs a supported managed session. Use the installed AIRC procedure in the intended conversation."
const armUnconfirmed = "No matching listener was confirmed. Use the installed AIRC procedure in this conversation."
const armTargetChanged = "The target conversation changed. Use the installed AIRC procedure in the intended conversation."

// ErrListenerTargetChanged means the observation no longer names the original
// declaration or holder.
var ErrListenerTargetChanged = errors.New("the declaration or holder changed")

// UnsupportedArmListener reports the missing managed identity or adapter.
func UnsupportedArmListener() Result {
	return Result{Outcome: OutcomeUnsupported, Reason: unsupportedArmListener, LiteralStop: unsupportedArmListener,
		Outputs: map[string]string{"observed": "not_submitted", "listener": "unconfirmed"}}
}

// ChangedArmListener reports a changed target before attaching or sending input.
func ChangedArmListener() Result {
	return unconfirmedArmListener(armTargetChanged)
}

// UnconfirmedArmListener reports missing listener evidence before input.
func UnconfirmedArmListener() Result {
	return unconfirmedArmListener(armUnconfirmed)
}

func unconfirmedArmListener(reason string) Result {
	return Result{Outcome: OutcomeUnconfirmed, Reason: reason, LiteralStop: reason,
		Outputs: map[string]string{"observed": "not_submitted", "listener": "unconfirmed"}}
}

type armListenerProof struct {
	enrollment       string
	foreground       NewSessionForeground
	requestAt        time.Time
	submitted        bool
	statusOpen       bool
	home             bool
	routeAt          time.Time
	seenRegistration bool
}

func (p *armListenerProof) lostRegistration(e NewSessionEvidence) bool {
	return p.seenRegistration && !e.Waiter && !e.Consumer.valid()
}

func (p *armListenerProof) rememberRegistration(e NewSessionEvidence) {
	p.seenRegistration = p.seenRegistration || e.ListenerSeen || e.Waiter && !e.WaiterUnknown || e.Consumer.valid()
}

func (run *Run) readArmListener(ctx context.Context, s *Step, verify bool) {
	ctx, cancel := ScreenWaitContext(ctx, run.ScreenWaitFailSafe)
	defer cancel()

	adapter := agentprofile.BuiltinRecipeAdapter(run.Box.Fields["adapter"])
	if run.armListener == nil {
		run.armListener = &armListenerProof{}
	}
	if adapter != agentprofile.RecipeObservedHook && !run.look(ctx, s, "wait") {
		return
	}
	foreground := ""
	if id := s.Read; id != nil && id.NewSessionID != "" {
		foreground = run.vars[id.NewSessionID]
		if foreground == "" || foreground == Unavailable {
			run.end(s, OutcomeUnconfirmed, "Session status did not show a usable thread ID. Widen this terminal to see the Session tab.")
			return
		}
	}
	for {
		e, ok := run.armListenerEvidence(ctx, s, foreground)
		if !ok {
			return
		}
		p := run.armListener
		switch {
		case e.Waiter || e.Consumer.valid() && (e.Consumer.Kind != e.Kind || armBindingConflict(e)):
			run.stopOccupiedListener(s, adapter)
			return
		case e.Consumer.valid() && run.armListenerOwner(e, adapter):
			if e.Consumer.Wake != run.Inputs["wake"] {
				run.end(s, OutcomeNeedsHuman, fmt.Sprintf("The listener already uses %s. Keep that listener and use its registered wake mode.", e.Consumer.Wake))
				return
			}
			if !p.submitted || !e.Consumer.Since.Before(p.requestAt) {
				run.vars["listener"] = "armed"
				run.end(s, OutcomeOK, "")
				return
			}
			run.stopOccupiedListener(s, adapter)
			return
		case p.lostRegistration(e):
			run.armListenerUnconfirmed(s)
			return
		case !verify && !e.AwaitingForeground && !awaitingArmBinding(e, adapter) &&
			(adapter != agentprofile.RecipeRoutedRoot || e.routedForegroundReady()):
			// Codex's first observation precedes the read of its thread ID.
			// Only the status-panel sequence can establish ownership then.
			if adapter == agentprofile.RecipeStatusPanel && foreground == "" {
				return
			}
			if e.Consumer.valid() {
				run.stopOccupiedListener(s, adapter)
				return
			}
			if run.armForegroundReady(e, adapter) {
				return
			}
		}
		if !run.waitArmEvidence(ctx, s) {
			return
		}
	}
}

func (run *Run) waitArmEvidence(ctx context.Context, s *Step) bool {
	if err := run.waitListenerEvidence(ctx, s); err != nil {
		if ctx.Err() != nil {
			run.armListenerUnconfirmed(s)
		} else {
			run.sessionError(ctx, s, err)
		}
		return false
	}
	return !run.stopped
}

func (run *Run) armForegroundReady(e NewSessionEvidence, adapter agentprofile.RecipeAdapter) bool {
	if adapter == agentprofile.RecipeRoutedRoot {
		return !e.AwaitingForeground && e.routedForegroundReady()
	}
	return !e.AwaitingForeground && (e.Foreground.ID != "" || adapter.CanArmFromHome() && e.Home)
}

func (run *Run) armListenerOwner(e NewSessionEvidence, adapter agentprofile.RecipeAdapter) bool {
	if e.Waiter || e.Consumer.Kind != e.Kind {
		return false
	}
	if adapter == agentprofile.RecipeNativeWait {
		// Native wait arguments cannot identify the original conversation.
		// Only a new registration after this run's request can qualify.
		if !run.armListener.submitted || e.Consumer.Since.Before(run.armListener.requestAt) {
			return false
		}
		if run.Inputs["client"] != "space" {
			return true
		}
	}
	return e.ownsConsumer()
}

func armBindingConflict(e NewSessionEvidence) bool {
	return e.Foreground.ID != "" && e.Binding.Foreground.ID != "" && e.Binding.Foreground != e.Foreground &&
		e.Binding.PID == e.Consumer.PID && e.Binding.Since.Equal(e.Consumer.Since)
}

func awaitingArmBinding(e NewSessionEvidence, adapter agentprofile.RecipeAdapter) bool {
	return (adapter == agentprofile.RecipeRoutedRoot || adapter == agentprofile.RecipeHolderExtension) &&
		!e.Waiter && e.Consumer.valid() && e.Consumer.Kind == e.Kind && !e.ownsConsumer() && !armBindingConflict(e)
}

func (p *armListenerProof) routedTargetChanged(e NewSessionEvidence) bool {
	if p.routeAt.IsZero() || e.AwaitingForeground {
		return false
	}
	if !e.routedForegroundReady() || e.Foreground.Directory != p.foreground.Directory {
		return true
	}
	if p.home && p.submitted && !e.Home && p.foreground.ID == "" {
		return e.ForegroundAt.Before(p.requestAt)
	}
	return p.foreground != e.Foreground || e.ForegroundAt.Before(p.routeAt)
}

func (run *Run) armListenerEvidence(ctx context.Context, s *Step, foreground string) (NewSessionEvidence, bool) {
	adapter := agentprofile.BuiltinRecipeAdapter(run.Box.Fields["adapter"])
	client := run.Inputs["client"]
	if run.Box.NewSession == nil || adapter == agentprofile.RecipeUnsupported {
		run.armStop(s, OutcomeUnsupported, unsupportedArmListener)
		return NewSessionEvidence{}, false
	}
	if client != "space" && adapter != agentprofile.RecipeNativeWait {
		run.armStop(s, OutcomeNeedsHuman, "Use client=space for this agent.")
		return NewSessionEvidence{}, false
	}
	p := run.armListener
	e, err := run.Box.NewSession(ctx, foreground)
	// A client on a busy machine can miss its own short limit. Nobody repeats
	// an automatic run, so it asks again until this wait ends.
	for err == nil && run.Box.CheckListenerTarget != nil && e.clientSilent() {
		// Its last check can fail after it showed a listener.
		p.rememberRegistration(e)
		if waitErr := run.waitListenerEvidence(ctx, s); waitErr != nil {
			if ctx.Err() == nil {
				run.sessionError(ctx, s, waitErr)
				return NewSessionEvidence{}, false
			}
			break
		}
		if run.stopped {
			return NewSessionEvidence{}, false
		}
		next, nextErr := run.Box.NewSession(ctx, foreground)
		if nextErr != nil && errors.Is(context.Cause(ctx), errScreenWaitFailSafe) {
			break // The wait ended inside this read, so the last answer counts.
		}
		e, err = next, nextErr
	}
	silent := err == nil && e.clientSilent() && errors.Is(context.Cause(ctx), errScreenWaitFailSafe)
	switch {
	case ctx.Err() != nil && !silent:
		run.armListenerUnconfirmed(s)
	case errors.Is(err, ErrListenerTargetChanged) || err == nil && p.enrollment != "" && e.Enrollment != p.enrollment:
		run.armStop(s, OutcomeUnconfirmed, armTargetChanged)
	case err != nil:
		run.armListenerUnconfirmed(s)
	case e.Enrollment == "":
		run.end(s, OutcomeNeedsHuman, fmt.Sprintf("No matching bound enrollment for %s. Inspect its membership with yoloctl chat status --space %s.", run.Box.Fields["name"], run.Box.Fields["space"]))
	case e.Stopped:
		run.end(s, OutcomeNeedsHuman, fmt.Sprintf("%s is stopped. Run yoloctl chat connect %s --client %s --space %s.", client, run.Box.Fields["name"], client, run.Box.Fields["space"]))
	case e.clientSilent() || e.ReadAt.IsZero():
		run.end(s, OutcomeNeedsHuman, fmt.Sprintf("Could not read %s's connection or listener registration. Inspect airc status %s in %s.", client, client, run.Box.Fields["name"]))
	// A new subscriber on the enrolled client skips the pending batch and
	// delivers a notice, so a pending ID alone never blocks it. The adapter
	// selects the expected kind; a one-shot wait still requires recovery.
	case e.Pending && (client != "space" || e.Kind != "subscribe"):
		if client == "space" {
			run.armStop(s, OutcomeNeedsHuman, "Delivery is pending. Review it in the original conversation using the installed AIRC recovery procedure.")
		} else {
			run.armStop(s, OutcomeNeedsHuman, "A delivery is pending. Resolve that batch in its original conversation using the installed AIRC recovery procedure.")
		}
	case (adapter == agentprofile.RecipeHolderExtension || adapter == agentprofile.RecipeRoutedRoot) && e.Wake != run.Inputs["wake"]:
		run.end(s, OutcomeNeedsHuman, fmt.Sprintf("The box role selects %s. Omit the wake override.", e.Wake))
	case adapter == agentprofile.RecipeRoutedRoot && p.routedTargetChanged(e):
		run.armStop(s, OutcomeUnconfirmed, armTargetChanged)
	case p.foreground.ID != "" && (e.Foreground.ID != "" || !e.AwaitingForeground) && p.foreground != e.Foreground,
		p.home && !p.submitted && e.Foreground.ID != "":
		run.armStop(s, OutcomeUnconfirmed, armTargetChanged)
	default:
		p.enrollment = e.Enrollment
		p.rememberRegistration(e)
		p.home = p.home || !e.AwaitingForeground && e.Home && e.Foreground.ID == ""
		if adapter == agentprofile.RecipeRoutedRoot && e.routedForegroundReady() && !e.AwaitingForeground {
			p.routeAt, p.foreground = e.ForegroundAt, e.Foreground
		}
		if e.Foreground.ID != "" {
			p.foreground = e.Foreground
		}
		return e, true
	}
	run.armUnsent()
	return NewSessionEvidence{}, false
}

func (run *Run) checkArmInput(ctx context.Context, s *Step, command string) bool {
	p := run.armListener
	adapter := agentprofile.BuiltinRecipeAdapter(run.Box.Fields["adapter"])
	status := command == "/status" && adapter == agentprofile.RecipeStatusPanel
	e, ok := run.armListenerEvidence(ctx, s, p.foreground.ID)
	for ok && s.Submit == nil && awaitingArmBinding(e, adapter) {
		if !run.waitArmEvidence(ctx, s) {
			return false
		}
		e, ok = run.armListenerEvidence(ctx, s, p.foreground.ID)
	}
	if !ok || !run.look(ctx, s, "key") {
		return false
	}
	if s.Submit != nil && !run.term.freshDraft() {
		return true // the submit step reports the exact-draft refusal
	}
	if run.term.matchKind("busy") != "" {
		run.armStop(s, OutcomeBusy, "The agent is working. Wait for its empty idle prompt.")
		return false
	}
	switch {
	case p.lostRegistration(e):
		if s.Submit != nil && !status {
			run.stopArmQueued(s)
		} else {
			run.armListenerUnconfirmed(s)
		}
		return false
	case status && !e.Waiter && (!e.Consumer.valid() || e.Consumer.Kind == e.Kind):
		return true
	case e.Waiter || e.Consumer.valid():
		if s.Submit != nil && !status {
			run.stopArmQueued(s)
			return false
		}
		if run.armListenerOwner(e, adapter) {
			if e.Consumer.Wake == run.Inputs["wake"] {
				run.vars["listener"] = "armed"
				run.end(s, OutcomeOK, "")
			} else {
				run.end(s, OutcomeNeedsHuman, fmt.Sprintf("The listener already uses %s. Keep that listener and use its registered wake mode.", e.Consumer.Wake))
			}
		} else {
			run.stopOccupiedListener(s, adapter)
		}
		return false
	case !run.armForegroundReady(e, adapter):
		run.armListenerUnconfirmed(s)
		return false
	}
	if (adapter == agentprofile.RecipeNativeWait || adapter == agentprofile.RecipeRoutedRoot) && e.Foreground.ID != "" {
		switch e.ForegroundState {
		case "working":
			run.armStop(s, OutcomeBusy, "The agent is working. Wait for its empty idle prompt.")
			return false
		case "idle":
		default:
			run.stopForForegroundState(s, e.ForegroundState)
			run.armUnsent()
			return false
		}
	}
	if s.Submit != nil {
		p.requestAt = e.ReadAt
	}
	return true
}

// A panel key has no listener evidence read of its own. Recheck the target
// first, then classify a new frame without recursively closing a panel.
func (run *Run) refreshArmPanel(ctx context.Context, s *Step, phase string) bool {
	ctx, cancel := ScreenWaitContext(ctx, run.ScreenWaitFailSafe)
	defer cancel()
	if err := run.Box.CheckListenerTarget(ctx); err != nil {
		if errors.Is(err, ErrListenerTargetChanged) {
			run.armStop(s, OutcomeUnconfirmed, armTargetChanged)
		} else {
			run.armListenerUnconfirmed(s)
		}
		return false
	}
	f, err := run.term.unheldFrame(ctx)
	if err != nil {
		run.sessionError(ctx, s, err)
		return false
	}
	return run.classify(s, f, phase)
}

func (run *Run) stopArmQueued(s *Step) {
	run.armStop(s, OutcomePartial, "A listener registered before Enter. Have the owner discard the unsent request in this composer.")
}

func (run *Run) armUnsent() {
	if run.term != nil && run.term.draft != nil {
		run.noteUnsent()
		run.result.Outcome = OutcomePartial
	}
}

func (run *Run) armStop(s *Step, outcome, reason string) {
	run.stopAt(s, Stop{Outcome: outcome, Reason: reason})
	run.armUnsent()
}

func (run *Run) armListenerUnconfirmed(s *Step) {
	reason := armUnconfirmed
	if p := run.armListener; p != nil && p.submitted {
		reason = "The listener request was submitted. Follow the installed AIRC recovery procedure in this conversation without repeating the request."
	}
	run.armStop(s, OutcomeUnconfirmed, reason)
}

func (run *Run) stopOccupiedListener(s *Step, adapter agentprofile.RecipeAdapter) {
	stop := Stop{Outcome: OutcomeNeedsHuman, Reason: "This client already has a listener. Leave it with its current owner."}
	if adapter == agentprofile.RecipeNativeWait && !run.armListener.submitted {
		stop.Remedy = newSessionAgyListenerRemedy
	}
	run.stopAt(s, stop)
	run.armUnsent()
}

func (run *Run) stopArmSuccess(ctx context.Context, s *Step) {
	if run.vars["listener"] == "armed" {
		run.stopAt(s, *s.Stop)
		return
	}
	if agentprofile.BuiltinRecipeAdapter(run.Box.Fields["adapter"]) == agentprofile.RecipeObservedHook {
		run.readArmListener(ctx, s, true)
		return
	}
	run.armListenerUnconfirmed(s)
}
