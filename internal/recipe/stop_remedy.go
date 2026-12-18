package recipe

import (
	"fmt"
	"slices"

	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/layout"
)

const newSessionAgyListenerRemedy = "new-session-agy-listener"

func (run *Run) stopRemedy(remedy string) string {
	if remedy != newSessionAgyListenerRemedy || run.Inputs["client"] != "space" ||
		agentprofile.BuiltinRecipeAdapter(run.Box.Fields["adapter"]) != agentprofile.RecipeNativeWait {
		return ""
	}
	box, space, wake := run.Box.Fields["name"], run.Box.Fields["space"], run.Inputs["wake"]
	if layout.ValidateName("agentbox", box) != nil || layout.ValidateExistingSpaceName(space) != nil ||
		!slices.Contains([]string{"mentions", "messages", "all"}, wake) {
		return ""
	}
	return fmt.Sprintf("Once agy is idle and pending delivery is settled, run yoloctl recipe run new-session %s --space %s --input wake=%s to start a fresh conversation and re-arm chat.", box, space, wake)
}

// MissingScreenDeclaration reports a pre-attach refusal with a built-in
// remedy that can also appear in a saved trigger's Activity.
func MissingScreenDeclaration(box, space, builtin string) Result {
	result := Result{Outcome: "unconfirmed", Reason: "Pi's recipe attachment needs a declaration ID"}
	action := "and do the task in Pi."
	switch builtin {
	case "compact":
		action = "and use Pi's native /compact."
	case "new-session":
		result.Reason = "managed new-session needs a declaration ID"
		action = "and use the agent's native new-conversation action."
	}
	if layout.ValidateName("agentbox", box) == nil && layout.ValidateExistingSpaceName(space) == nil {
		result.Remedy = fmt.Sprintf("From the host, run yoloctl box attach %s --space %s %s", box, space, action)
		result.publicRemedy = result.Remedy
	}
	return result
}

func isStatusWait(w *Wait) bool {
	return w != nil && len(w.For) == 1 && (w.For[0] == "status_panel" || w.For[0] == "status_session")
}

// setStatusWaitRemedy uses the wait that stopped and the last accepted
// submission. It can advise on the current terminal only while it is readable.
func (run *Run) setStatusWaitRemedy(s *Step, terminalLost bool) {
	const panelAdvice = "In the same terminal, close the visible Session status panel once with Esc when it appears."
	if run.armListener != nil && s != nil && isStatusWait(s.Wait) &&
		run.term != nil && run.term.lastSubmit != nil && run.term.lastSubmit.command == "/status" {
		if !terminalLost && run.term.panel() != "" {
			run.result.Remedy = panelAdvice
		}
		return
	}
	compact := run.isBuiltinCompact()
	if (run.Box.RestartNewSession == nil && !compact) || agentprofile.BuiltinRecipeAdapter(run.Box.Fields["adapter"]) != agentprofile.RecipeStatusPanel ||
		s == nil || !isStatusWait(s.Wait) ||
		run.term == nil || run.term.lastSubmit == nil || run.term.lastSubmit.command != "/status" {
		return
	}
	box, space := run.Box.Fields["name"], run.Box.Fields["space"]
	if layout.ValidateName("agentbox", box) != nil || layout.ValidateExistingSpaceName(space) != nil {
		return
	}
	inspect := fmt.Sprintf("`yoloctl box session %s --space %s` from the host to inspect the current session", box, space)
	if !compact {
		inspect += " before starting or arming anything"
	}
	inspect += "."
	if terminalLost {
		if run.Source == SourceBuiltin {
			run.result.Reason += ". " + run.statusReadPhase()
		}
		run.result.Remedy = "Run " + inspect
		return
	}
	if run.result.Outcome == OutcomeNeedsHuman && run.result.LiteralStop != "" && run.term.showing == "status_layout" {
		// The panel guard already gives the close-and-widen instruction.
		run.result.Remedy = ""
		return
	}
	var advice string
	p := run.term.newSession
	switch {
	case compact:
		advice = panelAdvice + run.compactResultAdvice()
	case p == nil || !p.restarted:
		advice = "Finish the pending status read in the observed terminal. Close a visible Session status panel once with Esc before any new run at an empty idle prompt."
	case !p.armSubmitted:
		advice = "The replacement received /status. No listener request was sent. Close Session status once when visible. At its idle prompt, verify the current thread ID. Arm once with wake=" + p.wake + " only if the registration is free and delivery is settled."
	default:
		advice = "In that conversation, close only a visible Session status panel and verify the subscriber with the installed Codex recovery procedure. Never repeat the kickoff on an uncertain result."
	}
	run.result.Remedy = advice + " Leave any person's draft alone. If the observed terminal is unavailable, run " + inspect
}

// setBusyStatusDraftRemedy advises only on the exact draft still visible when
// the pre-Enter busy guard stops built-in new-session or compact.
func (run *Run) setBusyStatusDraftRemedy() {
	ss := run.term
	if (run.Box.RestartNewSession == nil && !run.isBuiltinCompact()) || agentprofile.BuiltinRecipeAdapter(run.Box.Fields["adapter"]) != agentprofile.RecipeStatusPanel ||
		ss == nil || !ss.freshDraft() || ss.draft.text != "/status" {
		return
	}
	run.result.Remedy = "When Codex is idle, press Ctrl+U in the same composer only if it still contains the unchanged, unsent /status draft. Leave any changed or peer draft alone." + run.compactResultAdvice()
}

func (run *Run) isBuiltinCompact() bool {
	return run.Source == SourceBuiltin && run.Name == "compact"
}

func (run *Run) compactResultAdvice() string {
	// Compact reaches its second status read only after observing a compaction result.
	if before := run.vars["thread_before"]; run.isBuiltinCompact() && before != "" && before != Unavailable {
		return " Inspect the compaction result in that conversation before considering another run."
	}
	return ""
}

func (run *Run) statusReadPhase() string {
	if run.builtin("compact") {
		if before := run.vars["thread_before"]; before != "" && before != Unavailable {
			return "/status was submitted after compaction returned a result."
		}
		return "/status was submitted before /compact."
	}
	if p := run.term.newSession; p != nil && p.restarted {
		if p.armSubmitted {
			return "The listener request was submitted in the replacement. Keep dispatch pending."
		}
		return "The box restarted. No listener request was sent. Keep dispatch pending."
	}
	return "/status was submitted in the original conversation before restart."
}

func (run *Run) sessionInspection() string {
	box, space := run.Box.Fields["name"], run.Box.Fields["space"]
	if layout.ValidateName("agentbox", box) != nil || layout.ValidateExistingSpaceName(space) != nil {
		return "Inspect the current session from the host."
	}
	return fmt.Sprintf("Inspect the current session with yoloctl box session %s --space %s.", box, space)
}
