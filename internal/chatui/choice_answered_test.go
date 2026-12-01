package chatui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

func assertAnsweredChoices(t *testing.T, m *Model, chosen string) {
	t.Helper()
	frame := m.View().Content
	for _, label := range []string{"Yes", "No"} {
		style := spaceview.DialogButtonStyle(m.theme, label == chosen, label != chosen)
		if !strings.Contains(frame, spaceview.StyleText(" "+label+" ", style)) {
			t.Fatalf("wrong answer face for %q:\n%s", label, frame)
		}
		x, y := screenCell(t, m, " "+label+" ")
		for _, span := range m.replyButtons {
			if span.y == y && span.x0 <= x+1 && x+1 < span.x1 {
				t.Fatalf("answered choice %q still has a reply hit: %+v", label, span)
			}
		}
		runCmd(click(m, x+1, y))
	}
}

func TestAnsweredChoicesReconcileLiveAndReloadedReplies(t *testing.T) {
	for _, name := range []string{"live", "reloaded"} {
		t.Run(name, func(t *testing.T) {
			m, sends := yourCallModel(t)
			q := Message{ID: "q", Channel: "#space", Account: "sol", Nick: "sol", Text: question("human", "Go?"), Time: t0}
			own := Message{ID: "own", Channel: "#space", Account: "mh", Nick: "another-client", ReplyTo: "q", Text: "No", Time: t0.Add(time.Minute)}
			other := Message{ID: "other", Channel: "#space", Account: "peer", Nick: "human", ReplyTo: "q", Text: "Yes"}
			if name == "live" {
				m.Update(IncomingMsg{Message: q})
				m.Update(IncomingMsg{Message: other})
				view(m)
				if !m.replyButtonDrawn(action{Kind: actChoice, Value: "Yes", Extra: messageKey(q)}) {
					t.Fatal("another account answering under the same nick disabled the question")
				}
				m.Update(IncomingMsg{Message: own})
			} else {
				own.Replay, q.Replay = true, true
				m.Update(IncomingMsg{Message: own})
				m.Update(IncomingMsg{Message: q})
			}
			// A later freeform reply does not replace the first choice.
			m.Update(IncomingMsg{Message: Message{ID: "followup", Channel: "#space", Account: "mh", ReplyTo: "q", Text: "Please add detail.", Time: t0.Add(2 * time.Minute)}})
			assertAnsweredChoices(t, m, "No")
			m.selectLoaded("q")
			for _, a := range m.messageFocusActions() {
				if strings.HasPrefix(a.id, choiceActionPrefix) && a.id != choiceActionPrefix {
					t.Fatalf("answered choice %q can still take keyboard focus", a.id)
				}
			}
			clickChip(t, m, writeReplyLabel)
			if len(*sends) != 0 || m.replyTo != "q" || m.Draft() != "" || m.View().Cursor == nil {
				t.Fatalf("answered question should allow a new written reply: sends %v, target %q", *sends, m.replyTo)
			}
		})
	}
}

func TestAnsweredChoicesKeepAnOpenYourCallDetail(t *testing.T) {
	for _, tc := range []struct {
		name  string
		width int
	}{{"narrow", 40}, {"split", 120}} {
		t.Run(tc.name, func(t *testing.T) {
			m, sends := yourCallModel(t)
			m.Update(tea.WindowSizeMsg{Width: tc.width, Height: 30})
			arriveIn(m, "#build", "q", "sol", "sol", question("human", "Go?"), t0)
			m.openYourCall()
			view(m)
			if !m.yourCallSplit() {
				press(m, tea.KeyEnter, 0)
			}
			x, y := screenCell(t, m, " Yes ")
			m.Update(tea.MouseClickMsg{X: x + 1, Y: y, Button: tea.MouseLeft})
			m.Update(IncomingMsg{Message: Message{ID: "own", Channel: "#build", Account: "mh", ReplyTo: "q", Text: "No", Time: t0.Add(time.Minute)}})
			runCmd(m.yourCallRelease(x+1, y))
			runCmd(press(m, tea.KeyEnter, 0))
			assertAnsweredChoices(t, m, "No")
			if count := m.yourCallCount(); count != 0 {
				t.Fatalf("answered question counted as a pending request: %d", count)
			}
			x, y = screenCell(t, m, " Write a reply ")
			runCmd(click(m, x+1, y))
			if len(*sends) != 0 || m.yourCall != nil || m.name != "#build" || m.replyTo != "q" || m.View().Cursor == nil {
				t.Fatalf("reply did not open the question's composer: channel %q, target %q, sends %+v", m.name, m.replyTo, *sends)
			}
		})
	}
}

func TestAnsweredChoicesUseReceiptFromTheSendingAccount(t *testing.T) {
	for _, tc := range []struct {
		name        string
		change      SessionMsg
		changeFirst bool
	}{
		{name: "same account"},
		{name: "switch account", change: SessionMsg{Account: "another-account"}},
		{name: "switch before receipt", change: SessionMsg{Account: "another-account"}, changeFirst: true},
		{name: "switch room", change: SessionMsg{RoomID: "room-b"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, sends := yourCallModel(t)
			m.Update(SessionMsg{Account: "mh", RoomID: "room-a"})
			arriveIn(m, "#space", "q", "sol", "sol", question("human", "Go?"), t0)
			clickChip(t, m, "No")
			if len(*sends) != 1 {
				t.Fatal("expected a pending choice reply")
			}
			if tc.changeFirst {
				m.Update(tc.change)
			}
			m.Update(DeliveryMsg{ID: (*sends)[0].ID, MessageID: "answer", State: Confirmed})
			if tc.change.Account != "" || tc.change.RoomID != "" {
				if !tc.changeFirst {
					m.Update(tc.change)
				}
				view(m)
				if !m.replyButtonDrawn(action{Kind: actChoice, Value: "Yes", Extra: messageKey(Message{ID: "q"})}) {
					t.Fatal("the receipt disabled another account or room's choices")
				}
				m.Update(SessionMsg{Account: "mh", RoomID: "room-a"})
			}
			assertAnsweredChoices(t, m, "No")
			if len(*sends) != 1 {
				t.Fatalf("another choice sent after the receipt: %v", *sends)
			}
		})
	}
}

func TestAnsweredChoicesSurviveAJumpAfterEviction(t *testing.T) {
	r := newJumpRig(t, "#space")
	m := r.m
	m.Update(SessionMsg{Account: "mh", Nick: "human"})
	var sends []Outgoing
	m.opts.Send = func(out Outgoing) tea.Cmd { sends = append(sends, out); return nil }
	q := Message{ID: mid(25), Channel: "#space", Account: "sol", Nick: "sol", Text: question("human", "Go?"), Time: t0}
	answer := Message{ID: mid(65), Channel: "#space", Account: "mh", Nick: "human", Text: "No", ReplyTo: q.ID, Time: t0.Add(time.Minute)}
	m.Update(IncomingMsg{Message: q})
	m.Update(IncomingMsg{Message: answer})
	assertAnsweredChoices(t, m, "No")
	r.arrive("#space", 100, 370)
	if m.holds(q.ID) || m.holds(answer.ID) {
		t.Fatal("setup did not evict the question and its answer")
	}
	r.jump(q.ID, "#space", append([]Message{q}, msgs("#space", 26, 48)...))
	assertAnsweredChoices(t, m, "No")
	if len(sends) != 0 {
		t.Fatalf("reopened question sent a duplicate: %v", sends)
	}
}

func TestAnsweredChoicesUseTheMatchedPreviewInItsChannel(t *testing.T) {
	for _, tc := range []struct {
		name, channel, account, id string
		answered                   bool
	}{
		{"own reply", "#space", "mh", refTarget, true},
		{"peer reply", "#space", "peer", refTarget, false},
		{"own reply in another channel", "#build", "mh", refTarget, true},
		{"different record", "#space", "mh", refMissing, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, sends := yourCallModel(t)
			var fetches []HistoryRequest
			m.opts.FetchReference = func(r HistoryRequest) tea.Cmd { fetches = append(fetches, r); return nil }
			arriveIn(m, tc.channel, "q", "sol", "sol", question("human", "Go?"), t0)
			arriveIn(m, "#space", "link", "sol", "sol", "Earlier answer: "+sharedTarget, t0.Add(2*time.Minute))
			if len(fetches) != 1 || fetches[0].Channel != "#space" {
				t.Fatalf("first preview request: %+v", fetches)
			}
			wantFetches := 1
			if tc.channel != "#space" {
				m.Update(ReferenceLookupMsg{ID: fetches[0].ID, Channel: "#space"})
				wantFetches++
			}
			if len(fetches) != wantFetches || fetches[wantFetches-1].Channel != tc.channel {
				t.Fatalf("preview requests: %+v", fetches)
			}
			req := fetches[wantFetches-1]
			m.Update(ReferenceLookupMsg{ID: req.ID, Channel: req.Channel, Message: Message{
				ID: tc.id, Channel: tc.channel, Account: tc.account, Nick: "respondent", Text: "No",
				ReplyTo: "q", Time: t0.Add(time.Minute),
			}})
			if got := strings.Contains(view(m), "respondent: No"); got != (tc.id == refTarget) {
				t.Fatalf("preview shown = %v:\n%s", got, view(m))
			}
			if len(fetches) != wantFetches || m.views[tc.channel].holds(tc.id) {
				t.Fatalf("the lookup was repeated or inserted into the transcript: %+v", fetches)
			}
			if count := m.yourCallCount(); (count == 0) != tc.answered {
				t.Fatalf("Your call has %d pending requests", count)
			}
			m.switchTo(tc.channel)
			if tc.answered {
				assertAnsweredChoices(t, m, "No")
				if len(*sends) != 0 {
					t.Fatalf("a choice sent after the preview confirmed the reply: %+v", *sends)
				}
			} else {
				clickChip(t, m, "Yes")
				if len(*sends) != 1 || (*sends)[0].ReplyTo != "q" {
					t.Fatalf("the unanswered question could not be answered: %+v", *sends)
				}
			}
		})
	}
}
