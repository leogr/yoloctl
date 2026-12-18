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
		{name: "conflicting override", wake: "messages", override: "mentions", stop: "before switch", outcome: OutcomeNeedsHuman},
		{name: "narrow after promotion", wake: "messages", stop: "wrap", outcome: OutcomeNeedsHuman},
		{name: "narrow after demotion", wake: "mentions", stop: "wrap", outcome: OutcomeNeedsHuman},
		{name: "unknown width", wake: "messages", stop: "unknown width", outcome: OutcomeNeedsHuman},
		{name: "switch would wrap", wake: "messages", stop: "before switch", outcome: OutcomeNeedsHuman},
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
			idle := Frame{Rows: 5, Cols: 80, Lines: []string{"", "────────", "", "────────", "1%/10k pi"}, CursorRow: 2}
			replacement := idle
			switch tc.stop {
			case "wrap":
				replacement.Cols = 20
			case "unknown width":
				replacement.Cols = 0
			case "before switch":
				if tc.override == "" {
					idle.Cols = 4
				}
			}
			f := newFakeAgent(t, idle)
			f.onText = func(f *fakeAgent, text string) []Frame { return []Frame{typedOn(f.frame, text)} }
			term := &scripted{fakeAgent: f, after: map[string]Frame{"enter": replacement}}
			now := time.Now()
			run := Run{Recipe: r, Name: "new-session", Source: SourceBuiltin, Inputs: map[string]string{"wake": tc.override, "interrupt": "no"},
				Box: Box{Terminal: term, Fields: map[string]string{"agent": "pi", "adapter": "pi", "name": "writer", "space": "dev"},
					NewSession: func(context.Context, string) (NewSessionEvidence, error) {
						e := NewSessionEvidence{Kind: "subscribe", Wake: tc.wake, Enrollment: "enrolled", Connected: true, StatusRead: true, ReadAt: now, ForegroundAt: now}
						bind := func(pid int, at time.Time, wake string) {
							e.Consumer = NewSessionConsumer{Kind: e.Kind, Wake: wake, PID: pid, Since: at}
							e.Binding = NewSessionBinding{Foreground: e.Foreground, PID: pid, Since: at}
						}
						if len(term.events) < 2 {
							e.Foreground.ID = "original"
							if tc.name != "worker with no old listener" {
								bind(23, now.Add(-time.Hour), oldMode)
							}
							return e, nil
						}
						e.Foreground.ID = "replacement"
						e.Wake = oldMode // Subsequent reads cannot change the captured mode.
						e.Pending = tc.stop == "pending" || tc.stop == "queued" && len(term.events) == 3
						e.Waiter = tc.stop == "occupied"
						if tc.stop == "uncertain" {
							f.textErr = ErrInputUnknown
						}
						if len(term.events) == 4 && tc.stop != "submitted" {
							bind(24, now.Add(time.Second), tc.wake)
						}
						return e, nil
					}}}
			ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
			defer cancel()
			got := run.Execute(ctx)
			if got.Outcome != tc.outcome {
				t.Fatalf("outcome = %+v, events = %q", got, term.events)
			}
			if tc.stop == "before switch" {
				if len(term.events) != 0 || got.Outputs["cleared"] != "unconfirmed" || strings.Contains(got.Remedy, "/airc-listen") {
					t.Fatalf("unexpected switch or advice before switch: %+v, events = %q", got, term.events)
				}
				if tc.override != "" && !strings.Contains(got.Reason, "selects "+tc.wake) {
					t.Fatalf("refusal omitted role mode: %+v", got)
				}
				return
			}
			command := "/airc-listen " + tc.wake
			wantEvents := []string{"text /new", "key enter"}
			switch tc.stop {
			case "", "submitted":
				wantEvents = append(wantEvents, "text "+command, "key enter")
			case "queued", "uncertain":
				wantEvents = append(wantEvents, "text "+command)
			}
			if !slices.Equal(term.events, wantEvents) || got.Outputs["cleared"] != "true" || got.Outputs["conversation"] != "replacement" {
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
				wantRemedy := "The replacement is open. No listener request was typed. Widen the view and confirm you are in that conversation. Check airc status space. If the composer is empty and the client is connected with no waiter, consumer or pending delivery, run " + command + " there once. Do not repeat /new."
				if got.Remedy != wantRemedy || !slices.Equal(got.Sent, []string{"text", "enter"}) {
					t.Fatalf("width stop = %+v", got)
				}
			} else if strings.Contains(got.Remedy, "/airc-listen") {
				t.Fatalf("unsafe remedy after %s: %q", tc.stop, got.Remedy)
			}
		})
	}
}
