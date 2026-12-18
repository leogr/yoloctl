package recipe

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestNewSessionChecksNativeActivityAtCaptureAndRestart(t *testing.T) {
	for _, tt := range []struct {
		state, choice, want string
	}{
		{"working", "no", OutcomeBusy},
		{"working", "yes", OutcomeUnconfirmed}, // callback ends before a real restart
		{"waiting_permission", "no", OutcomeNeedsHuman},
		{"waiting_permission", "yes", OutcomeNeedsHuman},
		{"idle", "no", OutcomeUnconfirmed},
	} {
		for _, changeAfterCapture := range []bool{false, true} {
			name := tt.state + "/" + tt.choice
			if changeAfterCapture {
				name += "/after capture"
			}
			t.Run(name, func(t *testing.T) {
				term := newFakeAgent(t, agyCompactFrame(">", ""))
				reads, attempts := 0, 0
				run := Run{Recipe: builtinRecipe(t, "new-session"), Name: "new-session", Source: SourceBuiltin,
					Inputs: map[string]string{"interrupt": tt.choice, "wake": ""}, Box: Box{
						Fields: map[string]string{"agent": "agy", "adapter": "agy", "name": "worker", "space": "dev"}, Terminal: term,
						NewSession: func(context.Context, string) (NewSessionEvidence, error) {
							reads++
							state := tt.state
							if reads == 1 && changeAfterCapture {
								state = "idle"
							}
							return NewSessionEvidence{Foreground: NewSessionForeground{ID: "old"}, ForegroundState: state,
								StatusRead: true, Connected: true, Enrollment: "one", CanRestart: true, Kind: "wait",
								Wake: "mentions", ReadAt: time.Now()}, nil
						},
						RestartNewSession: func(_ context.Context, proof NewSessionRestartProof) (Terminal, error) {
							attempts++
							if proof.ForegroundID != "old" {
								t.Errorf("restart proof = %+v", proof)
							}
							return nil, errors.New("fixture ended before restart")
						},
					}}
				ctx, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()
				res := run.Execute(ctx)
				wantAttempt := tt.want == OutcomeUnconfirmed
				if res.Outcome != tt.want || (attempts == 1) != wantAttempt || len(term.events) != 0 {
					t.Fatalf("outcome = %+v, restart attempts = %d, inputs = %v", res, attempts, term.events)
				}
			})
		}
	}
}

func TestNewSessionCompactionAtRunnerRestartCheck(t *testing.T) {
	for _, choice := range []string{"", "no", "yes"} {
		t.Run("interrupt="+choice, func(t *testing.T) {
			old := NewSessionForeground{ID: "original"}
			idle := codexCompactFrame("› Ask Codex to do anything", "")
			compacting := wire(idle)
			compacting.Lines[16] = "• Compacting context (0s • esc to interrupt)"
			term := newFakeAgent(t, idle)
			r := builtinRecipe(t, "new-session")
			screens, _, err := r.ScreensFor("codex")
			if err != nil {
				t.Fatal(err)
			}
			inputs := map[string]string{"wake": "messages"}
			if choice != "" {
				inputs["interrupt"] = choice
			}
			var events []string
			run := Run{
				Recipe: r, Source: SourceBuiltin, Name: "new-session", Inputs: inputs, vars: map[string]string{},
				term:   &session{t: term, screens: screens, newSession: &newSessionProof{old: old, enrollment: "one", restartAllowed: true}},
				Notice: func(string) { events = append(events, "warn") },
				Box: Box{
					Fields: map[string]string{"agent": "codex", "adapter": "codex", "name": "worker", "space": "dev"},
					NewSession: func(context.Context, string) (NewSessionEvidence, error) {
						term.set(compacting) // first seen during the final runner recheck
						return NewSessionEvidence{Foreground: old, StatusRead: true, Connected: true, CanRestart: true, Enrollment: "one", ReadAt: time.Now()}, nil
					},
					RestartNewSession: func(_ context.Context, proof NewSessionRestartProof) (Terminal, error) {
						events = append(events, "restart")
						if !proof.Interrupt || proof.WakeOverride != "messages" {
							t.Errorf("restart proof = %+v", proof)
						}
						return newFakeAgent(t, idle), nil
					},
				},
			}
			run.restartNewSession(t.Context(), &Step{})
			if choice == "yes" {
				if run.stopped || !slices.Equal(events, []string{"warn", "restart"}) {
					t.Fatalf("run = %+v, events = %v", run.result, events)
				}
			} else if run.result.Outcome != OutcomeBusy || len(events) != 0 ||
				!strings.Contains(run.result.Remedy, "--input interrupt=yes --input wake=messages") {
				t.Fatalf("run = %+v, events = %v", run.result, events)
			}
		})
	}
}

func TestPiInterruptPreservesRestoredDraft(t *testing.T) {
	for _, restore := range []bool{false, true} {
		name := "empty after Escape"
		if restore {
			name = "restored draft"
		}
		t.Run(name, func(t *testing.T) {
			idle := Frame{Rows: 5, Cols: 80, Lines: []string{"", "────────", "", "────────", "1%/10k pi"}, CursorRow: 2}
			working := wire(idle)
			working.Lines[1] = "──── pi working ────"
			after := wire(idle)
			if restore {
				after.Lines[2], after.CursorCol = "existing work", 13
			}
			fake := newFakeAgent(t, working)
			fake.onText = func(f *fakeAgent, text string) []Frame { return []Frame{typedOn(f.frame, text)} }
			term := &scripted{fakeAgent: fake, after: map[string]Frame{"escape": after}}
			r := builtinRecipe(t, "new-session")
			screens, _, err := r.ScreensFor("pi")
			if err != nil {
				t.Fatal(err)
			}
			old := NewSessionForeground{ID: "original"}
			run := Run{
				Recipe: r, Source: SourceBuiltin, Name: "new-session", Inputs: map[string]string{"interrupt": "yes"}, vars: map[string]string{},
				term: &session{t: term, screens: screens, newSession: &newSessionProof{old: old, enrollment: "one"}},
				Box: Box{
					Fields: map[string]string{"agent": "pi", "adapter": "pi", "name": "worker", "space": "dev"},
					NewSession: func(context.Context, string) (NewSessionEvidence, error) {
						return NewSessionEvidence{Foreground: old, StatusRead: true, Connected: true, Enrollment: "one", ReadAt: time.Now()}, nil
					},
				},
			}
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			run.typeText(ctx, &Step{Type: &TypeStep{Text: "/new", On: Names{"prompt_empty"}}})
			want := []string{"key escape"}
			if !restore {
				run.submit(ctx, &Step{Submit: &Submit{NewSession: "switch"}})
				want = append(want, "text /new", "key enter")
			}
			if !slices.Equal(term.events, want) || run.stopped != restore ||
				restore && !strings.Contains(run.result.Reason, "draft after Escape") {
				t.Fatalf("run = %+v, events = %v", run.result, term.events)
			}
		})
	}
}

func TestInformationalPanelLeavesDecisionsAndUncertainCloseAlone(t *testing.T) {
	for _, choice := range []string{"decision", "uncertain", "still visible"} {
		t.Run(choice, func(t *testing.T) {
			panel := claudeFrame("  Settings  Status  Config  Usage  Stats", "")
			term := newFakeAgent(t, panel)
			var want []string
			wantOutcome := OutcomeNeedsHuman
			switch choice {
			case "decision":
				term.frame.Lines[1] = "Do you want to proceed?"
			case "uncertain":
				term.keyErr = map[string]error{"escape": ErrInputUnknown}
				want, wantOutcome = []string{"key escape"}, OutcomeDeliveryUnknown
			case "still visible":
				want, wantOutcome = []string{"key escape"}, OutcomeUnconfirmed
			}
			var target Terminal = term
			if choice == "still visible" {
				target = &scripted{fakeAgent: term} // Escape acknowledged with no screen change
			}
			ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
			defer cancel()
			run := Run{
				Recipe: builtinRecipe(t, "prompt"), Source: SourceBuiltin, Name: "prompt", Inputs: map[string]string{"prompt": "hello"},
				Box: Box{Fields: map[string]string{"agent": "claude", "adapter": "claude"}, Terminal: target},
			}
			got := run.Execute(ctx)
			if got.Outcome != wantOutcome || !slices.Equal(term.events, want) {
				t.Fatalf("outcome = %+v, inputs = %v", got, term.events)
			}
		})
	}
}

func TestPromptRecordsUnknownPanelCloseDuringEcho(t *testing.T) {
	term := newFakeAgent(t, claudeFrame("", promptLine))
	term.onText = func(*fakeAgent, string) []Frame {
		return []Frame{claudeFrame("  Settings  Status  Config  Usage  Stats", "")}
	}
	term.keyErr = map[string]error{"escape": ErrInputUnknown}
	run := Run{Recipe: builtinRecipe(t, "prompt"), Name: "prompt", Source: SourceBuiltin, Inputs: map[string]string{"prompt": "hello"},
		Box: Box{Fields: map[string]string{"agent": "claude", "adapter": "claude"}, Terminal: term}}
	res := run.Execute(t.Context())
	if res.Outcome != OutcomeDeliveryUnknown ||
		!slices.Equal(res.Sent, []string{"text", "key escape (unknown)", "enter not sent"}) ||
		!slices.Equal(term.events, []string{"text hello", "key escape"}) {
		t.Fatalf("outcome = %+v, inputs = %v", res, term.events)
	}
}

func TestPromptReturnsToBorderedCodexComposer(t *testing.T) {
	base := &codexCompactTestTerminal{bordered: true, cols: 100}
	idle := base.idle("")
	term := newFakeAgent(t, idle)
	term.onText = func(_ *fakeAgent, text string) []Frame {
		return []Frame{typedOn(idle, text), base.idle("◦ Working (0s • esc to interrupt)"), idle}
	}
	run := Run{Recipe: builtinRecipe(t, "prompt"), Name: "prompt", Source: SourceBuiltin,
		Inputs: map[string]string{"prompt": "test", "wait_reply": "yes"},
		Box:    Box{Fields: map[string]string{"agent": "codex", "adapter": "codex"}, Terminal: term}}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	res := run.Execute(ctx)
	if res.Outcome != OutcomeOK || res.Outputs["observed"] != "working_then_ready" ||
		!slices.Equal(term.events, []string{"text test", "key enter"}) {
		t.Fatalf("outcome = %+v, inputs = %v", res, term.events)
	}
}

func TestQuotaAcceptsBareCodexComposerWhileWorking(t *testing.T) {
	for _, activity := range []string{"◦ Working (0s • esc to interrupt)", "• Compacting context (0s • esc to interrupt)"} {
		t.Run(activity, func(t *testing.T) {
			base := &codexCompactTestTerminal{bordered: true, cols: 100}
			frame := base.idle(activity)
			frame.Lines[frame.CursorRow] = "›"
			term := newFakeAgent(t, frame)
			term.textErr = ErrInputUnknown // stop at the first attempted text
			run := Run{Recipe: builtinRecipe(t, "quota"), Name: "quota", Source: SourceBuiltin,
				Box: Box{Fields: map[string]string{"agent": "codex", "adapter": "codex"}, Terminal: &oneInput{Terminal: term, t: t}}}
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			res := run.Execute(ctx)
			if res.Outcome != OutcomeDeliveryUnknown || !slices.Equal(term.events, []string{"text /status"}) {
				t.Fatalf("outcome = %+v, inputs = %v", res, term.events)
			}
		})
	}
}
