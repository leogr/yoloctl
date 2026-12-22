package recipe

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// statusAgent is a Codex session that takes /status and Enter as one
// input: after it, the session shows after, one frame per wait.
type statusAgent struct {
	*fakeAgent
	after   []Frame
	err     error
	submits int
	// sent runs once the input is accepted (a caller stopping, say).
	sent func()
}

func (a *statusAgent) SubmitStatus(context.Context) error {
	a.submits++
	a.events = append(a.events, "status+enter")
	if a.err != nil {
		return a.err
	}
	a.queue = append(a.queue, a.after...)
	if a.sent != nil {
		a.sent()
	}
	return nil
}

// withPeer is f after another viewer's input.
func withPeer(f Frame) Frame {
	f.PeerRevision++
	return f
}

// The built-in quota on Codex sends /status and Enter in one input and
// reads the new reply on any redraw order the holder can show after the
// receipt: the unchanged prompt, a beginning of the echo, the whole echo
// or none of it.
func TestQuotaOneInputRedraws(t *testing.T) {
	frames := recorded(t, "codex-status.jsonl")
	reply := frames[1]
	start := withoutReply(reply)
	partial, echo := typedOn(start, "/sta"), typedOn(start, "/status")
	question := reply
	question.Lines = slices.Clone(reply.Lines)
	question.Lines[36] = "  Allow command? (y/n)"
	for _, tc := range []struct {
		name    string
		after   []Frame
		outcome string
		reason  string
	}{
		{"receipt, unchanged prompt, partial, echo, reply", []Frame{start, partial, echo, reply}, OutcomeOK, ""},
		{"partial echo, then the reply", []Frame{start, partial, reply}, OutcomeOK, ""},
		{"reply with no echo", []Frame{start, reply}, OutcomeOK, ""},
		{"echo kept until the reply", []Frame{echo, reply}, OutcomeOK, ""},
		{"partial echo gone, then drawn again", []Frame{partial, start, partial}, OutcomeNeedsHuman,
			"The composer contains a draft this run cannot claim. Let its owner finish it."},
		{"peer typing after acceptance", []Frame{withPeer(start), withPeer(reply)}, OutcomeNeedsHuman,
			"Another viewer sent input to this session. Hand control back to that viewer."},
		{"peer typing during the partial echo", []Frame{partial, withPeer(partial)}, OutcomeNeedsHuman,
			"The composer contains a draft this run cannot claim. Let its owner finish it."},
		{"question after acceptance", []Frame{question}, OutcomeNeedsHuman,
			"codex is showing a dialog or picker. Have its owner resolve that screen."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := &statusAgent{fakeAgent: newFakeAgent(t, start), after: tc.after}
			res := runQuota(t, "codex", a)
			if res.Outcome != tc.outcome || (tc.reason != "" && res.Reason != tc.reason) ||
				a.submits != 1 || !slices.Equal(a.events, []string{"status+enter"}) || !slices.Equal(res.Sent, []string{"text", "enter"}) {
				t.Fatalf("result %+v, sent %q", res, a.events)
			}
			if tc.outcome == OutcomeOK && (res.Outputs["week_used"] != "81" || res.Outputs["read_from"] != "new_reply") {
				t.Fatalf("outputs %+v", res.Outputs)
			}
			if tc.outcome != OutcomeOK && res.Outputs["week_used"] != Unavailable {
				t.Fatalf("outputs %+v", res.Outputs)
			}
		})
	}
}

// A clipped status card counts only once no beginning of the echo shows:
// it may come with no echo, never beside one still being drawn.
func TestQuotaOneInputClippedReply(t *testing.T) {
	frames := recorded(t, "codex-status-clipped.jsonl")
	prompt, reply := frames[0], frames[1]
	drawing := reply
	drawing.Lines = slices.Clone(reply.Lines)
	partial := typedOn(prompt, "/st")
	drawing.Lines[partial.CursorRow] = partial.Lines[partial.CursorRow]
	drawing.CursorCol = partial.CursorCol
	for _, tc := range []struct {
		name    string
		after   []Frame
		outcome string
	}{
		{"no echo", []Frame{prompt, reply}, OutcomeOK},
		{"beside a partial echo", []Frame{drawing}, OutcomeUnconfirmed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := &statusAgent{fakeAgent: newFakeAgent(t, prompt), after: tc.after}
			res := runQuota(t, "codex", a)
			if res.Outcome != tc.outcome || a.submits != 1 {
				t.Fatalf("result %+v, sent %q", res, a.events)
			}
			if tc.outcome == OutcomeOK && res.Outputs["week_used"] != "12" {
				t.Fatalf("outputs %+v", res.Outputs)
			}
		})
	}
}

// Before the input, every stop sends nothing; a refusal sends neither part,
// and a lost acknowledgement leaves the whole input unknown, never resent
// and never reported as text without Enter.
func TestQuotaOneInputStops(t *testing.T) {
	frames := recorded(t, "codex-status.jsonl")
	start := withoutReply(frames[1])
	draft := typedOn(start, "/status")
	question := start
	question.Lines = slices.Clone(start.Lines)
	question.Lines[36] = "  Allow command? (y/n)"
	narrow := start
	narrow.Cols = 9 // "› /status" would reach the last column
	for _, tc := range []struct {
		name, outcome, reason string
		entry                 Frame
		peerAtInput           bool
		err                   error
		sent                  []string
		submits               int
	}{
		{name: "existing /status draft", entry: draft, outcome: OutcomeNeedsHuman,
			reason: "The composer contains a draft this run cannot claim. Let its owner finish it."},
		{name: "peer input before the send", entry: start, peerAtInput: true, outcome: OutcomeNeedsHuman,
			reason: "Another viewer sent input to this session. Hand control back to that viewer."},
		{name: "question", entry: question, outcome: OutcomeNeedsHuman,
			reason: "codex is showing a dialog or picker. Have its owner resolve that screen."},
		{name: "too narrow", entry: narrow, outcome: OutcomeNeedsHuman,
			reason: "the text would wrap on the prompt; this run cannot check it, so nothing was typed"},
		{name: "refused before sending", entry: start, err: errors.New("session ended"), submits: 1,
			outcome: OutcomeUnsupported, reason: "/status and Enter was not sent: session ended"},
		{name: "lost acknowledgement", entry: start, err: fmt.Errorf("%w: the attachment ended", ErrInputUnknown), submits: 1,
			outcome: OutcomeDeliveryUnknown, reason: "/status and Enter may have reached the box; nothing is sent again",
			sent: []string{"/status and Enter (unknown)"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := &statusAgent{fakeAgent: newFakeAgent(t, tc.entry), err: tc.err}
			looks := 0
			if tc.peerAtInput {
				a.beforeLook = func(f *fakeAgent) {
					if looks++; looks == 2 { // the input's own look, after the wait's
						f.set(withPeer(f.frame))
					}
				}
			}
			res := runQuota(t, "codex", a)
			if res.Outcome != tc.outcome || res.Reason != tc.reason || a.submits != tc.submits ||
				!slices.Equal(res.Sent, tc.sent) || slices.ContainsFunc(res.Sent, func(s string) bool { return strings.Contains(s, "enter not sent") }) {
				t.Fatalf("result %+v, sent %q", res, a.events)
			}
		})
	}
}

// A caller that stops right after the input was queued ends the reply wait
// with one complete input and nothing more: no replay, no cleanup key.
func TestQuotaOneInputCanceledAfterQueueing(t *testing.T) {
	frames := recorded(t, "codex-status.jsonl")
	start := withoutReply(frames[1])
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		a := &statusAgent{fakeAgent: newFakeAgent(t, start), after: []Frame{start}, sent: cancel}
		res := newQuotaRun(t, "codex", a).Execute(ctx)
		if res.Outcome != OutcomeUnconfirmed || res.Reason != "the caller stopped the run" ||
			a.submits != 1 || !slices.Equal(a.events, []string{"status+enter"}) || !slices.Equal(res.Sent, []string{"text", "enter"}) {
			t.Fatalf("result %+v, sent %q", res, a.events)
		}
	})
}

// The status panel alone is never a quota result: it is closed once as
// usual, and the run waits for a fresh usage block.
func TestQuotaOneInputStatusPanelAlone(t *testing.T) {
	frames := recorded(t, "codex-status.jsonl")
	start := withoutReply(frames[1])
	panel := start
	panel.Lines = slices.Clone(start.Lines)
	copy(panel.Lines[20:], []string{
		"  >_ Session status   v0.178.0",
		"  Overview  Configuration  Session",
		"  Model: gpt",
		"  ←/→ tabs  esc close",
	})
	a := &statusAgent{fakeAgent: newFakeAgent(t, start), after: []Frame{panel}}
	res := runQuota(t, "codex", a)
	if res.Outcome != OutcomeUnconfirmed || res.Outputs["week_used"] != Unavailable || a.submits != 1 ||
		!slices.Equal(a.events, []string{"status+enter", "key escape"}) {
		t.Fatalf("result %+v, sent %q", res, a.events)
	}
}

// A copy of quota keeps the YAML pair and the ordinary typed-echo checks:
// text, its exact echo, then Enter.
func TestQuotaCopyTypesAndSubmitsApart(t *testing.T) {
	frames := recorded(t, "codex-status.jsonl")
	typed, reply := frames[0], frames[1]
	f := newFakeAgent(t, withoutReply(reply))
	f.onText = func(*fakeAgent, string) []Frame { return []Frame{typed} }
	a := &statusAgent{fakeAgent: f}
	run := newQuotaRun(t, "codex", &scripted{fakeAgent: a.fakeAgent, after: map[string]Frame{"enter": reply}})
	run.Source = SourceCustom
	if res := execute(t, run, 3*time.Second); res.Outcome != OutcomeOK || !slices.Equal(f.events, []string{"text /status", "key enter"}) {
		t.Fatalf("result %+v, sent %q", res, f.events)
	}
}
