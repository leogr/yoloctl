package recipe

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/leogr/yoloctl/internal/agentprofile"
)

const newSessionRestartCommand = "box restart --new-session --no-autoupdate (ends box processes and interrupts forwards)"

// NewSessionRestartProof binds the restart to the enrolled client and the last
// real input on the old holder when its idle composer was observed.
type NewSessionRestartProof struct {
	Enrollment   string
	ForegroundID string
	LastNonFocus uint64
	Interrupt    bool
	WakeOverride string
}

// NewSessionRestartError means the restart was requested. Restarted means
// the controller confirmed the replacement before attachment failed.
type NewSessionRestartError struct {
	Err       error
	Restarted bool
}

func (e *NewSessionRestartError) Error() string { return e.Err.Error() }
func (e *NewSessionRestartError) Unwrap() error { return e.Err }

func (run *Run) restartNewSession(ctx context.Context, s *Step) {
	if run.Box.RestartNewSession == nil {
		run.end(s, OutcomeUnsupported, "the current command has no managed new-session restart")
		return
	}
	readCtx, cancel := ScreenWaitContext(ctx, run.ScreenWaitFailSafe)
	defer cancel()
	if !run.look(readCtx, s, "key") {
		return
	}
	ss := run.term
	p := ss.newSession
	if p == nil || !p.restartAllowed || p.restarted {
		run.end(s, OutcomeInvalid, "new-session restart requires one capture of a tracked holder")
		return
	}
	foreground := ""
	if agentprofile.BuiltinRecipeAdapter(run.Box.Fields["adapter"]) == agentprofile.RecipeStatusPanel {
		foreground = p.old.ID
	}
	e, err := run.Box.NewSession(readCtx, foreground)
	if err != nil {
		run.end(s, OutcomeUnconfirmed, "could not recheck the selected run before restart: "+err.Error())
		run.result.Remedy = run.sessionInspection()
		return
	}
	if e.Pending && p.sameClient(e) {
		run.end(s, OutcomeNeedsHuman, "Delivery is pending. Review it in the original conversation using the installed AIRC recovery procedure.")
		return
	}
	if !e.CanRestart || !p.sameClient(e) || e.Foreground != p.old || e.ReadAt.IsZero() {
		run.end(s, OutcomeNeedsHuman, "the old foreground or named client changed before running new-session")
		run.result.Remedy = run.sessionInspection()
		return
	}
	if !run.look(readCtx, s, "key") {
		return
	}
	if !run.newSessionActivityAllowsRestart(s, e.ForegroundState) {
		return
	}
	interrupt := run.Inputs["interrupt"] == "yes"
	if ss.kind(ss.showing) != "free" && (!interrupt || ss.matchKind("busy") == "") {
		run.end(s, OutcomeNeedsHuman, "The original conversation has no usable composer. Inspect it before restarting.")
		run.result.Remedy = run.sessionInspection()
		return
	}
	p.checkedAt = e.ReadAt
	if interrupt {
		run.interruptNotice("Restarting this box ends the turn and other box processes and interrupts forwards.")
	}
	term, err := run.Box.RestartNewSession(ctx, NewSessionRestartProof{
		Enrollment: p.enrollment, ForegroundID: p.old.ID, LastNonFocus: ss.frame.LastNonFocus,
		Interrupt: interrupt, WakeOverride: run.Inputs["wake"],
	})
	if err != nil {
		var failure *NewSessionRestartError
		if errors.As(err, &failure) {
			report := CommandReport{Line: newSessionRestartCommand, Note: err.Error()}
			if failure.Restarted {
				exit := 0
				report.Exit = &exit
			}
			run.result.Commands = append(run.result.Commands, report)
		}
		run.end(s, OutcomeUnconfirmed, err.Error())
		return
	}
	exit := 0
	run.result.Commands = append(run.result.Commands, CommandReport{Line: newSessionRestartCommand, Exit: &exit})
	p.restarted = true
	run.Box.Terminal = term
	run.term = &session{t: term, screens: ss.screens, sent: ss.sent, newSession: p}
}

func (run *Run) newSessionActivityAllowsRestart(s *Step, state string) bool {
	switch state {
	case "", "idle":
		return true
	case "working":
		if run.Inputs["interrupt"] == "yes" {
			return true
		}
		run.stopNewSessionWorking(s)
	default:
		run.stopForForegroundState(s, state)
	}
	return false
}

func (run *Run) checkNewSessionSubmit(ctx context.Context, s *Step) bool {
	ss, ok := run.screenSession(s)
	if !ok {
		return false
	}
	p := ss.newSession
	if p == nil || ss.draft == nil {
		run.end(s, OutcomeInvalid, "new-session submission requires foreground capture and a fresh draft")
		return false
	}
	readCtx, cancel := ScreenWaitContext(ctx, run.ScreenWaitFailSafe)
	defer cancel()
	adapter := agentprofile.BuiltinRecipeAdapter(run.Box.Fields["adapter"])
	foreground := ""
	if adapter == agentprofile.RecipeStatusPanel {
		foreground = run.vars["conversation"]
	}
	evidence, err := run.Box.NewSession(readCtx, foreground)
	if err != nil {
		return run.refuseNewSessionSubmit(s, "the current conversation and listener could not be checked: "+err.Error())
	}
	if !p.sameClient(evidence) {
		return run.refuseNewSessionSubmit(s, "the enrolled client changed or could not be verified")
	}
	if evidence.Pending {
		conversation := "the replacement conversation"
		if s.Submit.NewSession == "switch" {
			conversation = "the original conversation"
		}
		run.refuseNewSessionSubmit(s, "a delivery is pending on space")
		run.result.Remedy = "Review that batch in " + conversation + " using the installed AIRC recovery procedure. Inspect the queued draft in that same composer."
		return false
	}
	if evidence.Waiter {
		return run.refuseNewSessionSubmit(s, "space already has a registered waiter")
	}
	switch s.Submit.NewSession {
	case "switch":
		matching := evidence.Consumer == (NewSessionConsumer{}) ||
			evidence.ownsConsumer() && evidence.Consumer == p.consumer
		if adapter != agentprofile.RecipeHolderExtension || ss.draft.text != "/new" || p.switchSubmit != nil || evidence.Foreground != p.old ||
			evidence.ReadAt.IsZero() || !matching {
			return run.refuseNewSessionSubmit(s, "the old Pi foreground or listener changed before the switch")
		}
		p.checkedAt = evidence.ReadAt
	case "arm":
		stillFresh := p.switched(evidence.Foreground) && evidence.Foreground.ID == run.vars["conversation"]
		if adapter.CanArmFromHome() {
			stillFresh = stillFresh || p.restarted && evidence.Home && evidence.Foreground.ID == ""
		}
		if evidence.Consumer != (NewSessionConsumer{}) {
			return run.refuseNewSessionSubmit(s, "space already has a listener whose target is unverified")
		}
		if !p.fresh || p.armSubmitted || !stillFresh || evidence.ForegroundAt.Before(p.checkedAt) {
			return run.refuseNewSessionSubmit(s, "the new conversation or the named client changed before arming")
		}
		p.armAt = evidence.ReadAt
	}
	return true
}

func (run *Run) refuseNewSessionSubmit(s *Step, reason string) bool {
	run.noteUnsent()
	if s.Submit.NewSession == "switch" {
		run.end(s, OutcomePartial, "/new was typed in the original conversation. Enter was withheld because "+reason+".")
		run.result.Remedy = "Inspect that draft in the original conversation."
	} else {
		run.end(s, OutcomePartial, "Listener request typed. Enter was withheld because "+reason+".")
		run.result.Remedy = "Inspect airc status space in the intended replacement. Leave any occupied registration in place."
	}
	return false
}

func (run *Run) readNewSession(ctx context.Context, s *Step) {
	if run.Box.NewSession == nil {
		run.end(s, OutcomeUnsupported, "this box has no listener handoff evidence")
		return
	}
	ctx, cancel := ScreenWaitContext(ctx, run.ScreenWaitFailSafe)
	defer cancel()
	if !run.look(ctx, s, "wait") {
		return
	}
	ss := run.term
	mode := s.Read.NewSession
	p := ss.newSession
	if mode != "capture" && (p == nil || (!p.restarted && p.switchSubmit == nil)) {
		run.end(s, OutcomeInvalid, "listener handoff requires a captured and replaced conversation")
		return
	}
	adapter := agentprofile.BuiltinRecipeAdapter(run.Box.Fields["adapter"])
	foreground := ""
	if s.Read.NewSessionID != "" {
		foreground = run.vars[s.Read.NewSessionID]
		if adapter != agentprofile.RecipeStatusPanel || foreground == "" || foreground == Unavailable {
			run.end(s, OutcomeUnconfirmed, "Session status did not show a usable thread ID. "+run.statusReadPhase())
			run.result.Remedy = run.sessionInspection()
			return
		}
	}
	for {
		evidence, err := run.Box.NewSession(ctx, foreground)
		if mode != "capture" && !evidence.ForegroundAt.Before(p.checkedAt) && p.switched(evidence.Foreground) {
			if id := run.vars["conversation"]; id != "" && id != evidence.Foreground.ID {
				run.end(s, OutcomeUnconfirmed, "the foreground changed again during listener handoff")
				run.result.Remedy = run.sessionInspection()
				return
			}
			run.vars["cleared"] = "true"
			run.vars["conversation"] = evidence.Foreground.ID
		}
		if err != nil {
			run.end(s, OutcomeUnconfirmed, "could not check the listener handoff: "+err.Error())
			run.result.Remedy = run.sessionInspection()
			return
		}
		if evidence.Enrollment == "" || p != nil && evidence.Enrollment != p.enrollment {
			run.end(s, OutcomeNeedsHuman, fmt.Sprintf("No matching bound enrollment for %s. Inspect its membership with yoloctl chat status --space %s.", run.Box.Fields["name"], run.Box.Fields["space"]))
			return
		}
		if !evidence.StatusRead || !evidence.Connected {
			if evidence.Stopped {
				run.end(s, OutcomeNeedsHuman, fmt.Sprintf("The enrolled client is stopped. Run yoloctl chat connect %s --space %s.", run.Box.Fields["name"], run.Box.Fields["space"]))
			} else {
				run.end(s, OutcomeNeedsHuman, "Could not verify the enrolled client's status or identity. Inspect airc status space in the selected box.")
			}
			return
		}
		switch mode {
		case "capture":
			if p != nil {
				run.end(s, OutcomeInvalid, "new-session has already captured its foreground")
				return
			}
			wake := evidence.Wake
			if requested := run.Inputs["wake"]; requested != "" && requested != wake {
				switch {
				case adapter.CanSelectWake():
					wake = requested
				case adapter == agentprofile.RecipeObservedHook && evidence.ownsConsumer() &&
					evidence.Consumer.Kind == evidence.Kind && evidence.Consumer.Wake == requested:
					wake = requested
				case adapter == agentprofile.RecipeObservedHook:
					run.end(s, OutcomeNeedsHuman, fmt.Sprintf("Omit the wake override to verify the role's %s mode. To verify a different Claude setting, check airc status space and supply the original monitor's registered mode.", wake))
					return
				default:
					run.end(s, OutcomeNeedsHuman, fmt.Sprintf("The role selects %s. Omit the wake override before switching conversations.", wake))
					return
				}
			}
			if evidence.Pending {
				run.end(s, OutcomeNeedsHuman, "A delivery is pending on space. Review that batch in the original conversation using the installed AIRC recovery procedure.")
				return
			}
			if evidence.Foreground.ID == "" {
				run.end(s, OutcomeUnconfirmed, "Could not identify the original foreground.")
				run.result.Remedy = run.sessionInspection()
				return
			}
			if !run.newSessionActivityAllowsRestart(s, evidence.ForegroundState) {
				return
			}
			if wake == "" || evidence.Kind == "" ||
				!evidence.CanRestart && (adapter != agentprofile.RecipeHolderExtension || evidence.Waiter ||
					evidence.Consumer != (NewSessionConsumer{}) && !evidence.ownsConsumer()) {
				run.end(s, OutcomeNeedsHuman, "Could not establish the listener owner or wake in the original conversation. Inspect airc status space there.")
				return
			}
			ss.newSession = &newSessionProof{old: evidence.Foreground, consumer: evidence.Consumer, enrollment: evidence.Enrollment,
				kind: evidence.Kind, wake: wake, restartAllowed: evidence.CanRestart}
			run.vars["clear_wake"] = wake
			return
		case "fresh":
			fresh := p.switched(evidence.Foreground)
			if adapter.CanArmFromHome() {
				fresh = fresh || p.restarted && evidence.Home && evidence.Foreground.ID == ""
			}
			if fresh && !evidence.ForegroundAt.Before(p.checkedAt) && evidence.Consumer == (NewSessionConsumer{}) &&
				!evidence.Waiter && !evidence.Pending {
				p.fresh = true
				return
			}
		case "armed":
			if run.vars["conversation"] != evidence.Foreground.ID {
				break
			}
			if p.armed(evidence.Foreground, evidence) {
				run.vars["listener"] = "armed"
				run.result.Remedy = ""
				return
			}
			if p.ownsReplacementConsumer(evidence.Foreground, evidence) {
				run.end(s, OutcomeUnconfirmed, "the replacement listener registered with a different wake mode")
				run.reportHandoffStop(mode, evidence)
				return
			}
		}

		if err := run.waitListenerEvidence(ctx, s); err != nil {
			if ctx.Err() != nil {
				run.end(s, OutcomeUnconfirmed, "the listener handoff did not reach "+mode)
				run.reportHandoffStop(mode, evidence)
				return
			}
			run.sessionError(ctx, s, err)
			return
		}
		if run.stopped {
			return
		}
	}
}

// A registration can change without screen bytes changing. Recheck on each
// bounded terminal wait, or on the same interval for observation-only runs.
func (run *Run) waitListenerEvidence(ctx context.Context, s *Step) error {
	if ss := run.term; ss != nil {
		frame, err := ss.t.Wait(ctx, ss.frame.Revision, time.Second)
		for err == nil && frame.Holding {
			frame, err = ss.t.Wait(ctx, frame.Revision, time.Second)
		}
		if err == nil {
			run.observe(ctx, s, frame, "wait")
		}
		return err
	}
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// ValidNewSessionInterrupt is used before the CLI attaches to a box and
// also by direct callers of the built-in recipe.
func ValidNewSessionInterrupt(value string) bool { return value == "yes" || value == "no" }

func (run *Run) originalNewSession() bool {
	if !run.builtin("new-session") {
		return false
	}
	p := run.term.newSession
	return p == nil || (!p.restarted && p.switchSubmit == nil)
}

func (run *Run) stopNewSessionWorking(s *Step) {
	agent := run.Box.Fields["agent"]
	reason := fmt.Sprintf("%s is working in the original conversation. No switch was made. Let the turn finish.", agent)
	if run.term.draft != nil {
		run.noteUnsent()
		reason = "Text was queued. Enter was withheld. " + reason
	}
	run.end(s, OutcomeBusy, reason)
	interrupt := NewSessionInterruptRemedy(run.Box.Fields["name"], run.Box.Fields["space"], run.Inputs["wake"])
	run.setBusyStatusDraftRemedy()
	if run.term.draft != nil && run.result.Remedy == "" {
		run.result.Remedy = "Inspect the draft in that same composer."
	}
	if run.result.Remedy != "" && interrupt != "" {
		run.result.Remedy += " "
	}
	run.result.Remedy += interrupt
}

// NewSessionInterruptRemedy keeps an explicit wake selection in the
// invocation the caller can choose if the dispatch calls for interruption.
func NewSessionInterruptRemedy(box, space, wake string) string {
	if box == "" || space == "" {
		return ""
	}
	command := fmt.Sprintf("yoloctl recipe run new-session %s --space %s --input interrupt=yes", box, space)
	if slices.Contains([]string{"mentions", "messages", "all"}, wake) {
		command += " --input wake=" + wake
	}
	return "Only if the dispatch calls for ending it, run " + command + "."
}

func (run *Run) interruptNotice(effect string) {
	if run.Notice != nil {
		run.Notice(fmt.Sprintf("Interrupt requested for %s in %s. %s", run.Box.Fields["agent"], run.Box.Fields["name"], effect))
	}
}

func (run *Run) interruptPi(ctx context.Context, s *Step) bool {
	ss := run.term
	p := ss.newSession
	evidence, err := run.Box.NewSession(ctx, "")
	if err != nil || !p.sameClient(evidence) || evidence.Foreground != p.old || evidence.ReadAt.IsZero() || evidence.Pending || evidence.Waiter ||
		evidence.Consumer != (NewSessionConsumer{}) && (!evidence.ownsConsumer() || evidence.Consumer != p.consumer) {
		run.end(s, OutcomeUnconfirmed, "Could not recheck the original Pi conversation and its listener. Inspect airc status space there.")
		return false
	}
	if !run.look(ctx, s, "key") {
		return false
	}
	if ss.matchKind("busy") == "" {
		return true
	}
	run.interruptNotice("Pi will receive Escape to end the current action. The box stays up.")
	if err := ss.t.Key(ctx, "escape"); err != nil {
		run.inputError(ctx, s, "key escape", err)
		return false
	}
	p.interrupted = true
	ss.sent = append(ss.sent, "key escape")
	return true
}

func (run *Run) reportHandoffStop(mode string, e NewSessionEvidence) {
	id := run.vars["conversation"]
	p := run.term.newSession
	adapter := agentprofile.BuiltinRecipeAdapter(run.Box.Fields["adapter"])
	occupied := e.Consumer != (NewSessionConsumer{}) || e.Waiter
	if id == "" {
		run.result.Reason = "The switch was accepted. A different foreground has not been confirmed."
		run.result.Remedy = run.sessionInspection()
		return
	}
	if mode == "fresh" && e.Pending {
		run.result.Reason = "The replacement conversation is open. A delivery was pending, so no listener request was sent."
		run.result.Remedy = "Review that batch in the replacement conversation using the installed AIRC recovery procedure."
		return
	}
	if mode == "fresh" && occupied {
		run.result.Reason = "The replacement conversation is open. No listener request was sent. The space client already has a listener or waiter whose target is unverified."
		run.result.Remedy = "Inspect airc status space in the replacement. Leave the registration in place and keep dispatch pending."
		if adapter == agentprofile.RecipeStatusPanel {
			run.result.Remedy += " Check the existing subscriber using the installed Codex procedure."
		}
		return
	}
	if mode != "armed" {
		run.result.Remedy = run.sessionInspection()
		return
	}
	run.result.Reason = "The replacement conversation is open. Its listener binding is unconfirmed."
	if p.armSubmitted {
		run.result.Reason += " The listener request was submitted."
	}
	switch {
	case e.Foreground.ID == id && p.ownsReplacementConsumer(e.Foreground, e) && e.Consumer.Wake != p.wake:
		run.result.Remedy = fmt.Sprintf("The recipe expected %s and saw %s. Leave the listener in place and report the wake mismatch to the coordinator. Keep dispatch pending.", p.wake, e.Consumer.Wake)
	case adapter == agentprofile.RecipeObservedHook && !occupied:
		run.result.Remedy = "In the replacement conversation, check the Claude delivery notice. A waiting monitor resumes after reconnect. If Claude says AIRC delivery stopped, follow the installed Claude wait procedure there. If the client stays connected without a consumer or stop notice, report that to the coordinator."
	case adapter == agentprofile.RecipeStatusPanel && (p.armSubmitted || occupied):
		run.result.Remedy = "Check the existing subscriber in that conversation using the installed Codex procedure. Leave any occupied registration in place and keep dispatch pending until its target is verified."
	case p.armSubmitted || occupied || e.Pending:
		run.result.Remedy = "Inspect airc status space in that conversation before sending another listener request. Keep dispatch pending until its binding is verified."
		if occupied {
			run.result.Remedy += " Leave the registration in place."
		}
	default:
		switch adapter {
		case agentprofile.RecipeStatusPanel:
			run.result.Remedy = "Verify the current thread ID in the replacement and arm its one installed Codex subscriber with wake=" + p.wake + "."
		case agentprofile.RecipeRoutedRoot:
			run.result.Remedy = "Call airc_listen_here once in the replacement conversation."
		case agentprofile.RecipeNativeWait:
			run.result.Remedy = "In the replacement start one native daemon task running airc wait space --deliver --wake " + p.wake + "."
		case agentprofile.RecipeHolderExtension:
			run.result.Remedy = "In the replacement use /airc-listen."
		}
	}
}
