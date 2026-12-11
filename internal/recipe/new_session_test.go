package recipe

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestNewSessionRequiresFreshConversationAndLiveBinding(t *testing.T) {
	now := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
	old := NewSessionForeground{ID: "previous", Directory: "/work"}
	fresh := NewSessionForeground{ID: "next", Directory: "/work"}
	previous := NewSessionConsumer{Kind: "subscribe", PID: 50, Since: now.Add(-time.Hour), Wake: "mentions"}
	next := NewSessionConsumer{Kind: "subscribe", PID: 51, Since: now.Add(time.Second), Wake: "mentions"}
	proof := newSessionProof{old: old, consumer: previous, checkedAt: now, kind: "subscribe", wake: "mentions"}

	for _, tt := range []struct {
		name       string
		foreground NewSessionForeground
		owner      NewSessionForeground
		consumer   NewSessionConsumer
		ownerPID   int
		connected  bool
		want       bool
	}{
		{"old foreground", old, old, previous, 50, true, false},
		{"fresh but unarmed", fresh, NewSessionForeground{}, NewSessionConsumer{}, 0, true, false},
		{"old listener still registered", fresh, old, previous, 50, true, false},
		{"second listener belongs to previous root", fresh, old, next, 51, true, false},
		{"second listener belongs to another workspace", fresh, NewSessionForeground{ID: "next", Directory: "/elsewhere"}, next, 51, true, false},
		{"live PID disagrees with adapter", fresh, fresh, next, 52, true, false},
		{"disconnected", fresh, fresh, next, 51, false, false},
		{"same registration now claiming new root", fresh, fresh, previous, 50, true, false},
		{"wrong wake", fresh, fresh, NewSessionConsumer{Kind: "subscribe", PID: 51, Since: next.Since, Wake: "all"}, 51, true, false},
		{"wrong kind", fresh, fresh, NewSessionConsumer{Kind: "wait", PID: 51, Since: next.Since, Wake: "mentions"}, 51, true, false},
		{"fresh binding", fresh, fresh, next, 51, true, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			evidence := NewSessionEvidence{
				Foreground: tt.foreground,
				Binding:    NewSessionBinding{Foreground: tt.owner, PID: tt.ownerPID, Since: tt.consumer.Since},
				Consumer:   tt.consumer,
				Connected:  tt.connected,
				StatusRead: true,
			}
			if got := proof.armed(fresh, evidence); got != tt.want {
				t.Fatalf("armed = %t, want %t", got, tt.want)
			}
		})
	}
}

func TestNewSessionOwnershipRequiresTheLiveRegistration(t *testing.T) {
	now := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
	old := NewSessionForeground{ID: "old", Directory: "/work"}
	consumer := NewSessionConsumer{Kind: "wait", PID: 50, Since: now.Add(-time.Hour), Wake: "mentions"}
	before := NewSessionEvidence{
		Foreground: old,
		Binding:    NewSessionBinding{Foreground: old, PID: 50, Since: consumer.Since},
		Consumer:   consumer,
		Connected:  true,
		StatusRead: true,
	}
	if !before.ownsConsumer() {
		t.Fatal("proved old listener should be eligible for release")
	}
	before.Binding.PID++
	if before.ownsConsumer() {
		t.Fatal("live PID owned by another consumer must not be released")
	}
	before.Binding = NewSessionBinding{Foreground: NewSessionForeground{ID: old.ID, Directory: "/other"}, PID: 50, Since: consumer.Since}
	if before.ownsConsumer() {
		t.Fatal("same root ID in another workspace must not authorize release")
	}
	before.Binding = NewSessionBinding{Foreground: old, PID: 50, Since: consumer.Since}
	before.StatusRead = false
	if before.ownsConsumer() {
		t.Fatal("adapter record alone must not authorize release")
	}
}

func TestNewSessionTracksTheNewRunAndNeverRepeatsRestart(t *testing.T) {
	item, err := Lookup("new-session")
	if err != nil {
		t.Fatal(err)
	}
	r, err := ParseRecipe(item.Raw)
	if err != nil {
		t.Fatal(err)
	}
	report := Check(r)
	for _, agent := range []string{"claude", "codex", "opencode", "agy"} {
		got := reportFor(report, agent)
		if !report.Valid() || len(got.Refused) != 0 || got.Bound.Commands[newSessionRestartCommand] != 1 {
			t.Fatalf("check %s: %+v", agent, report)
		}
	}
	pi := reportFor(report, "pi")
	if len(pi.Refused) != 0 || pi.Bound.Commands[newSessionRestartCommand] != 0 || pi.Bound.Enters != 2 {
		t.Fatalf("check Pi = %+v", pi)
	}
	now := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
	old := NewSessionForeground{ID: "previous"}
	fresh := NewSessionForeground{ID: "next"}
	previous := NewSessionConsumer{Kind: "subscribe", PID: 50, Since: now.Add(-time.Hour), Wake: "mentions"}
	next := NewSessionConsumer{Kind: "subscribe", PID: 51, Since: now.Add(time.Second), Wake: "mentions"}
	for _, tt := range []struct {
		name     string
		tracked  bool
		pending  bool
		fail     bool
		oldPeer  bool
		stale    bool
		want     string
		restarts int
		cleared  string
	}{
		{name: "armed A to armed B", tracked: true, want: OutcomeOK, restarts: 1, cleared: "true"},
		{name: "untracked refuses before restart", want: OutcomeNeedsHuman, cleared: "unconfirmed"},
		{name: "pending refuses before restart", tracked: true, pending: true, want: OutcomeNeedsHuman, cleared: "unconfirmed"},
		{name: "peer input during preflight", tracked: true, oldPeer: true, want: OutcomeNeedsHuman, cleared: "unconfirmed"},
		{name: "unknown restart is not repeated", tracked: true, fail: true, want: OutcomeUnconfirmed, restarts: 1, cleared: "unconfirmed"},
		{name: "stale binding leaves B open", tracked: true, stale: true, want: OutcomeUnconfirmed, restarts: 1, cleared: "true"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			oldTerm := newFakeAgent(t, claudeFrame(promptLine))
			oldTerm.frame.LastNonFocus = 27
			newTerm := newFakeAgent(t, claudeFrame(promptLine))
			restarts := 0
			reads := 0
			run := Run{Recipe: r, Inputs: map[string]string{"wake": ""}, Box: Box{
				Fields: map[string]string{"agent": "claude"}, Terminal: oldTerm,
				RestartNewSession: func(_ context.Context, proof NewSessionRestartProof) (Terminal, error) {
					restarts++
					if proof.Enrollment != "enrolled" || proof.LastNonFocus != 27 {
						t.Fatalf("restart proof = %+v", proof)
					}
					if tt.fail {
						return nil, ErrExecUnknown
					}
					return newTerm, nil
				},
				NewSession: func(context.Context, string) (NewSessionEvidence, error) {
					reads++
					e := NewSessionEvidence{StatusRead: true, Connected: true, Enrollment: "enrolled", ReadAt: now,
						Kind: "subscribe", Wake: "mentions", CanRestart: tt.tracked, Remedy: "inspect in the current conversation"}
					if restarts == 0 {
						if tt.oldPeer && reads == 2 {
							oldTerm.frame.PeerRevision++
						}
						e.Foreground, e.Consumer, e.Pending = old, previous, tt.pending
						return e, nil
					}
					e.Foreground, e.ForegroundAt = fresh, now.Add(time.Second)
					e.Consumer = next
					e.Binding = NewSessionBinding{Foreground: fresh, PID: next.PID, Since: next.Since}
					if tt.stale {
						e.Consumer = previous
						e.Binding = NewSessionBinding{Foreground: old, PID: previous.PID, Since: previous.Since}
					}
					return e, nil
				},
			}}
			ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
			defer cancel()
			got := run.Execute(ctx)
			if got.Outcome != tt.want || restarts != tt.restarts || got.Outputs["cleared"] != tt.cleared ||
				len(oldTerm.events) != 0 || len(newTerm.events) != 0 {
				t.Fatalf("result = %+v, restarts = %d, old/new keys = %q / %q", got, restarts, oldTerm.events, newTerm.events)
			}
			if tt.cleared == "true" && got.Outputs["conversation"] != fresh.ID {
				t.Fatalf("partial result lost the new conversation: %+v", got)
			}
		})
	}
}

type newSessionKickoffTerminal struct {
	*codexCompactTestTerminal
	idle  Frame
	armed bool
}

func (term *newSessionKickoffTerminal) Key(ctx context.Context, name string) error {
	if name == "enter" && term.events[len(term.events)-1] != "text /status" {
		term.events = append(term.events, "key enter")
		term.armed = true
		term.queue = append(term.queue, term.idle)
		return nil
	}
	return term.codexCompactTestTerminal.Key(ctx, name)
}

func TestNewSessionKickoffFitsTheDefaultHolder(t *testing.T) {
	const old = "01a26284-af51-72f3-9f53-1b01fcf299f7"
	const fresh = "01a2628b-d0ec-7ab4-b4b2-0e305274b0ee"
	const cols = 80
	now := time.Now()
	for _, tt := range []struct {
		name, agent string
		bordered    bool
		draftChange func(*Frame)
	}{
		{name: "codex", agent: "codex"},
		{name: "codex-reflow", agent: "codex", bordered: true},
		{name: "codex-reflow-with-peer", agent: "codex", bordered: true, draftChange: func(f *Frame) {
			f.PeerRevision++
		}},
		{name: "codex-reflow-without-border", agent: "codex", bordered: true, draftChange: func(f *Frame) {
			f.Lines[f.CursorRow+1] = ""
		}},
		{name: "agy", agent: "agy"},
	} {
		for _, wake := range []string{"mentions", "messages", "all"} {
			t.Run(tt.name+"/"+wake, func(t *testing.T) {
				agent := tt.agent
				idle := codexCompactFrame("› Ask Codex to do anything", "")
				prompt, kind := "› ", "subscribe"
				if agent == "agy" {
					idle = Frame{Rows: 4, Lines: []string{"? for shortcuts", "────────", ">", "────────"}, CursorRow: 2, CursorCol: 2}
					prompt, kind = "> ", "wait"
				}
				idle.Cols = cols
				terminal := func(start Frame, ids ...string) *newSessionKickoffTerminal {
					term := &newSessionKickoffTerminal{
						codexCompactTestTerminal: &codexCompactTestTerminal{
							fakeAgent: newFakeAgent(t, start), threadIDs: ids,
							cols: cols, footer: "  ←/→ tabs · ↑/↓/j/k select · c copy all · esc close",
						},
						idle: start,
					}
					term.onText = func(acting *fakeAgent, text string) []Frame {
						f := acting.frame
						f.Lines = slices.Clone(f.Lines)
						if f.Rows == 24 {
							// Codex 0.177.0 removes the shortcut footer while
							// drafting and moves both composer borders down.
							copy(f.Lines[21:], f.Lines[20:23])
							f.Lines[20] = ""
							f.CursorRow++
						}
						f.Lines[f.CursorRow] = prompt + text
						f.CursorCol += len(text)
						if f.Rows == 24 && tt.draftChange != nil {
							tt.draftChange(&f)
						}
						return []Frame{f}
					}
					return term
				}
				replacement := idle
				if tt.bordered {
					replacement = Frame{Rows: 24, Cols: cols, CursorRow: 21, CursorCol: 2, Lines: make([]string, 24)}
					replacement.Lines[20] = strings.Repeat("─", cols)
					replacement.Lines[21] = "› Ask Codex to do anything"
					replacement.Lines[22] = replacement.Lines[20]
					replacement.Lines[23] = "  ? for shortcuts"
				}
				a, b := terminal(idle, old), terminal(replacement, fresh, fresh)
				restarts := 0
				run := Run{Recipe: builtinRecipe(t, "new-session"), Inputs: map[string]string{"wake": wake}, Box: Box{
					Fields: map[string]string{"agent": agent}, Terminal: a,
					RestartNewSession: func(context.Context, NewSessionRestartProof) (Terminal, error) {
						restarts++
						return b, nil
					},
					NewSession: func(_ context.Context, id string) (NewSessionEvidence, error) {
						e := NewSessionEvidence{StatusRead: true, Connected: true, Enrollment: "enrolled", ReadAt: now,
							Kind: kind, Wake: wake, CanRestart: true, Foreground: NewSessionForeground{ID: old}}
						if restarts == 0 {
							if agent == "codex" && id != old {
								t.Fatalf("old foreground = %q", id)
							}
							return e, nil
						}
						if agent == "codex" && id != fresh && id != "" {
							t.Fatalf("new foreground = %q", id)
						}
						e.Foreground, e.ForegroundAt = NewSessionForeground{ID: fresh}, now.Add(time.Second)
						if b.armed {
							e.Consumer = NewSessionConsumer{Kind: kind, PID: 50, Since: now.Add(time.Second), Wake: wake}
							e.Binding = NewSessionBinding{Foreground: e.Foreground, PID: 50, Since: e.Consumer.Since}
						}
						return e, nil
					},
				}}
				ctx, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()
				got := run.Execute(ctx)
				if tt.draftChange != nil {
					if got.Outcome != OutcomeNeedsHuman || restarts != 1 || !slices.Equal(b.events, []string{"text /status"}) {
						t.Fatalf("unsafe draft was not refused: %+v, restarts = %d, keys = %q", got, restarts, b.events)
					}
					return
				}
				var kickoff []string
				for _, event := range b.events {
					if strings.HasPrefix(event, "text ") && event != "text /status" {
						kickoff = append(kickoff, event)
					}
				}
				if got.Outcome != OutcomeOK || restarts != 1 || len(kickoff) != 1 || !b.armed ||
					agent == "codex" && b.status != 2 {
					t.Fatalf("result = %+v, restarts = %d, keys = %q", got, restarts, b.events)
				}
				if agent == "agy" && !strings.Contains(kickoff[0], "airc wait space --deliver --wake "+wake) {
					t.Fatalf("kickoff does not request the verified waiter: %q", kickoff)
				}
			})
		}
	}
}
