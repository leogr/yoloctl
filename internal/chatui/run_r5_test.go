package chatui

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/markdownview"
)

func TestChatRunGestureDuringResize(t *testing.T) {
	for _, tc := range []struct {
		name                             string
		compact, redraw, repeat, changed bool
	}{
		{"visible repeat", false, true, true, true},
		{"visible repeat before redraw", false, false, true, true},
		{"resize notice with fresh Enter and unchanged targets", true, true, false, false},
		{"resize notice with repeat after refresh", true, true, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := readyModel()
			firstReady := true
			const selected = "box list --space trial"
			m.opts.Commands = func(f markdownview.CommandFence) (markdownview.CommandCard, bool) {
				box := strings.Contains(f.Line, "exec")
				line, title, id, watch := selected, "trial", "", "box:"
				if box {
					line, title, id, watch = "box exec review --space trial -- pwd", "trial/review · aaaaaaaa", strings.Repeat("a", 32), "box:review"
				}
				c := markdownview.CommandCard{Line: line, Watch: watch}
				if !box || firstReady {
					c.Label = "▶ Run · " + title
					c.Chip = markdownview.Action{Kind: markdownview.IntentRun, Value: line, Extra: markdownview.RunExtra(title, strings.Repeat("d", 32), id)}
				}
				return c, true
			}
			var requests []string
			m.opts.Run = func(a markdownview.Action) tea.Cmd { requests = append(requests, a.Value); return nil }
			m.Update(IncomingMsg{Message: Message{ID: "m1", Nick: "Alice", Text: "```yoloctl\nbox exec review -- pwd\n```\n\n```yoloctl\nbox list\n```"}})
			m.View()
			m.pick(messageKey(m.messages[0]))
			for i := 0; i < len(m.messageActions()) && !strings.HasPrefix(m.actionID, "run:"+selected); i++ {
				press(m, tea.KeyTab, 0)
				m.View()
			}
			if !strings.HasPrefix(m.actionID, "run:"+selected) {
				t.Fatal("fixture did not select box list")
			}
			drain(m, press(m, tea.KeyEnter, 0))
			m.View()
			if !slices.Equal(requests, []string{selected}) {
				t.Fatalf("first Enter: %v", requests)
			}
			if tc.compact {
				m.Update(tea.WindowSizeMsg{Width: 16, Height: 6})
				frame := ansi.Strip(m.View().Content)
				if !strings.Contains(frame, "Resize to") || strings.Contains(frame, "Run") {
					t.Fatalf("fixture did not cover the card: %q", frame)
				}
			}
			if tc.changed {
				firstReady = false
				m.Update(commandsChangedMsg{})
			}
			if tc.redraw {
				m.View()
			}
			_, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter, IsRepeat: tc.repeat}))
			drain(m, cmd)
			if len(requests) != 1 {
				t.Fatalf("extra Run after one activation, requested %v", requests)
			}

		})
	}
}

func TestChatPromptAcrossFrames(t *testing.T) {
	target := "trial/review"
	m, _, _ := runChatModel(t, &target)
	m.opts.ConfirmLinks = true
	m.opts.OpenLink = func(string) tea.Cmd { return nil }
	m.Update(IncomingMsg{Message: Message{ID: "url", Text: "https://example.org/steps"}})
	var sets [][]string
	m.shownCards = nil
	m.opts.CommandsShown = func(k []string) { sets = append(sets, slices.Clone(k)) }
	m.View()
	press(m, 'o', tea.ModCtrl)
	m.View()
	for range 8 {
		m.Update(commandsChangedMsg{})
		m.View()
	}
	press(m, tea.KeyEscape, 0)
	m.View()
	if len(sets) != 3 || len(sets[1]) != 0 || !slices.Equal(sets[0], []string{"box:review"}) || !slices.Equal(sets[0], sets[2]) {
		t.Fatalf("watch sets during prompt: %v", sets)
	}
}
