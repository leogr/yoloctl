package chatui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/markdownview"
)

func TestChatFooterRunKeepsTheBoxPressed(t *testing.T) {
	for _, change := range []bool{false, true} {
		id := "11111111111111111111111111111111"
		m, _, activations := runChatModel(t, &id)
		m.opts.Commands = func(markdownview.CommandFence) (markdownview.CommandCard, bool) {
			label := "trial/review · " + id[:8]
			return markdownview.CommandCard{Line: chatRunLine, Label: "▶ Run · " + label, Chip: markdownview.Action{Kind: markdownview.IntentRun, Value: chatRunLine, Extra: markdownview.RunExtra(label, "disk", id)}}, true
		}
		m.Update(commandsChangedMsg{})
		m.Update(tea.WindowSizeMsg{Width: 150, Height: 24})
		m.pick(messageKey(m.messages[0]))
		m.focus = focusMessages
		m.View()
		var button hit
		for _, h := range m.hits {
			if h.area == hitFooter && strings.HasPrefix(h.id, "run:"+chatRunLine) {
				button = h
				break
			}
		}
		if button.id == "" {
			t.Fatal("fixture could not find the painted footer Run button")
		}
		point := tea.Mouse{X: button.x0 + 1, Y: button.y, Button: tea.MouseLeft}
		m.Update(tea.MouseClickMsg(point))
		if change {
			id = "22222222222222222222222222222222"
		}
		m.Update(commandsChangedMsg{})
		m.View()
		_, cmd := m.Update(tea.MouseReleaseMsg(point))
		drain(m, cmd)
		want := 1
		if change {
			want = 0
		}
		if got := len(*activations); got != want {
			t.Fatalf("replaced=%v: %d recorded actions, want %d; received %+v", change, got, want, *activations)
		}
	}
}
