package chatui

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/markdownview"
)

// an action selected
// by a click is kept by its identity, like one selected with Tab. A message
// with two cards: the person clicks the second card's Run in the footer;
// then the first card's Run appears before it. Enter runs the clicked
// command again, not the one that took its position.
func TestChatFooterClickKeepsTheClickedRun(t *testing.T) {
	m, _ := readyModel()
	const first, second = "box list --space trial", "box exec review --space trial -- pwd"
	firstReady := false
	var ran []string
	m.opts.Commands = func(f markdownview.CommandFence) (markdownview.CommandCard, bool) {
		line, target := second, "trial/review · 4f2a91c0"
		if strings.HasPrefix(f.Line, "box list") {
			line, target = first, "trial"
			if !firstReady {
				return markdownview.CommandCard{Line: line, Note: "trial: checking…"}, true
			}
		}
		return markdownview.CommandCard{Line: line, Label: "▶ Run · " + target,
			Chip: markdownview.Action{Kind: markdownview.IntentRun, Value: line, Extra: markdownview.RunExtra(target, "d1", "")}}, true
	}
	m.opts.Run = func(a markdownview.Action) tea.Cmd { ran = append(ran, a.Value); return nil }
	m.Update(tea.WindowSizeMsg{Width: 150, Height: 30})
	m.Update(IncomingMsg{Message: Message{ID: "m1", Nick: "Alice", Account: "alice", Text: "```yoloctl\nbox list\n```\n\nthen\n\n```yoloctl\nbox exec review -- pwd\n```"}})
	m.View()
	m.pick(messageKey(m.messages[0]))
	m.focus = focusMessages
	m.View()
	var button hit
	for _, h := range m.hits {
		if h.area == hitFooter && strings.HasPrefix(h.id, "run:"+second) {
			button = h
		}
	}
	if button.id == "" {
		t.Fatalf("fixture: no footer Run for the second card; hits %+v", m.hits)
	}
	point := tea.Mouse{X: button.x0 + 1, Y: button.y, Button: tea.MouseLeft}
	m.Update(tea.MouseClickMsg(point))
	_, cmd := m.Update(tea.MouseReleaseMsg(point))
	drain(m, cmd)
	if !slices.Equal(ran, []string{second}) || m.focus != focusMessages {
		t.Fatalf("fixture: the click ran %v, focus on the message %v", ran, m.focus == focusMessages)
	}
	firstReady = true // the first card's Run appears, before the clicked one
	m.Update(commandsChangedMsg{})
	m.View()
	_, cmd = m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	drain(m, cmd)
	if !slices.Equal(ran, []string{second, second}) {
		t.Fatalf("after the first card's Run appeared, Enter ran %q; the person had clicked %q", ran[len(ran)-1], second)
	}
}
