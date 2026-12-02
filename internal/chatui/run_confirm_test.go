package chatui

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/markdownview"
)

// Two identical ⚠ Confirm fences in one message: the popup of the clicked
// one is withdrawn when that card changes, and only then; the other card
// changing, or nothing changing, keeps it.
func TestChatConfirmWithdrawsOnlyForTheClickedCard(t *testing.T) {
	for _, tc := range []struct {
		name     string
		change   int // which fence's target changes: 0 none, 1 the first, 2 the clicked second
		withdraw int
	}{{"nothing changes", 0, 0}, {"the other card changes", 1, 0}, {"the clicked card changes", 2, 1}} {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := readyModel()
			line := "box destroy review --space trial"
			ids := map[int]string{}
			m.opts.Commands = func(f markdownview.CommandFence) (markdownview.CommandCard, bool) {
				if _, ok := ids[f.At]; !ok {
					ids[f.At] = "b1"
				}
				return markdownview.CommandCard{Line: line, Label: "⚠ Confirm · trial/review", Watch: "box:review",
					Chip: markdownview.Action{Kind: markdownview.IntentRun, Value: line, Extra: markdownview.ConfirmExtra("trial/review", "d1", ids[f.At], "container")}}, true
			}
			m.opts.Run = func(markdownview.Action) tea.Cmd { return nil }
			withdrawn := 0
			m.opts.Withdraw = func(int) tea.Cmd { withdrawn++; return nil }
			fence := "```yoloctl\nbox destroy review\n```"
			m.Update(IncomingMsg{Message: Message{ID: "a", Text: "One:\n\n" + fence + "\n\nTwo:\n\n" + fence}})
			m.View()
			chips := m.messageChips(&m.messages[0])
			if len(chips) != 2 {
				t.Fatalf("chips %d", len(chips))
			}
			m.runChipIn(chips[1].act, messageKey(m.messages[0]), chips[1].line)
			if tc.change > 0 {
				var ats []int
				for at := range ids {
					ats = append(ats, at)
				}
				first, second := min(ats[0], ats[1]), max(ats[0], ats[1])
				if tc.change == 1 {
					ids[first] = "b2"
				} else {
					ids[second] = "b2"
				}
				changed := make(chan struct{}, 1)
				changed <- struct{}{}
				m.opts.CommandsChanged = changed
				msg := m.watchCommands()()
				m.opts.CommandsChanged = nil
				m.Update(msg)
			} else {
				m.Update(tea.KeyPressMsg(tea.Key{Code: 'x', Text: "x"}))
			}
			m.View()
			m.Update(tea.KeyPressMsg(tea.Key{Code: 'y', Text: "y"}))
			if withdrawn != tc.withdraw {
				t.Fatalf("withdrawn %d, want %d", withdrawn, tc.withdraw)
			}
		})
	}
}

func TestChatRunAndConfirmDispatchWithoutAnExtraNotice(t *testing.T) {
	for _, a := range []markdownview.Action{
		{Kind: markdownview.IntentRun, Value: "box list --space trial"},
		{Kind: markdownview.IntentRun, Value: "box destroy review --space trial", Extra: markdownview.ConfirmExtra("trial/review", "d1", "b1", "container")},
	} {
		t.Run(a.Value, func(t *testing.T) {
			m, _ := readyModel()
			calls := 0
			m.opts.Run = func(got markdownview.Action) tea.Cmd {
				calls++
				if got != a {
					t.Fatalf("run action = %+v, want %+v", got, a)
				}
				return nil
			}
			m.say(levelWarn, "A relevant warning")
			seq := m.noticeSeq
			m.runChipIn(a, "card", 5)
			if calls != 1 || m.noticeSeq != seq || m.notice != "A relevant warning" {
				t.Fatalf("calls=%d, notice=%q", calls, m.notice)
			}
		})
	}
}
