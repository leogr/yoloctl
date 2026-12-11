package recipe

import (
	"context"
	"time"
)

// ConversationEvidence names the running holder's foreground conversation
// and its latest native compaction completion, when reported.
type ConversationEvidence struct {
	ID          string
	CompactedAt time.Time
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
		return ConversationEvidence{}, false
	}
	if current.ID == "" {
		run.end(s, OutcomeUnconfirmed, "the agent did not report its foreground conversation")
		return ConversationEvidence{}, false
	}
	if captured := run.term.conversation; captured != nil && current.ID != captured.evidence.ID {
		run.end(s, OutcomeUnconfirmed, "the foreground conversation changed during the recipe")
		return ConversationEvidence{}, false
	}
	return current, true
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
			outcome := OutcomeUnconfirmed
			if current.State == "waiting_permission" || current.State == "waiting_input" || current.State == "waiting_dialog" {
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
		if idle && mode == "compacted" && current.CompactedAt.After(captured.evidence.CompactedAt) &&
			current.CompactedAt.After(captured.evidence.ReadAt) {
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
				return
			}
			run.sessionError(ctx, s, err)
			return
		}
		since = frame.Revision
		if !run.observe(s, frame, "wait") {
			return
		}
	}
}
