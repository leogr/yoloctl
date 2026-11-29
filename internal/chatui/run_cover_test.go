package chatui

import (
	"image/color"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/markdownview"
)

func TestChatSelectionSurvivesOtherRedraws(t *testing.T) {
	for _, refresh := range []string{"appearance", "file-link result"} {
		t.Run(refresh, func(t *testing.T) {
			m, _ := readyModel()
			ready := false
			runs := 0
			const line = "box list --space trial"
			m.opts.Commands = func(markdownview.CommandFence) (markdownview.CommandCard, bool) {
				c := markdownview.CommandCard{Line: line, Note: "checking"}
				if ready {
					c.Label = "▶ Run · trial"
					c.Chip = markdownview.Action{Kind: markdownview.IntentRun, Value: line, Extra: markdownview.RunExtra("trial", "d1", "")}
				}
				return c, true
			}
			m.opts.Run = func(markdownview.Action) tea.Cmd { runs++; return nil }
			m.Update(IncomingMsg{Message: Message{ID: "m1", Nick: "Alice", Account: "alice", Text: "[note](notes.md)\n\n```yoloctl\nbox list\n```"}})
			m.View()
			m.pick(messageKey(m.messages[0]))
			m.focus = focusMessages
			actions := m.messageActions()
			for i := 0; i < len(actions) && actions[m.actionIndex].id != "mention"; i++ {
				m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
			}
			if got := m.messageActions()[m.actionIndex].id; got != "mention" {
				t.Fatalf("fixture focus %q, actions %+v", got, actions)
			}
			m.View()
			ready = true
			switch refresh {
			case "appearance":
				m.Update(tea.BackgroundColorMsg{Color: color.Black})
			case "file-link result":
				msg := m.messages[0]
				m.Update(linkAdmissionMsg{view: m.channelView, epoch: m.linkEpoch, key: linkCacheKey{m.name, messageKey(msg), msg.Text}, destinations: []string{"notes.md"}})
			}
			m.View()
			m.Update(commandsChangedMsg{})
			m.View()
			next := m.messageActions()[m.actionIndex].label
			_, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
			drain(m, cmd)
			if runs != 0 {
				t.Fatalf("focused Mention Alice, target answered, focus became %q, Enter requested %d Run", next, runs)
			}
		})
	}
}

func TestChatClearsCoveredCards(t *testing.T) {
	for _, screen := range []string{"Your call", "compact"} {
		t.Run(screen, func(t *testing.T) {
			target := "trial/review · example"
			m, _, _ := runChatModel(t, &target)
			var last []string
			m.shownCards = nil
			m.opts.CommandsShown = func(lines []string) { last = slices.Clone(lines) }
			m.View()
			if len(last) != 1 {
				t.Fatalf("visible control: %v", last)
			}
			switch screen {
			case "Your call":
				if !m.OpenView("on-you") {
					t.Fatal("view not opened")
				}
			case "compact":
				m.Update(tea.WindowSizeMsg{Width: 16, Height: 6})
			}
			frame := m.View().Content
			if strings.Contains(frame, "git status") {
				t.Fatalf("the command is still painted")
			}
			if len(last) != 0 {
				t.Fatalf("card fully covered by %s, observer still has %v", screen, last)
			}
		})
	}
}
