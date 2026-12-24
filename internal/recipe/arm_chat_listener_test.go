package recipe

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

func agyArmingFrame(prompt string, extra ...string) Frame {
	lines := []string{
		"  Antigravity CLI 1.5.31",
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

// A status sample may change after a wait that returns the very same frame.
type listenerTestTerminal struct {
	*scripted
	ticks int
	slow  bool // a wait takes its whole interval
}

func (term *listenerTestTerminal) Key(ctx context.Context, name string) error {
	if term.keyErr[name] != nil {
		return term.fakeAgent.Key(ctx, name)
	}
	return term.scripted.Key(ctx, name)
}

func (term *listenerTestTerminal) Wait(ctx context.Context, since uint64, interval time.Duration) (Frame, error) {
	if len(term.queue) != 0 || term.frame.Revision > since || interval != time.Second {
		return term.fakeAgent.Wait(ctx, since, interval)
	}
	term.ticks++
	if term.slow {
		select {
		case <-ctx.Done():
		case <-time.After(interval):
		}
	}
	return term.frame, ctx.Err()
}

func newListenerTestTerminal(t *testing.T, frame Frame) *listenerTestTerminal {
	t.Helper()
	f := newFakeAgent(t, frame)
	f.onText = func(f *fakeAgent, text string) []Frame { return []Frame{typedOn(f.frame, text)} }
	return &listenerTestTerminal{scripted: &scripted{fakeAgent: f, after: map[string]Frame{"enter": frame}}}
}

func listenerTestRun(t *testing.T, agent, client, wake string, term Terminal, read func(context.Context, string) (NewSessionEvidence, error)) Result {
	t.Helper()
	run := listenerTestRecipe(t, agent, client, wake, term, read)
	return execute(t, &run, 250*time.Millisecond)
}

func listenerTestRecipe(t *testing.T, agent, client, wake string, term Terminal, read func(context.Context, string) (NewSessionEvidence, error)) Run {
	t.Helper()
	r := builtinRecipe(t, "arm-chat-listener")
	in, err := r.ResolveInputs(map[string]string{"client": client, "wake": wake})
	if err != nil {
		t.Fatal(err)
	}
	return Run{Recipe: r, Name: "arm-chat-listener", Source: SourceBuiltin, Inputs: in,
		Box: Box{Fields: map[string]string{"name": "writer", "space": "dev", "agent": agent, "adapter": agent}, Terminal: term, NewSession: read}}
}

func listenerTestEvidence(kind string, at time.Time) NewSessionEvidence {
	return NewSessionEvidence{
		Enrollment: "enrolled", Kind: kind, Wake: "mentions", StatusRead: true, Connected: true, ReadAt: at,
		Foreground: NewSessionForeground{ID: "original"}, ForegroundState: "idle",
	}
}

func bindTestConsumer(e *NewSessionEvidence, wake string, since time.Time) {
	e.Consumer = NewSessionConsumer{Kind: e.Kind, PID: 29, Since: since, Wake: wake}
	e.Binding = NewSessionBinding{Foreground: e.Foreground, PID: e.Consumer.PID, Since: since}
}

func TestArmChatListenerAgyChecksStatusAtBothInputBoundaries(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		name, client, wake, outcome, reason string
		frame                               func() Frame
		edit                                func(e *NewSessionEvidence, read int)
		keys                                int
		uncertain, peer                     bool
	}{
		{name: "free home then delayed binding", keys: 2, outcome: OutcomeOK, edit: func(e *NewSessionEvidence, read int) {
			if read <= 3 {
				e.Foreground, e.Home = NewSessionForeground{}, true
			}
		}},
		{name: "other client with all", client: "review", wake: "all", keys: 2, outcome: OutcomeOK, edit: func(e *NewSessionEvidence, _ int) {
			e.Binding = NewSessionBinding{}
		}},
		{name: "pending", outcome: OutcomeNeedsHuman, reason: "Delivery is pending.", edit: func(e *NewSessionEvidence, _ int) { e.Pending = true }},
		{name: "other client pending", client: "review", outcome: OutcomeNeedsHuman, reason: "A delivery is pending.", edit: func(e *NewSessionEvidence, _ int) { e.Pending = true }},
		{name: "waiter", outcome: OutcomeNeedsHuman, reason: "This client already has a listener.", edit: func(e *NewSessionEvidence, _ int) { e.Waiter = true }},
		{name: "unknown waiter", outcome: OutcomeNeedsHuman, reason: "Could not read space's", edit: func(e *NewSessionEvidence, _ int) { e.Waiter, e.WaiterUnknown = true, true }},
		{name: "unreadable", outcome: OutcomeNeedsHuman, reason: "Could not read space's", edit: func(e *NewSessionEvidence, _ int) { e.StatusRead = false }},
		{name: "stopped", outcome: OutcomeNeedsHuman, reason: "yoloctl chat connect writer --client space --space dev.", edit: func(e *NewSessionEvidence, _ int) { e.Connected, e.Stopped = false, true }},
		{name: "unbound", outcome: OutcomeNeedsHuman, reason: "No matching bound enrollment", edit: func(e *NewSessionEvidence, _ int) { e.Enrollment = "" }},
		{name: "preexisting wait with matching argv", outcome: OutcomeNeedsHuman, reason: "This client already has a listener.", edit: func(e *NewSessionEvidence, _ int) {
			bindTestConsumer(e, "mentions", now.Add(-time.Hour))
		}},
		{name: "registration before typing", outcome: OutcomeNeedsHuman, reason: "This client already has a listener.", edit: func(e *NewSessionEvidence, read int) {
			if read == 2 {
				bindTestConsumer(e, "mentions", now)
			}
		}},
		{name: "registration before Enter", keys: 1, outcome: OutcomePartial, reason: "A listener registered before Enter.", edit: func(e *NewSessionEvidence, read int) {
			if read == 3 {
				bindTestConsumer(e, "mentions", now)
			}
		}},
		{name: "native work before typing", outcome: OutcomeBusy, reason: "The agent is working.", edit: func(e *NewSessionEvidence, _ int) { e.ForegroundState = "working" }},
		{name: "native work before Enter", keys: 1, outcome: OutcomePartial, reason: "The agent is working.", edit: func(e *NewSessionEvidence, read int) {
			if read == 3 {
				e.ForegroundState = "working"
			}
		}},
		{name: "native permission before typing", outcome: OutcomeNeedsHuman, reason: "resolve the permission prompt", edit: func(e *NewSessionEvidence, _ int) { e.ForegroundState = "waiting_permission" }},
		{name: "native permission before Enter", keys: 1, outcome: OutcomePartial, reason: "resolve the permission prompt", edit: func(e *NewSessionEvidence, read int) {
			if read == 3 {
				e.ForegroundState = "waiting_permission"
			}
		}},
		{name: "foreground changes", keys: 1, outcome: OutcomePartial, reason: armTargetChanged, edit: func(e *NewSessionEvidence, read int) {
			if read == 3 {
				e.Foreground.ID = "different"
			}
		}},
		{name: "enrollment changes", keys: 1, outcome: OutcomePartial, reason: armTargetChanged, edit: func(e *NewSessionEvidence, read int) {
			if read == 3 {
				e.Enrollment = "changed"
			}
		}},
		{name: "screen busy", outcome: OutcomeBusy, reason: "The agent is working.", frame: func() Frame { return agyArmingFrame(">", "Generating...") }},
		{name: "screen interrupt hint", outcome: OutcomeBusy, reason: "The agent is working.", frame: func() Frame { return agyArmingFrame(">", "esc to interrupt") }},
		{name: "trust", outcome: OutcomeNeedsHuman, frame: func() Frame { return agyArmingFrame(">", "Do you trust the contents of this workspace?") }},
		{name: "draft", outcome: OutcomeNeedsHuman, frame: func() Frame { return agyArmingFrame("> user text") }},
		{name: "clipped text", outcome: OutcomeNeedsHuman, reason: "would wrap", frame: func() Frame {
			f := agyArmingFrame(">")
			f.Cols = 40
			return f
		}},
		{name: "wrong mode after submission", keys: 2, outcome: OutcomeNeedsHuman, reason: "The listener already uses all.", edit: func(e *NewSessionEvidence, read int) {
			if read > 3 && e.Consumer.valid() {
				e.Consumer.Wake = "all"
			}
		}},
		{name: "peer change during the Enter recheck", keys: 1, outcome: OutcomeNeedsHuman, reason: "The composer contains a draft this run cannot claim.", peer: true},
		{name: "unknown Enter", keys: 2, outcome: OutcomeDeliveryUnknown, uncertain: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, wake := tc.client, tc.wake
			if client == "" {
				client = "space"
			}
			if wake == "" {
				wake = "mentions"
			}
			frame := agyArmingFrame(">")
			if tc.frame != nil {
				frame = tc.frame()
			}
			term := newListenerTestTerminal(t, frame)
			if tc.uncertain {
				term.keyErr = map[string]error{"enter": ErrInputUnknown}
			}
			reads := 0
			got := listenerTestRun(t, "agy", client, wake, term, func(_ context.Context, _ string) (NewSessionEvidence, error) {
				reads++
				if tc.peer && reads == 3 {
					term.frame.PeerRevision++
				}
				e := listenerTestEvidence("wait", now)
				e.ListenerSeen = tc.peer && reads == 3
				if term.ticks > 0 && len(term.events) == 2 {
					bindTestConsumer(&e, wake, now.Add(time.Second))
				}
				if tc.edit != nil {
					tc.edit(&e, reads)
				}
				return e, nil
			})
			wantObserved, wantListener := "not_submitted", "unconfirmed"
			if tc.outcome == OutcomeOK {
				wantListener = "armed"
			}
			if tc.uncertain {
				wantObserved = Unavailable
			} else if tc.keys == 2 {
				wantObserved = "submitted"
			}
			if got.Outcome != tc.outcome || !strings.Contains(got.Reason, tc.reason) ||
				got.Outputs["observed"] != wantObserved || got.Outputs["listener"] != wantListener || len(term.events) != tc.keys {
				t.Fatalf("result = %+v, keys = %v, reads = %d", got, term.events, reads)
			}
			if tc.keys > 0 && term.events[0] != "text Daemon task: airc wait "+client+" --deliver --wake "+wake {
				t.Fatalf("unexpected input: %v", term.events)
			}
			if tc.name == "waiter" && !strings.Contains(got.PublicStopReason(), "yoloctl recipe run new-session writer --space dev --input wake=mentions") {
				t.Fatalf("missing typed remedy: %+v", got)
			}
		})
	}
}

func TestArmChatListenerNamedClientChecksNativeForeground(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		name, state, outcome string
		changed              bool
	}{
		{name: "working", state: "working", outcome: OutcomeBusy},
		{name: "permission", state: "waiting_permission", outcome: OutcomeNeedsHuman},
		{name: "unclear activity", state: "unknown", outcome: OutcomeUnconfirmed},
		{name: "changed conversation", state: "idle", changed: true, outcome: OutcomeUnconfirmed},
	} {
		for _, before := range []int{2, 3} {
			t.Run(fmt.Sprintf("%s/check-%d", tc.name, before), func(t *testing.T) {
				term := newListenerTestTerminal(t, agyArmingFrame(">"))
				reads := 0
				got := listenerTestRun(t, "agy", "review", "all", term, func(context.Context, string) (NewSessionEvidence, error) {
					reads++
					e := listenerTestEvidence("wait", now)
					if reads == before {
						e.ForegroundState = tc.state
						if tc.changed {
							e.Foreground.ID = "different"
						}
					}
					return e, nil
				})
				want := tc.outcome
				if before == 3 {
					want = OutcomePartial
				}
				if got.Outcome != want || got.Outputs["observed"] != "not_submitted" || len(term.events) != before-2 {
					t.Fatalf("result = %+v, keys = %v", got, term.events)
				}
			})
		}
	}
}

func TestArmChatListenerWaitsForStartupBeforeSendingInput(t *testing.T) {
	now := time.Now()
	for _, agent := range []string{"opencode", "pi"} {
		for _, test := range []string{"fresh", "restored", "restored before typing", "vanished at capture", "vanished before typing", "root changed while binding pending", "holder changed", "wrong binding", "role override", "cancelled after submission",
			"fresh with pending batch", "restored with pending batch", "restored before typing with pending batch", "vanished at capture with pending batch", "vanished before typing with pending batch",
			"root changed while binding pending with pending batch", "holder changed with pending batch", "wrong binding with pending batch", "role override with pending batch", "cancelled after submission with pending batch"} {
			// A valid pending ID at capture, before typing, before Enter and
			// during verification changes no outcome for a subscriber.
			scenario, pendingBatch := strings.CutSuffix(test, " with pending batch")
			t.Run(agent+"/"+test, func(t *testing.T) {
				frame := openCodeMeasuredFrames(t)[7]
				kickoff := "Call airc_listen_here once."
				if agent == "pi" {
					frame = piComposerFrame(false, false, "")
					kickoff = "/airc-listen mentions"
				}
				wake := "mentions"
				if scenario == "role override" {
					wake = "all"
				}
				term := newListenerTestTerminal(t, frame)
				reads := 0
				got := listenerTestRun(t, agent, "space", wake, term, func(ctx context.Context, _ string) (NewSessionEvidence, error) {
					reads++
					e := listenerTestEvidence("subscribe", now)
					if agent == "opencode" {
						e.Foreground.Directory, e.ForegroundAt = "/work", now
					}
					e.Pending = pendingBatch
					if term.ticks == 0 {
						if len(term.events) > 0 {
							t.Fatalf("typed before the first adapter report: %v", term.events)
						}
						e.Foreground, e.AwaitingForeground = NewSessionForeground{}, true
						return e, nil
					}
					if scenario == "holder changed" {
						return e, ErrListenerTargetChanged
					}
					switch scenario {
					case "restored", "restored before typing", "vanished at capture", "vanished before typing", "root changed while binding pending":
						if (scenario == "restored before typing" || scenario == "vanished before typing") && reads == 2 {
							return e, nil
						}
						if term.ticks >= 2 && strings.HasPrefix(scenario, "vanished") {
							return e, nil
						}
						bindTestConsumer(&e, wake, now.Add(-time.Hour))
						if term.ticks < 2 {
							e.Binding = NewSessionBinding{}
						}
						if term.ticks >= 2 && scenario == "root changed while binding pending" {
							e.Foreground.ID = "different"
							e.AwaitingForeground = true
						}
						return e, nil
					}
					if agent == "opencode" && len(term.events) < 2 {
						e.Foreground, e.Home = NewSessionForeground{Directory: "/work"}, true
					}
					if len(term.events) == 2 && term.ticks >= 2 && scenario != "cancelled after submission" {
						bindTestConsumer(&e, wake, now.Add(time.Second))
						if scenario == "wrong binding" {
							e.Binding.Foreground.Directory = "/other"
						}
					}
					if scenario == "cancelled after submission" && len(term.events) == 2 {
						<-ctx.Done()
						return e, ctx.Err()
					}
					return e, nil
				})
				wantOutcome, wantListener := OutcomeOK, "armed"
				var wantKeys []string
				switch scenario {
				case "fresh", "wrong binding", "cancelled after submission":
					wantKeys = []string{"text " + kickoff, "key enter"}
				}
				switch scenario {
				case "holder changed", "root changed while binding pending", "vanished at capture", "vanished before typing", "cancelled after submission":
					wantOutcome, wantListener = OutcomeUnconfirmed, "unconfirmed"
				case "wrong binding", "role override":
					wantOutcome, wantListener = OutcomeNeedsHuman, "unconfirmed"
				}
				if strings.HasPrefix(scenario, "vanished") &&
					(got.Reason != "No matching listener was confirmed. Use the installed AIRC procedure in this conversation." || got.Outputs["observed"] != "not_submitted") {
					t.Fatalf("vanished registration had an unexpected result: %+v", got)
				}
				if !slices.Equal(term.events, wantKeys) || got.Outcome != wantOutcome || got.Outputs["listener"] != wantListener {
					t.Fatalf("result = %+v, keys = %v", got, term.events)
				}
			})
		}
	}
}

// Nobody repeats an automatic run, so a client that misses its own short
// limit on a busy machine is asked again, wherever the run reads it.
func TestAutomaticArmingAsksASilentClientAgain(t *testing.T) {
	now := time.Now()
	const silentReason = "Could not read space's connection or listener registration. Inspect airc status space in writer."
	for _, agent := range []string{"claude", "opencode", "pi"} {
		for _, test := range []struct {
			name        string
			byHand      bool
			failSafe    time.Duration
			takes       time.Duration // how long a silent read takes
			from, count int           // the silent reads: the first one and how many
			outcome     string
			reason      string
			keys        int
		}{
			{name: "at the start", from: 1, count: 3, outcome: OutcomeOK, keys: 2},
			{name: "before typing", from: 2, count: 3, outcome: OutcomeOK, keys: 2},
			{name: "before Enter", from: 3, count: 3, outcome: OutcomeOK, keys: 2},
			{name: "after Enter", from: 4, count: 3, outcome: OutcomeOK, keys: 2},
			{name: "for the whole wait", from: 1, count: 1 << 30, failSafe: 2 * time.Minute, outcome: OutcomeNeedsHuman, reason: silentReason},
			{name: "until the wait ends inside a read", from: 1, count: 1 << 30, takes: 5 * time.Second, failSafe: time.Minute + 3*time.Second, outcome: OutcomeNeedsHuman, reason: silentReason},
			{name: "by hand", byHand: true, from: 1, count: 3, outcome: OutcomeNeedsHuman, reason: silentReason},
		} {
			t.Run(agent+"/"+test.name, func(t *testing.T) {
				frame, field := piComposerFrame(false, false, ""), "/airc-listen mentions"
				if agent == "opencode" {
					frame, field = openCodeMeasuredFrames(t)[7], "Call airc_listen_here once."
				}
				term := newListenerTestTerminal(t, frame)
				term.slow = true
				reads, cut := 0, false
				read := func(ctx context.Context, _ string) (NewSessionEvidence, error) {
					reads++
					e := listenerTestEvidence("subscribe", now)
					if agent == "opencode" {
						e.Foreground.Directory, e.ForegroundAt = "/work", now
					}
					if agent == "claude" || len(term.events) == 2 {
						bindTestConsumer(&e, "mentions", now.Add(time.Second))
					}
					if reads >= test.from && reads < test.from+test.count {
						e.StatusRead, e.Connected = false, false
						e.Consumer, e.Binding = NewSessionConsumer{}, NewSessionBinding{}
						if test.takes != 0 {
							select {
							case <-ctx.Done():
								cut = true
								return e, ctx.Err()
							case <-time.After(test.takes):
							}
						}
					}
					return e, nil
				}
				r := builtinRecipe(t, "arm-chat-listener")
				in, err := r.ResolveInputs(map[string]string{"client": "space", "wake": "mentions"})
				if err != nil {
					t.Fatal(err)
				}
				run := Run{Recipe: r, Name: "arm-chat-listener", Source: SourceBuiltin, Inputs: in, ScreenWaitFailSafe: test.failSafe,
					Box: Box{Fields: map[string]string{"name": "writer", "space": "dev", "agent": agent, "adapter": agent}, NewSession: read}}
				if agent != "claude" {
					run.Box.Terminal = term
				}
				if !test.byHand {
					run.Box.CheckListenerTarget = func(context.Context) error { return nil }
				}
				limit := time.Minute
				if test.failSafe != 0 {
					limit = 0
				}
				got := execute(t, &run, limit)
				var keys []string
				if test.keys != 0 && agent != "claude" {
					keys = []string{"text " + field, "key enter"}
				}
				if got.Outcome != test.outcome || got.Reason != test.reason || !slices.Equal(term.events, keys) {
					t.Fatalf("after %d reads: result = %+v, keys = %q, want %s and %q", reads, got, term.events, test.outcome, keys)
				}
				if cut != (test.takes != 0) {
					t.Fatalf("the wait ended inside a read: %v", cut)
				}
				if test.byHand && reads != 1 {
					t.Fatalf("a run by hand read a silent client %d times", reads)
				}
			})
		}
	}
}

// An answer that fails halfway can still show a listener. If the next answer
// shows none, that listener has ended: no Enter may ask for a second one.
func TestAutomaticArmingRemembersAListenerFromAFailedAnswer(t *testing.T) {
	now := time.Now()
	for _, seen := range []struct {
		name    string
		edit    func(e *NewSessionEvidence)
		counted bool
	}{
		{"the second status fails", func(e *NewSessionEvidence) {
			bindTestConsumer(e, "mentions", now)
			e.Binding, e.StatusRead = NewSessionBinding{}, false
		}, true},
		{"the second status is unusable", func(e *NewSessionEvidence) { e.ListenerSeen, e.StatusRead = true, false }, true},
		{"the waiter is unknown", func(e *NewSessionEvidence) { e.Waiter, e.WaiterUnknown = true, true }, false},
	} {
		for _, at := range []struct {
			name    string
			read    int
			keys    int
			outcome string
		}{
			{"before typing", 2, 0, OutcomeUnconfirmed},
			{"before Enter", 3, 1, OutcomePartial},
		} {
			t.Run(seen.name+"/"+at.name, func(t *testing.T) {
				term := newListenerTestTerminal(t, agyArmingFrame(">"))
				term.slow = true
				reads := 0
				run := listenerTestRecipe(t, "agy", "space", "mentions", term, func(context.Context, string) (NewSessionEvidence, error) {
					reads++
					e := listenerTestEvidence("wait", now)
					if len(term.events) == 2 {
						bindTestConsumer(&e, "mentions", now.Add(time.Second))
					}
					if reads == at.read {
						seen.edit(&e)
					}
					return e, nil
				})
				run.Box.CheckListenerTarget = func(context.Context) error { return nil }
				got := execute(t, &run, time.Minute)
				outcome, keys := at.outcome, at.keys
				if !seen.counted {
					outcome, keys = OutcomeOK, 2
				}
				if got.Outcome != outcome || len(term.events) != keys {
					t.Fatalf("after %d reads: result = %+v, keys = %q, want %s and %d keys", reads, got, term.events, outcome, keys)
				}
			})
		}
	}
}

func TestArmChatListenerClaudeObservesWithoutAttaching(t *testing.T) {
	const agent = "claude"
	if NeedsScreen(builtinRecipe(t, "arm-chat-listener"), agent, agent) {
		t.Fatal("observation-only adapter needs a screen")
	}
	now := time.Now()
	for _, tc := range []struct {
		client, wake, outcome string
		pending               bool
	}{
		{"space", "mentions", OutcomeOK, false}, {"space", "mentions", OutcomeOK, true},
		{"space", "messages", OutcomeNeedsHuman, false}, {"review", "mentions", OutcomeNeedsHuman, false},
	} {
		got := listenerTestRun(t, agent, tc.client, tc.wake, nil, func(_ context.Context, _ string) (NewSessionEvidence, error) {
			e := listenerTestEvidence("subscribe", now)
			bindTestConsumer(&e, "mentions", now.Add(-time.Hour))
			e.Pending = tc.pending
			return e, nil
		})
		if got.Outcome != tc.outcome || got.Outputs["observed"] != "not_submitted" || len(got.Sent) != 0 {
			t.Fatalf("result = %+v", got)
		}
	}
}

func TestArmChatListenerCodexUsesTheCurrentThread(t *testing.T) {
	const original = "01a26284-af51-72f3-9f53-1b01fcf299f7"
	const switched = "01a2628b-d0ec-7ab4-b4b2-0e305274b0ee"
	now := time.Now()
	for _, scenario := range []string{"existing", "fresh", "fresh with pending batch", "switched", "busy", "clipped", "open panel", "stale PID", "vanished after capture", "vanished after panel Enter check"} {
		t.Run(scenario, func(t *testing.T) {
			frame := codexCompactFrame("› Ask Codex to do anything", "")
			if scenario == "busy" {
				frame.Lines[0] = "Working (esc to interrupt)"
			}
			footer := "  ←/→ tabs · ↑/↓/j/k select · c copy all · esc close"
			if scenario == "clipped" || scenario == "open panel" {
				footer = "  controls clipped"
			}
			second := original
			if scenario == "switched" {
				second = switched
			}
			f := newFakeAgent(t, frame)
			f.onText = func(f *fakeAgent, text string) []Frame { return []Frame{typedOn(f.frame, text)} }
			term := &newSessionKickoffTerminal{
				codexCompactTestTerminal: &codexCompactTestTerminal{fakeAgent: f, threadIDs: []string{original, second}, footer: footer, cols: 100},
				idle:                     frame,
			}
			if scenario == "open panel" {
				panel := Frame{Rows: 4, Cols: 100, Lines: []string{
					"  >_ Session status           v0.175.0",
					"   Overview   Configuration   Session",
					footer,
					"",
				}}
				term.set(panel)
			}
			reads := 0
			got := listenerTestRun(t, "codex", "space", "mentions", term, func(_ context.Context, id string) (NewSessionEvidence, error) {
				reads++
				e := listenerTestEvidence("subscribe", now)
				e.Foreground.ID = id
				e.Pending = scenario == "fresh with pending batch"
				if scenario == "existing" || scenario == "stale PID" || term.armed ||
					scenario == "vanished after capture" && id == "" ||
					scenario == "vanished after panel Enter check" && reads == 3 {
					bindTestConsumer(&e, "mentions", now.Add(time.Second))
					e.Binding.Foreground.ID = original
				}
				if scenario == "stale PID" {
					e.Binding.PID++
				}
				return e, nil
			})
			outcome := OutcomeOK
			wantKickoff := scenario == "fresh" || scenario == "fresh with pending batch" || scenario == "switched"
			switch scenario {
			case "switched", "clipped", "vanished after capture", "vanished after panel Enter check":
				outcome = OutcomeUnconfirmed
			case "open panel", "stale PID":
				outcome = OutcomeNeedsHuman
			case "busy":
				outcome = OutcomeBusy
			}
			if strings.HasPrefix(scenario, "vanished") {
				panelKeys := []string{"text /status", "key enter", "key arrow_left", "key escape"}
				if !slices.Equal(term.events, panelKeys) || got.Outputs["observed"] != "not_submitted" ||
					got.Outputs["listener"] != "unconfirmed" {
					t.Fatalf("changed registration result = %+v, keys = %v", got, term.events)
				}
			}
			if scenario == "clipped" && (got.Reason != "Closed Session status. The controls were clipped. Widen this terminal to see the Session tab." || got.Remedy != "") {
				t.Fatalf("clipped panel result: %+v", got)
			}
			if got.Outcome != outcome || term.armed != wantKickoff ||
				(scenario == "open panel" || scenario == "busy") && len(term.events) != 0 ||
				(scenario == "existing" && got.Outputs["observed"] != "not_submitted") {
				t.Fatalf("result = %+v, keys = %v", got, term.events)
			}
		})
	}
}

func TestArmChatListenerDoesNotQualifyCustomRecipeStops(t *testing.T) {
	r, err := ParseRecipe([]byte("version: 1\nsteps: [{stop: {outcome: ok}}]\n"))
	if err != nil {
		t.Fatal(err)
	}
	run := Run{Recipe: r, Source: SourceCustom, Name: "arm-chat-listener", Box: Box{
		Fields: map[string]string{"agent": "claude", "adapter": "claude"},
	}}
	if got := run.Execute(t.Context()); got.Outcome != OutcomeOK {
		t.Fatalf("custom recipe acquired an arming check: %+v", got)
	}
}
