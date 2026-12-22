package recipe

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/leogr/yoloctl/internal/agentprofile"
)

// ConversationEvidence names the running holder's foreground conversation
// and its latest native compaction completion, when reported.
type ConversationEvidence struct {
	ID          string
	CompactedAt time.Time
	// OpenCode proves the foreground directory and a correlated successful
	// manual compaction. Automatic or unpaired events leave the start zero.
	Directory              string
	ManualCompactStartedAt time.Time
	// ReadAt comes from the same clock as the native event. It rules out
	// an earlier completion whose report arrives after the baseline read.
	ReadAt time.Time
	// State is used when the composer can remain editable during a turn.
	// An empty State means this adapter relies on its screen for idleness.
	State string
}

type conversationCapture struct {
	evidence ConversationEvidence
	submit   *submission
}

func (run *Run) conversationEvidence(ctx context.Context, s *Step) (ConversationEvidence, bool) {
	current, err := run.Box.Conversation(ctx)
	if err != nil {
		run.end(s, OutcomeUnconfirmed, "could not check the foreground conversation: "+err.Error())
		run.inspectCompaction()
		return ConversationEvidence{}, false
	}
	if current.ID == "" {
		run.end(s, OutcomeUnconfirmed, "the agent did not report its foreground conversation")
		run.inspectCompaction()
		return ConversationEvidence{}, false
	}
	routed := agentprofile.BuiltinRecipeAdapter(run.Box.Fields["adapter"]) == agentprofile.RecipeRoutedRoot
	if routed && current.Directory == "" {
		run.end(s, OutcomeUnconfirmed, "the agent did not report its foreground conversation")
		run.inspectCompaction()
		return ConversationEvidence{}, false
	}
	if captured := run.term.conversation; captured != nil && (current.ID != captured.evidence.ID ||
		routed && current.Directory != captured.evidence.Directory) {
		run.end(s, OutcomeUnconfirmed, "the foreground conversation changed during the recipe")
		run.inspectCompaction()
		return ConversationEvidence{}, false
	}
	return current, true
}

// ForegroundDecision names the prompt that owns an explicit native wait.
func ForegroundDecision(state string) string {
	switch state {
	case "waiting_permission", "waiting_input", "waiting_dialog":
		return strings.TrimPrefix(state, "waiting_")
	default:
		return ""
	}
}

func (run *Run) stopForForegroundState(s *Step, state string) {
	if decision := ForegroundDecision(state); decision != "" {
		run.end(s, OutcomeNeedsHuman, fmt.Sprintf("%s reports %s. Have its owner resolve the %s prompt in this conversation.", run.Box.Fields["agent"], state, decision))
		return
	}
	run.end(s, OutcomeUnconfirmed, "Could not confirm the foreground is idle or working.")
	run.result.Remedy = run.sessionInspection()
}

func (run *Run) inspectCompaction() {
	if run.builtin("compact") {
		if last := run.term.lastSubmit; last != nil && last.command == "/compact" {
			run.result.Reason += ". /compact was submitted."
		}
		run.result.Remedy = run.sessionInspection()
	}
}

func confirmedCompaction(adapter agentprofile.RecipeAdapter, before, current ConversationEvidence) bool {
	if !current.CompactedAt.After(before.CompactedAt) || !current.CompactedAt.After(before.ReadAt) {
		return false
	}
	if adapter == agentprofile.RecipeRoutedRoot {
		return current.ManualCompactStartedAt.After(before.ReadAt) &&
			!current.CompactedAt.Before(current.ManualCompactStartedAt)
	}
	return true
}

func (run *Run) readConversation(ctx context.Context, s *Step) {
	if run.Box.Conversation == nil {
		run.end(s, OutcomeUnsupported, "the running agent has no conversation evidence for this recipe")
		return
	}
	ctx, cancel := ScreenWaitContext(ctx, run.ScreenWaitFailSafe)
	defer cancel()
	if !run.look(ctx, s, "wait") {
		return
	}
	ss := run.term
	mode := s.Read.Conversation
	captured := ss.conversation
	if mode != "capture" && captured == nil {
		run.end(s, OutcomeInvalid, "read conversation needs a capture first")
		return
	}
	if mode == "compacted" && (ss.lastSubmit == nil || ss.lastSubmit == captured.submit || ss.lastSubmit.command != "/compact") {
		run.end(s, OutcomeInvalid, "compaction evidence requires one submitted /compact after capture")
		return
	}

	since := ss.frame.Revision
	for {
		current, ok := run.conversationEvidence(ctx, s)
		if !ok {
			return
		}
		idle := current.State == "" || current.State == "idle"
		if !idle && current.State != "working" {
			if run.builtin("compact") {
				run.stopForForegroundState(s, current.State)
				if ss.lastSubmit != nil && ss.lastSubmit.command == "/compact" {
					run.result.Reason += " /compact was submitted."
				}
				return
			}
			outcome := OutcomeUnconfirmed
			if ForegroundDecision(current.State) != "" {
				outcome = OutcomeNeedsHuman
			}
			run.end(s, outcome, "the agent reports foreground state "+current.State)
			return
		}
		if mode == "capture" && idle {
			ss.conversation = &conversationCapture{evidence: current, submit: ss.lastSubmit}
			return
		}
		if idle && mode == "unchanged" {
			return
		}
		if idle && mode == "compacted" && confirmedCompaction(
			agentprofile.BuiltinRecipeAdapter(run.Box.Fields["adapter"]), captured.evidence, current) {
			return
		}
		if nb := s.Read.NewBlock; nb != nil {
			lines, ok, err := ss.submittedReply(*nb)
			if err != nil {
				run.end(s, OutcomeInvalid, err.Error())
				return
			}
			if ok {
				run.setScreenFields(s, lines)
				return
			}
		}

		// Native evidence can arrive without a redraw. Recheck after each
		// frame or short poll, under the caller's single wait deadline.
		frame, err := ss.t.Wait(ctx, since, time.Second)
		for err == nil && frame.Holding {
			frame, err = ss.t.Wait(ctx, frame.Revision, time.Second)
		}
		if err != nil {
			if ctx.Err() != nil {
				run.end(s, OutcomeUnconfirmed, "the foreground did not reach the requested state")
				run.inspectCompaction()
				return
			}
			run.sessionError(ctx, s, err)
			return
		}
		if !run.observe(ctx, s, frame, "wait") {
			return
		}
		since = ss.frame.Revision
	}
}
