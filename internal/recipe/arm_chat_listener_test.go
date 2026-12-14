package recipe

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func agyArmingFrame(prompt string, extra ...string) Frame {
	lines := []string{
		"  Antigravity CLI 1.5.29",
		"────────────────────────────────────────",
		prompt,
		"────────────────────────────────────────",
		"? for shortcuts                        Gemini 3.8 Flash · low",
	}
	lines = append(lines, extra...)
	return Frame{
		Revision: 1, Lines: lines, Rows: len(lines), Cols: 80, CursorRow: 2, CursorCol: max(2, len(prompt)),
	}
}

func TestArmChatListenerChecksLiveStatusBeforeTypingOnce(t *testing.T) {
	r := builtinRecipe(t, "arm-chat-listener")
	in, err := r.ResolveInputs(map[string]string{"client": "space"})
	if err != nil {
		t.Fatal(err)
	}
	const live = "connected; writer(account); epoch=fixture; unread=0\n"
	const absent = "waiter: none\ndelivery consumer: none\n"
	partial := agyArmingFrame(">")
	partial.Truncated = true
	for _, tc := range []struct {
		name      string
		result    ExecResult
		frame     Frame
		want      string
		wantEnter bool
		peer      bool
	}{
		{"explicit absence", ExecResult{Stdout: []byte(live + absent)}, agyArmingFrame(">"), OutcomeOK, true, false},
		{"already connected waiter", ExecResult{Stdout: []byte(live + "waiter: armed wake=mentions since=then deadline=later\ndelivery consumer: none\n")}, agyArmingFrame(">"), OutcomeNeedsHuman, false, false},
		{"registered with matching wake", ExecResult{Stdout: []byte(live + "waiter: none\ndelivery consumer: wait pid=42 since=then last_request=now wake=mentions\n")}, agyArmingFrame(">"), OutcomeNeedsHuman, false, false},
		{"registered with a different wake", ExecResult{Stdout: []byte(live + "waiter: none\ndelivery consumer: subscribe pid=42 since=then last_request=now wake=all\n")}, agyArmingFrame(">"), OutcomeNeedsHuman, false, false},
		{"missing status field", ExecResult{Stdout: []byte(live + "waiter: none\n")}, agyArmingFrame(">"), OutcomeNeedsHuman, false, false},
		{"snapshot says stopped with exit zero", ExecResult{Stdout: []byte("stopped; writer(account); epoch=fixture; unread=0\n" + absent)}, agyArmingFrame(">"), OutcomeNeedsHuman, false, false},
		{"status fails", ExecResult{Exit: 1, Stderr: []byte("fixture read error\n")}, agyArmingFrame(">"), OutcomeNeedsHuman, false, false},
		{"filled prompt", ExecResult{Stdout: []byte(live + absent)}, agyArmingFrame("> existing text"), OutcomeNeedsHuman, false, false},
		{"requires sign-in", ExecResult{Stdout: []byte(live + absent)}, agyArmingFrame(">", "Sign in to Antigravity"), OutcomeNeedsHuman, false, false},
		{"generating", ExecResult{Stdout: []byte(live + absent)}, agyArmingFrame(">", "Generating..."), "busy", false, false},
		{"cancel hint", ExecResult{Stdout: []byte(live + absent)}, agyArmingFrame(">", "esc to interrupt"), "busy", false, false},
		{"partial prompt", ExecResult{Stdout: []byte(live + absent)}, partial, OutcomeUnconfirmed, false, false},
		{"peer input before type", ExecResult{Stdout: []byte(live + absent)}, agyArmingFrame(">"), OutcomeNeedsHuman, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := &fakeExec{results: []ExecResult{tc.result, tc.result}}
			term := newFakeAgent(t, tc.frame)
			if tc.peer {
				looks := 0
				term.beforeLook = func(f *fakeAgent) {
					looks++
					if looks > 1 {
						f.frame.PeerRevision++
					}
				}
			}
			term.onText = func(f *fakeAgent, text string) []Frame {
				frame := f.frame
				frame.Lines = slices.Clone(frame.Lines)
				frame.Lines[frame.CursorRow] = "> " + text
				frame.CursorCol = len(frame.Lines[frame.CursorRow])
				return []Frame{frame}
			}
			run := &Run{
				Recipe: r, Name: "arm-chat-listener", Inputs: in,
				Box: Box{Fields: map[string]string{"agent": "agy", "name": "writer"}, Exec: fx.run, Terminal: term},
			}
			if tc.frame.Truncated {
				run.ScreenWaitFailSafe = 30 * time.Millisecond
			}
			got := run.Execute(t.Context())
			for _, call := range fx.calls {
				if !slices.Equal(call, []string{"airc", "status", "--", "space"}) {
					t.Fatalf("status invocation: %v", fx.calls)
				}
			}
			if len(fx.calls) == 0 || tc.wantEnter && len(fx.calls) != 2 {
				t.Fatalf("status invocation: %v", fx.calls)
			}
			if got.Outcome != tc.want {
				t.Fatalf("result: %+v", got)
			}
			if tc.wantEnter {
				if !slices.Equal(term.events, []string{"text Daemon task: airc wait space --deliver --wake mentions", "key enter"}) ||
					got.Outputs["observed"] != "submitted" {
					t.Fatalf("outcome and keys: %+v, %v", got, term.events)
				}
			} else if len(term.events) != 0 {
				t.Fatalf("unqualified state received input: %v", term.events)
			}
		})
	}
}

func TestArmChatListenerRechecksStatusAfterPromptWait(t *testing.T) {
	r := builtinRecipe(t, "arm-chat-listener")
	in, err := r.ResolveInputs(map[string]string{"client": "space"})
	if err != nil {
		t.Fatal(err)
	}
	const live = "connected; writer(account); epoch=fixture; unread=0\nwaiter: none\n"
	fx := &fakeExec{results: []ExecResult{
		{Stdout: []byte(live + "delivery consumer: none\n")},
		{Stdout: []byte(live + "delivery consumer: wait pid=42 since=then last_request=now wake=mentions\n")},
	}}
	term := newFakeAgent(t, agyArmingFrame(">"))
	term.onText = func(f *fakeAgent, text string) []Frame {
		frame := f.frame
		frame.Lines = slices.Clone(frame.Lines)
		frame.Lines[frame.CursorRow] = "> " + text
		frame.CursorCol = len(frame.Lines[frame.CursorRow])
		return []Frame{frame}
	}
	run := &Run{
		Recipe: r, Name: "arm-chat-listener", Inputs: in,
		Box: Box{Fields: map[string]string{"agent": "agy", "name": "writer", "space": "dev"}, Exec: fx.run, Terminal: term},
	}
	got := run.Execute(t.Context())
	if got.Outcome != OutcomeNeedsHuman || len(fx.calls) != 2 || len(term.events) != 0 ||
		!strings.Contains(got.PublicStopReason(), "yoloctl recipe run new-session writer --space dev --input wake=mentions") {
		t.Fatalf("changed registration: result=%+v calls=%v terminal=%v", got, fx.calls, term.events)
	}
}

func TestArmChatListenerNamesTheClientAndObservedStatus(t *testing.T) {
	const ready = "connected; writer(account); epoch=fixture; unread=0\nwaiter: none\n"
	for _, tt := range []struct {
		name, reason string
		status       ExecResult
	}{
		{"command failed", "Could not read review's connection", ExecResult{Exit: 1}},
		{"header unknown", "Could not read review's connection", ExecResult{Stdout: []byte("unknown; fixture\n")}},
		{"occupied", "review already has a listener", ExecResult{Stdout: []byte(ready + "delivery consumer: wait pid=42 since=then last_request=now wake=mentions\n")}},
	} {
		for _, late := range []bool{false, true} {
			name := tt.name
			results := []ExecResult{tt.status}
			if late {
				name += " after the first read"
				results = append([]ExecResult{{Stdout: []byte(ready + "delivery consumer: none\n")}}, results...)
			}
			t.Run(name, func(t *testing.T) {
				exec := &fakeExec{results: results}
				term := newFakeAgent(t, agyArmingFrame(">"))
				run := Run{Recipe: builtinRecipe(t, "arm-chat-listener"), Name: "arm-chat-listener", Source: SourceBuiltin,
					Inputs: map[string]string{"client": "review", "wake": "mentions"},
					Box:    Box{Fields: map[string]string{"agent": "agy", "name": "worker"}, Exec: exec.run, Terminal: term}}
				res := run.Execute(t.Context())
				if res.Outcome != OutcomeNeedsHuman || !strings.Contains(res.Reason, tt.reason) ||
					!strings.Contains(res.Reason, "Inspect airc status review in worker.") ||
					len(term.events) != 0 || len(exec.calls) != len(results) || res.PublicStopReason() != "" {
					t.Fatalf("outcome = %+v, status reads = %v, inputs = %v", res, exec.calls, term.events)
				}
			})
		}
	}
}

func TestArmChatListenerPublicRemedyUsesValidatedNames(t *testing.T) {
	const hint = "yoloctl recipe run new-session writer --space dev --input wake="
	for _, tc := range []struct {
		name, box, space, client, wake string
		wantAdvice                     bool
	}{
		{"managed client", "writer", "dev", "space", "mentions", true},
		{"managed client role default", "writer", "dev", "space", "messages", true},
		{"managed client explicit all", "writer", "dev", "space", "all", true},
		{"other client", "writer", "dev", "other", "mentions", false},
		{"invalid box", "writer --force", "dev", "space", "mentions", false},
		{"invalid space", "writer", "other/dev", "space", "mentions", false},
		{"invalid wake", "writer", "dev", "space", "mentions --help", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := &Run{
				Inputs: map[string]string{"client": tc.client, "wake": tc.wake},
				Box:    Box{Fields: map[string]string{"name": tc.box, "space": tc.space, "agent": "agy"}},
				vars:   map[string]string{"private": "private screen text"},
			}
			run.stopAt(nil, Stop{Outcome: OutcomeNeedsHuman, Reason: "${private}", Remedy: newSessionAgyListenerRemedy})
			got := run.result.PublicStopReason()
			if strings.Contains(got, "private screen text") || strings.Contains(got, hint+tc.wake) != tc.wantAdvice {
				t.Fatalf("public receipt: %q", got)
			}
			if !tc.wantAdvice && got != "" {
				t.Fatalf("unexpected public advice: %q", got)
			}
		})
	}
}
