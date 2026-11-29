package chatui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/markdownview"
)

// fails on r5 in the
// case without a frame, passes once the repeat check resolves the selection first. "A held Enter shows a file
// once: its repeats are consumed" (model.go) is decided on the selected
// action's position before that position is resolved by its ID. A message
// with two cards, the second card's Run selected with Tab; the first card's
// Run goes away (its box stopped) and, before the next frame is drawn, a
// repeat of a held Enter arrives. Is the repeat consumed?
func TestChatHeldEnterRunsOnce(t *testing.T) {
	for _, drawn := range []bool{true, false} {
		m, _ := readyModel()
		const first, second = "box list --space trial", "box exec review --space trial -- pwd"
		firstReady := true
		var ran []string
		m.opts.Commands = func(f markdownview.CommandFence) (markdownview.CommandCard, bool) {
			line, target := second, "trial/review · 4f2a91c0"
			if strings.HasPrefix(f.Line, "box list") {
				line, target = first, "trial"
				if !firstReady {
					return markdownview.CommandCard{Line: line, Note: "space trial is not running"}, true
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
		for i := 0; i < 12 && !strings.HasPrefix(m.messageActions()[m.actionIndex].id, "run:"+second); i++ {
			m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
		}
		if id := m.messageActions()[m.actionIndex].id; !strings.HasPrefix(id, "run:"+second) {
			t.Fatalf("fixture: selected %q", id)
		}
		m.View()
		firstReady = false // the first card's box stopped: its Run goes away
		m.Update(commandsChangedMsg{})
		if drawn {
			m.View()
		}
		_, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter, IsRepeat: true}))
		drain(m, cmd)
		if len(ran) != 0 {
			t.Errorf("the first card's Run went away (a frame drawn in between: %v): a repeat of a held Enter ran %v, want nothing", drawn, ran)
		}
	}
}

// After a held Enter, a fresh press acts again: holding ends with the next
// press that is not a repeat.
func TestChatFreshEnterAfterAHeldRun(t *testing.T) {
	target := "trial/review · 4f2a91c0"
	m, _, runs := runChatModel(t, &target)
	m.pick(messageKey(m.messages[0]))
	m.focus = focusMessages
	for i := 0; i < len(m.messageActions()) && !strings.HasPrefix(m.messageActions()[m.actionIndex].id, "run:"); i++ {
		m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	}
	press := func(repeat bool) {
		_, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter, IsRepeat: repeat}))
		drain(m, cmd)
		m.View()
	}
	press(false)
	press(true)
	press(true)
	if len(*runs) != 1 {
		t.Fatalf("a held Enter ran %d times", len(*runs))
	}
	press(false)
	if len(*runs) != 2 {
		t.Fatalf("a fresh press after holding ran %d times in all, want 2", len(*runs))
	}
	// Any fresh key ends the hold, so a later held Enter elsewhere (the
	// composer) is not swallowed.
	press(true)
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	if m.enterHeld {
		t.Fatal("a fresh key did not end the held Enter")
	}
}
