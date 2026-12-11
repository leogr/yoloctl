package recipe

import (
	"context"
	"time"

	"github.com/leogr/yoloctl/internal/agentprofile"
)

const newSessionRestartCommand = "box restart --new-session --no-autoupdate (ends box processes and interrupts forwards)"

// NewSessionRestartProof binds the restart to the enrolled client and the last
// real input on the old holder when its idle composer was observed.
type NewSessionRestartProof struct {
	Enrollment   string
	LastNonFocus uint64
}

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
	if agentprofile.BuiltinRecipeAdapter(run.Box.Fields["agent"]) == agentprofile.RecipeStatusPanel {
		foreground = p.old.ID
	}
	e, err := run.Box.NewSession(readCtx, foreground)
	if err != nil {
		run.end(s, OutcomeUnconfirmed, "could not recheck the selected run before restart: "+err.Error())
		return
	}
	if !e.CanRestart || !p.sameClient(e) || e.Pending || e.Foreground != p.old || e.ReadAt.IsZero() {
		run.end(s, OutcomeNeedsHuman, "the old foreground or named client changed before running new-session")
		return
	}
	if !run.look(readCtx, s, "key") {
		return
	}
	if ss.kind(ss.showing) != "free" {
		run.end(s, OutcomeNeedsHuman, "wait for the old conversation's idle composer before restarting")
		return
	}
	p.checkedAt = e.ReadAt
	term, err := run.Box.RestartNewSession(ctx, NewSessionRestartProof{Enrollment: p.enrollment, LastNonFocus: ss.frame.LastNonFocus})
	if err != nil {
		run.result.Commands = append(run.result.Commands, CommandReport{Line: newSessionRestartCommand, Note: err.Error()})
		run.end(s, OutcomeUnconfirmed, "inspect the restart operation before trying another action: "+err.Error())
		return
	}
	exit := 0
	run.result.Commands = append(run.result.Commands, CommandReport{Line: newSessionRestartCommand, Exit: &exit})
	p.restarted = true
	run.Box.Terminal = term
	run.term = &session{t: term, screens: ss.screens, sent: ss.sent, newSession: p}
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
	adapter := agentprofile.BuiltinRecipeAdapter(run.Box.Fields["agent"])
	foreground := ""
	if adapter == agentprofile.RecipeStatusPanel {
		foreground = run.vars["conversation"]
	}
	evidence, err := run.Box.NewSession(readCtx, foreground)
	if err != nil {
		return run.refuseNewSessionSubmit(s, "the current conversation and listener could not be checked: "+err.Error())
	}
	if !p.sameClient(evidence) || evidence.Pending || evidence.Waiter {
		return run.refuseNewSessionSubmit(s, "the named client changed, is disconnected, or has delivery waiting for inspection")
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
		if !p.fresh || p.armSubmitted || !stillFresh || evidence.ForegroundAt.Before(p.checkedAt) ||
			evidence.Consumer != (NewSessionConsumer{}) {
			return run.refuseNewSessionSubmit(s, "the new conversation or the named client changed before arming")
		}
		p.armAt = evidence.ReadAt
	}
	return true
}

func (run *Run) refuseNewSessionSubmit(s *Step, reason string) bool {
	run.result.Sent = append(run.term.sent, "enter not sent")
	run.end(s, OutcomePartial, "text=queued enter=not_sent: "+reason)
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
	adapter := agentprofile.BuiltinRecipeAdapter(run.Box.Fields["agent"])
	foreground := ""
	if s.Read.NewSessionID != "" {
		foreground = run.vars[s.Read.NewSessionID]
		if adapter != agentprofile.RecipeStatusPanel || foreground == "" || foreground == Unavailable {
			run.end(s, OutcomeUnconfirmed, "the native status panel did not prove the foreground thread")
			return
		}
	}
	for {
		evidence, err := run.Box.NewSession(ctx, foreground)
		if evidence.Remedy != "" {
			run.result.Remedy = evidence.Remedy
		}
		if mode != "capture" && !evidence.ForegroundAt.Before(p.checkedAt) && p.switched(evidence.Foreground) {
			if id := run.vars["conversation"]; id != "" && id != evidence.Foreground.ID {
				run.end(s, OutcomeUnconfirmed, "the foreground changed again during listener handoff")
				return
			}
			run.vars["cleared"] = "true"
			run.vars["conversation"] = evidence.Foreground.ID
		}
		if err != nil {
			run.end(s, OutcomeUnconfirmed, "could not check the listener handoff: "+err.Error())
			return
		}
		if !evidence.StatusRead || !evidence.Connected || evidence.Enrollment == "" ||
			p != nil && evidence.Enrollment != p.enrollment {
			run.end(s, OutcomeNeedsHuman, "the selected enrollment or named chat connection is unavailable")
			return
		}
		switch mode {
		case "capture":
			if p != nil {
				run.end(s, OutcomeInvalid, "new-session has already captured its foreground")
				return
			}
			wake := evidence.Wake
			if adapter.CanSelectWake() && run.Inputs["wake"] != "" {
				wake = run.Inputs["wake"]
			} else if run.Inputs["wake"] != "" && run.Inputs["wake"] != wake {
				run.end(s, OutcomeNeedsHuman, "this adapter uses its installed wake mode")
				return
			}
			if evidence.Foreground.ID == "" || wake == "" || evidence.Kind == "" || evidence.Pending ||
				!evidence.CanRestart && (adapter != agentprofile.RecipeHolderExtension || evidence.Waiter ||
					evidence.Consumer != (NewSessionConsumer{}) && !evidence.ownsConsumer()) {
				run.end(s, OutcomeNeedsHuman, "the current conversation, wake policy or owner of the chat listener could not be verified")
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
			if run.vars["conversation"] == evidence.Foreground.ID && p.armed(evidence.Foreground, evidence) {
				run.vars["listener"] = "armed"
				run.result.Remedy = ""
				return
			}
		}

		frame, err := ss.t.Wait(ctx, ss.frame.Revision, time.Second)
		for err == nil && frame.Holding {
			frame, err = ss.t.Wait(ctx, frame.Revision, time.Second)
		}
		if err != nil {
			if ctx.Err() != nil {
				run.end(s, OutcomeUnconfirmed, "the listener handoff did not reach "+mode)
				return
			}
			run.sessionError(ctx, s, err)
			return
		}
		if !run.observe(s, frame, "wait") {
			return
		}
	}
}
