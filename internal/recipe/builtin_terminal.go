package recipe

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/leogr/yoloctl/internal/agentprofile"
)

func (run *Run) builtin(name string) bool {
	return run.Source == SourceBuiltin && run.Name == name
}

// OneInputStatus reports a run that sends /status and Enter together: the
// built-in quota on Codex. Its terminal is opened in the matching private
// mode (StatusSubmitter); a copy keeps the ordinary typed-echo checks.
func OneInputStatus(name string, source Source, agent string) bool {
	return source == SourceBuiltin && name == "quota" && agentprofile.BuiltinRecipeAdapter(agent) == agentprofile.RecipeStatusPanel
}

// StatusSubmitter is a terminal that sends the fixed /status text and
// native Enter as one input: the holder queues both or neither.
type StatusSubmitter interface {
	SubmitStatus(ctx context.Context) error
}

const statusCommand = "/status"

// statusSubmitLabel names the combined input in results and failures.
const statusSubmitLabel = "/status and Enter"

// oneInputStatusPair reports a literal /status type followed by a plain
// submit in a run that sends them together.
func (run *Run) oneInputStatusPair(steps []Step, i int) bool {
	if !OneInputStatus(run.Name, run.Source, run.Box.Fields["agent"]) || i+1 >= len(steps) {
		return false
	}
	t, next := steps[i].Type, steps[i+1]
	return t != nil && t.Input == "" && t.Text == statusCommand && next.Submit != nil && *next.Submit == (Submit{})
}

func (ss *session) matchKind(kind string) string {
	for _, name := range ss.matches {
		if ss.kind(name) == kind {
			return name
		}
	}
	return ""
}

func (ss *session) panel() string {
	for _, name := range ss.matches {
		sc, _ := ss.screens.Get(name)
		if sc.CloseKey != "" {
			return name
		}
	}
	return ""
}

func (run *Run) stopForPerson(s *Step) {
	ss := run.term
	sc, _ := ss.screens.Get(ss.matchKind("person"))
	if sc.Prompt {
		reason := "The composer contains a draft this run cannot claim. Let its owner finish it."
		if ss.newSession != nil && ss.newSession.interrupted && ss.newSession.switchSubmit == nil {
			reason = "The original Pi conversation contains a draft after Escape. /new was not submitted. Have its owner review that draft."
		}
		run.end(s, OutcomeNeedsHuman, reason)
	} else {
		run.end(s, OutcomeNeedsHuman, fmt.Sprintf("%s is showing a dialog or picker. Have its owner resolve that screen.", run.Box.Fields["agent"]))
	}
	if ss.draft != nil || ss.typing != nil {
		run.noteUnsent()
	}
}

func (run *Run) noteUnsent() {
	if len(run.result.Sent) == 0 || run.result.Sent[len(run.result.Sent)-1] != "enter not sent" {
		if run.result.Sent == nil {
			run.result.Sent = run.term.sent
		}
		run.result.Sent = append(run.result.Sent, "enter not sent")
	}
}

func (run *Run) prepareScreen(ctx context.Context, s *Step, phase string) bool {
	ss := run.term
	if panel := ss.panel(); panel != "" {
		if p := run.armListener; p != nil && !p.statusOpen {
			run.armStop(s, OutcomeNeedsHuman, "Have the owner close the open panel before arming.")
			return false
		}
		statusWait := isStatusWait(s.Wait)
		switch {
		case s.Wait != nil && (s.Wait.Gone != "" || slices.Contains(s.Wait.For, panel)),
			statusWait && (panel == "status_panel" || panel == "status_session"),
			s.Key != nil && slices.Contains(s.Key.On, panel),
			s.Read != nil && slices.Contains(s.Read.On, panel),
			s.If != nil && s.If.Screen == panel:
			return true
		}
		if !run.closePanel(ctx, s, phase, panel) {
			return false
		}
		if panel == "status_layout" && statusWait {
			reason := "Closed Session status. "
			if run.armListener == nil {
				reason += run.statusReadPhase() + " "
			}
			run.end(s, OutcomeUnconfirmed, reason+"The controls were clipped. Widen this terminal to see the Session tab.")
			return false
		}
	}
	if ss.matchKind("busy") == "" {
		return true
	}
	if p := run.armListener; p != nil && !p.submitted && (phase == "key" || s.Wait != nil) {
		run.armStop(s, OutcomeBusy, "The agent is working. Wait for its empty idle prompt.")
		return false
	}
	if run.originalNewSession() && run.Inputs["interrupt"] != "yes" {
		run.stopNewSessionWorking(s)
		return false
	}
	if run.builtin("prompt") && phase == "key" {
		run.end(s, OutcomeBusy, fmt.Sprintf("%s is already working. Wait for its empty idle prompt before submitting another prompt.", run.Box.Fields["agent"]))
		if ss.draft != nil {
			run.noteUnsent()
			run.result.Remedy = "Text was queued. Enter was withheld. Inspect the draft in that same composer."
		}
		return false
	}
	return true
}

// closePanel takes one key for the observed panel and rechecks the same
// step after it disappears. A redraw that leaves the panel open cannot
// cause another Escape.
func (run *Run) closePanel(ctx context.Context, s *Step, phase, panel string) bool {
	ss := run.term
	sc, _ := ss.screens.Get(panel)
	if ctx.Err() != nil {
		run.sessionError(ctx, s, ctx.Err())
		return false
	}
	if run.Box.CheckListenerTarget != nil {
		if !run.refreshArmPanel(ctx, s, phase) {
			return false
		}
		current := ss.panel()
		if current == "" {
			run.armListener.statusOpen = false
			return true
		}
		if current != panel {
			run.armListenerUnconfirmed(s)
			return false
		}
	}
	if err := ss.t.Key(ctx, sc.CloseKey); err != nil {
		run.inputError(ctx, s, "key "+sc.CloseKey, err)
		return false
	}
	ss.sent = append(ss.sent, "key "+sc.CloseKey)
	if run.waitForFrame(ctx, s, phase, func() bool { return ss.panel() == "" }) {
		if p := run.armListener; p != nil {
			p.statusOpen = false
		}
		return true
	}
	if ctx.Err() != nil && ss.panel() != "" {
		run.panelStillVisible(s, panel, s.Key != nil)
	}
	return false
}

func (run *Run) panelStillVisible(s *Step, panel string, read bool) {
	if panel == "usage_panel" && read {
		run.end(s, OutcomeUnconfirmed, "Usage was read. The panel was still visible after Escape. Check it in that terminal.")
		return
	}
	run.end(s, OutcomeUnconfirmed, fmt.Sprintf("%s was still visible after Escape. Check it in this terminal before sending another key.", panel))
}

func (run *Run) waitForFrame(ctx context.Context, s *Step, phase string, ready func() bool) bool {
	ss := run.term
	since := ss.frame.Revision
	for !ready() {
		if ctx.Err() != nil {
			run.sessionError(ctx, s, ctx.Err())
			return false
		}
		f, err := ss.t.Wait(ctx, since, waitSlice)
		if err != nil {
			run.sessionError(ctx, s, err)
			return false
		}
		since = f.Revision
		if f.Holding {
			continue
		}
		if !run.classify(s, f, phase) {
			return false
		}
	}
	return true
}

func (run *Run) waitReached(w *Wait) bool {
	ss := run.term
	if w.Gone != "" {
		sc, _ := ss.screens.Get(w.Gone)
		if run.Source == SourceBuiltin && sc.CloseKey != "" {
			return ss.panel() == ""
		}
		return ss.showing != w.Gone
	}
	if run.Source == SourceBuiltin && ss.matchKind("busy") != "" {
		if run.builtin("prompt") && slices.Contains(w.For, "working") {
			return true
		}
		if run.originalNewSession() && run.Inputs["interrupt"] == "yes" && ss.freeWait(w) {
			return true
		}
		if ss.freeWait(w) && !slices.Contains(w.For, "prompt_while_working") {
			return false
		}
	}
	return slices.Contains(w.For, ss.showing)
}

func (ss *session) freeWait(w *Wait) bool {
	for _, name := range w.For {
		sc, _ := ss.screens.Get(name)
		if sc.Kind != "free" {
			return false
		}
	}
	return true
}

// awaitInput waits at the actual typing and Enter boundaries. After
// typing, the same draft must still be proved before Enter.
func (run *Run) awaitInput(ctx context.Context, s *Step, command string, on Names) bool {
	ctx, cancel := ScreenWaitContext(ctx, run.ScreenWaitFailSafe)
	defer cancel()
	if !run.look(ctx, s, "key") {
		return false
	}
	ss := run.term
	if run.armListener != nil {
		if s.Submit != nil && !ss.freshDraft() {
			return true
		}
		return run.checkArmInput(ctx, s, command)
	}
	agent := run.Box.Fields["agent"]
	adapter := agentprofile.BuiltinRecipeAdapter(agent)
	pausable := run.builtin("compact") || run.builtin("quota") || run.builtin("new-session")
	for {
		if s.Submit != nil && !ss.freshDraft() {
			return true // submit reports the exact-draft refusal
		}
		working := ss.matchKind("busy") != ""
		builtinCompact := run.builtin("compact") && command == "/compact"
		if !working && command == "/compact" && ss.conversation != nil && (builtinCompact || s.Submit != nil) {
			evidence, ok := run.conversationEvidence(ctx, s)
			if !ok {
				if s.Submit != nil {
					run.noteUnsent()
					run.result.Outcome = OutcomePartial
				}
				return false
			}
			switch evidence.State {
			case "working":
				working = true
			case "", "idle":
				if !run.look(ctx, s, "key") {
					return false
				}
				working = ss.matchKind("busy") != ""
				ss.conversation.evidence = evidence
				ss.conversation.submit = ss.lastSubmit
			default:
				run.stopForForegroundState(s, evidence.State)
				if s.Submit != nil {
					run.noteUnsent()
					run.result.Outcome = OutcomePartial
				}
				return false
			}
		}
		workingStatus := command == "/status" && adapter == agentprofile.RecipeStatusPanel &&
			(run.builtin("compact") || run.builtin("quota") || (run.originalNewSession() && run.Inputs["interrupt"] == "yes"))
		if working && !pausable && s.Submit != nil && ss.conversation != nil && command == "/compact" {
			run.noteUnsent()
			run.end(s, OutcomePartial, "text=queued enter=not_sent: the agent reports foreground state working")
			return false
		}
		if !pausable || !working || (workingStatus && (s.Submit != nil || slices.Contains(on, ss.showing))) {
			return true
		}
		if run.originalNewSession() && adapter == agentprofile.RecipeHolderExtension && ss.newSession != nil && !ss.newSession.interrupted {
			if !run.interruptPi(ctx, s) {
				return false
			}
			if !run.look(ctx, s, "key") {
				return false
			}
			continue
		}
		interval := waitSlice
		if builtinCompact && ss.conversation != nil && adapter == agentprofile.RecipeNativeWait {
			interval = time.Second // the agent can update native activity without a redraw
		}
		if !run.nextInputFrame(ctx, s, interval) {
			if ctx.Err() != nil && run.result.Outcome == OutcomeUnconfirmed {
				run.inputWaitEnded(s)
			}
			return false
		}
	}
}

func (run *Run) nextInputFrame(ctx context.Context, s *Step, interval time.Duration) bool {
	ss := run.term
	revision := ss.frame.Revision
	for {
		if ctx.Err() != nil {
			run.sessionError(ctx, s, ctx.Err())
			return false
		}
		f, err := ss.t.Wait(ctx, revision, interval)
		if err != nil {
			run.sessionError(ctx, s, err)
			return false
		}
		if !f.Holding {
			return run.observe(ctx, s, f, "key")
		}
		revision = f.Revision
	}
}

func (run *Run) inputWaitEnded(s *Step) {
	ss := run.term
	switch {
	case ss.newSession != nil && ss.newSession.interrupted && ss.newSession.switchSubmit == nil:
		run.end(s, OutcomeUnconfirmed, "Escape was sent in the original Pi conversation. /new was not submitted. Inspect that composer before continuing.")
	case ss.draft != nil:
		run.noteUnsent()
		run.end(s, OutcomePartial, "Text was queued. Enter was withheld. Inspect that draft in the same composer.")
		run.setBusyStatusDraftRemedy()
	default:
		run.end(s, OutcomeUnconfirmed, fmt.Sprintf("%s was still working. No text was typed for this step. Check that conversation before starting another run.", run.Box.Fields["agent"]))
	}
}

func (run *Run) reportStoppedWait(s *Step) {
	ss, w := run.term, s.Wait
	if w.Gone != "" && ss.panel() != "" {
		run.panelStillVisible(s, w.Gone, w.Gone == "usage_panel")
		return
	}
	if run.builtin("quota") && ss.lastSubmit != nil && ss.lastSubmit.command == "/usage" && slices.Contains(w.For, "usage_panel") {
		run.result.Reason += ". /usage was submitted. Usage was not observed. Inspect the result in that terminal."
		return
	}
	if run.builtin("prompt") && run.vars["observed"] == "submitted" {
		run.result.Reason += ". Your prompt was submitted. The recipe did not observe " + w.For[0] + ". Check for its reply in that conversation."
		return
	}
	if p := run.armListener; p != nil && (p.submitted || isStatusWait(w)) {
		run.armListenerUnconfirmed(s)
		return
	}
	if isStatusWait(w) && ss.lastSubmit != nil && ss.lastSubmit.command == "/status" {
		run.result.Reason += ". " + run.statusReadPhase()
		return
	}
	if run.builtin("new-session") && !run.originalNewSession() && ss.matchKind("busy") != "" && ss.freeWait(w) {
		run.result.Reason += ". The replacement is working. Leave it running and check airc status space there."
		return
	}
	if (run.builtin("compact") || run.builtin("quota")) && ss.matchKind("busy") != "" && ss.freeWait(w) {
		run.result.Reason += ". " + run.Box.Fields["agent"] + " was still working. No text was typed for the next step. Check that conversation before starting another run."
		return
	}
	expected := strings.Join(w.For, " or ")
	if w.Gone != "" {
		expected = w.Gone + " to disappear"
	}
	run.result.Reason += ". The wait ended before observing " + expected + "."
	if ss.showing == "" {
		run.result.Reason += " The current screen was unrecognized."
	}
	if ss.lastSubmit != nil {
		run.result.Reason += " Enter was accepted for the preceding submission."
	}
	run.result.Remedy = "Inspect the current terminal at this step."
}
