package recipe

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestNewSessionPiUsesCapturedWakeAndReportsNarrowRecovery(t *testing.T) {
	r := builtinRecipe(t, "new-session")
	for _, tc := range []struct {
		name, wake, override string
		stop, outcome        string
	}{
		{name: "promoted", wake: "messages", outcome: OutcomeOK},
		{name: "worker with no old listener", wake: "mentions", outcome: OutcomeOK},
		{name: "matching override", wake: "messages", override: "messages", outcome: OutcomeOK},
		{name: "conflicting override", wake: "messages", override: "mentions", stop: "before restart", outcome: OutcomeNeedsHuman},
		{name: "original listener belongs elsewhere", wake: "mentions", stop: "wrong owner", outcome: OutcomeNeedsHuman},
		{name: "same foreground after restart", wake: "messages", stop: "same", outcome: OutcomeUnconfirmed},
		{name: "replacement listener belongs elsewhere", wake: "messages", stop: "stale binding", outcome: OutcomeUnconfirmed},
		{name: "narrow after promotion", wake: "messages", stop: "wrap", outcome: OutcomeNeedsHuman},
		{name: "narrow after demotion", wake: "mentions", stop: "wrap", outcome: OutcomeNeedsHuman},
		{name: "unknown width", wake: "messages", stop: "unknown width", outcome: OutcomeNeedsHuman},
		{name: "pending before arming", wake: "messages", stop: "pending", outcome: OutcomeUnconfirmed},
		{name: "occupied before arming", wake: "messages", stop: "occupied", outcome: OutcomeUnconfirmed},
		{name: "pending after typing", wake: "messages", stop: "queued", outcome: OutcomePartial},
		{name: "uncertain input", wake: "messages", stop: "uncertain", outcome: OutcomeDeliveryUnknown},
		{name: "submitted but unconfirmed", wake: "messages", stop: "submitted", outcome: OutcomeUnconfirmed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			oldMode := "mentions"
			if tc.wake == oldMode {
				oldMode = "messages"
			}
			idle := Frame{Rows: 5, Cols: 80, Lines: []string{"", "────────", "", "────────", "$0.012 (payg) 1%/10k pi"}, CursorRow: 2}
			replacement := idle
			switch tc.stop {
			case "wrap":
				replacement.Cols = 20
			case "unknown width":
				replacement.Cols = 0
			}
			original := newFakeAgent(t, idle)
			f := newFakeAgent(t, replacement)
			f.onText = func(f *fakeAgent, text string) []Frame { return []Frame{typedOn(f.frame, text)} }
			term := &scripted{fakeAgent: f, after: map[string]Frame{"enter": replacement}}
			now := time.Now()
			restarts := 0
			run := Run{Recipe: r, Name: "new-session", Source: SourceBuiltin, Inputs: map[string]string{"wake": tc.override, "interrupt": "no"},
				Box: Box{Terminal: original, Fields: map[string]string{"agent": "pi", "adapter": "pi", "name": "writer", "space": "dev"},
					RestartNewSession: func(_ context.Context, proof NewSessionRestartProof) (Terminal, error) {
						restarts++
						if proof.ForegroundID != "original" || proof.Enrollment != "enrolled" {
							t.Fatalf("restart proof = %+v", proof)
						}
						return term, nil
					},
					NewSession: func(context.Context, string) (NewSessionEvidence, error) {
						e := NewSessionEvidence{Kind: "subscribe", Wake: tc.wake, Enrollment: "enrolled", Connected: true, StatusRead: true, ReadAt: now, ForegroundAt: now, CanRestart: true}
						bind := func(pid int, at time.Time, wake string) {
							e.Consumer = NewSessionConsumer{Kind: e.Kind, Wake: wake, PID: pid, Since: at}
							e.Binding = NewSessionBinding{Foreground: e.Foreground, PID: pid, Since: at}
						}
						if restarts == 0 {
							e.Foreground.ID = "original"
							if tc.name != "worker with no old listener" {
								bind(23, now.Add(-time.Hour), oldMode)
							}
							if tc.stop == "wrong owner" {
								e.Binding.Foreground.ID = "other"
							}
							return e, nil
						}
						e.Foreground.ID = "replacement"
						if tc.stop == "same" {
							e.Foreground.ID = "original"
						}
						e.ForegroundAt = now.Add(time.Second)
						e.Wake = oldMode // Subsequent reads cannot change the captured mode.
						e.Pending = tc.stop == "pending" || tc.stop == "queued" && len(term.events) == 1
						e.Waiter = tc.stop == "occupied"
						if tc.stop == "uncertain" {
							f.textErr = ErrInputUnknown
						}
						if len(term.events) == 2 && tc.stop != "submitted" {
							bind(24, now.Add(time.Second), tc.wake)
							if tc.stop == "stale binding" {
								e.Binding.Foreground.ID = "original"
							}
						}
						return e, nil
					}}}
			ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
			defer cancel()
			got := run.Execute(ctx)
			if got.Outcome != tc.outcome {
				t.Fatalf("outcome = %+v, events = %q", got, term.events)
			}
			if tc.stop == "before restart" || tc.stop == "wrong owner" {
				if restarts != 0 || len(original.events) != 0 || len(term.events) != 0 || got.Outputs["cleared"] != "unconfirmed" || strings.Contains(got.Remedy, "/airc-listen") {
					t.Fatalf("unexpected switch or advice before restart: %+v, events = %q", got, term.events)
				}
				if tc.override != "" && !strings.Contains(got.Reason, "selects "+tc.wake) {
					t.Fatalf("refusal omitted role mode: %+v", got)
				}
				return
			}
			if tc.stop == "same" {
				if restarts != 1 || len(original.events) != 0 || len(term.events) != 0 || got.Outputs["cleared"] != "unconfirmed" || got.Outputs["listener"] != "unconfirmed" {
					t.Fatalf("reopened original: %+v, events = %q", got, term.events)
				}
				return
			}
			command := "/airc-listen " + tc.wake
			var wantEvents []string
			switch tc.stop {
			case "", "submitted", "stale binding":
				wantEvents = append(wantEvents, "text "+command, "key enter")
			case "queued", "uncertain":
				wantEvents = append(wantEvents, "text "+command)
			}
			if restarts != 1 || len(original.events) != 0 || !slices.Equal(term.events, wantEvents) || got.Outputs["cleared"] != "true" || got.Outputs["conversation"] != "replacement" {
				t.Fatalf("replacement result = %+v, events = %q", got, term.events)
			}
			if tc.stop == "" {
				if got.Outputs["listener"] != "armed" {
					t.Fatalf("listener result = %+v", got)
				}
				return
			}
			if got.Outputs["listener"] != "unconfirmed" {
				t.Fatalf("listener result = %+v", got)
			}
			if tc.stop == "wrap" || tc.stop == "unknown width" {
				wantRemedy := "The replacement is open. No listener request was typed. Widen the view and confirm you are in that conversation. Check airc status space. If the composer is empty and the client is connected with no waiter, consumer or pending delivery, run " + command + " there once. Do not restart again to arm the listener."
				if got.Remedy != wantRemedy || len(got.Sent) != 0 {
					t.Fatalf("width stop = %+v", got)
				}
			} else if strings.Contains(got.Remedy, "/airc-listen") {
				t.Fatalf("unsafe remedy after %s: %q", tc.stop, got.Remedy)
			}
		})
	}
}
