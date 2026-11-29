package chatui

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/markdownview"
)

// Check both dimensions separately, then restore the pane and exercise a
// deliberate keyboard activation with the original selection still focused.
func TestChatReturningToVisibleChat(t *testing.T) {
	for _, size := range []tea.WindowSizeMsg{{Width: 19, Height: 24}, {Width: 80, Height: 6}, {Width: 16, Height: 6}} {
		target := "trial/review · 4f2a91c0"
		m, _, runs := runChatModel(t, &target)
		m.pick(messageKey(m.messages[0]))
		for i := 0; i < len(m.messageActions()) && !strings.HasPrefix(m.actionID, "run:"); i++ {
			press(m, tea.KeyTab, 0)
			m.View()
		}
		if !strings.HasPrefix(m.actionID, "run:") {
			t.Fatal("fixture: no Run selected")
		}
		m.Update(size)
		if frame := ansi.Strip(m.View().Content); !strings.Contains(frame, "Resize to") || strings.Contains(frame, "git status") {
			t.Fatalf("fixture did not cover command at %v: %q", size, frame)
		}
		drain(m, press(m, tea.KeyEnter, 0))
		m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
		frame := ansi.Strip(m.View().Content)
		if !strings.Contains(frame, "git status") {
			t.Fatalf("fixture did not restore command at %v", size)
		}
		for i := 0; i < len(m.messageActions()) && !strings.HasPrefix(m.actionID, "run:"); i++ {
			press(m, tea.KeyTab, 0)
			m.View()
		}
		drain(m, press(m, tea.KeyEnter, 0))
		_, repeat := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter, IsRepeat: true}))
		drain(m, repeat)
		got := []string{}
		for _, r := range *runs {
			got = append(got, r.Value)
		}
		if !slices.Equal(got, []string{chatRunLine}) {
			t.Fatalf("size %v: compact Enter then visible Enter and repeat produced %v", size, got)
		}
	}
}

// Keep the physical key down as an observation either preserves the original
// Run or replaces its target and retires that action.
func TestChatHeldEnterWithAnExistingDraft(t *testing.T) {
	for _, outcome := range []string{"same target", "stopped", "new declaration"} {
		t.Run(outcome, func(t *testing.T) {
			m, sends := readyModel()
			currentID := strings.Repeat("a", 32)
			running := true
			m.opts.Commands = func(f markdownview.CommandFence) (markdownview.CommandCard, bool) {
				card := markdownview.CommandCard{Line: chatRunLine, Watch: "box:review"}
				if !running {
					card.Note = "trial/review is stopped"
					return card, true
				}
				title := "trial/review · " + currentID[:8]
				card.Label = "▶ Run · " + title
				card.Chip = markdownview.Action{Kind: markdownview.IntentRun, Value: card.Line, Extra: markdownview.RunExtra(title, strings.Repeat("d", 32), currentID)}
				return card, true
			}
			var runs []markdownview.Action
			m.opts.Run = func(a markdownview.Action) tea.Cmd { runs = append(runs, a); return nil }
			m.Update(IncomingMsg{Message: Message{ID: "a", Nick: "Alice", Text: "```yoloctl\nbox exec review -- git status --short\n```"}})
			m.View()
			if err := m.SetDraft("unfinished note"); err != nil {
				t.Fatal(err)
			}
			m.pick(messageKey(m.messages[0]))
			for i := 0; i < len(m.messageActions()) && !strings.HasPrefix(m.actionID, "run:"); i++ {
				press(m, tea.KeyTab, 0)
				m.View()
			}
			if !strings.HasPrefix(m.actionID, "run:") {
				t.Fatal("Run never selected")
			}
			drain(m, press(m, tea.KeyEnter, 0))
			m.View()
			if len(runs) != 1 || len(*sends) != 0 || m.Draft() != "unfinished note" {
				t.Fatal("initial gesture did not issue only the Run")
			}
			switch outcome {
			case "stopped":
				running = false
			case "new declaration":
				currentID = strings.Repeat("b", 32)
			}
			m.Update(commandsChangedMsg{})
			m.View()
			for range 2 {
				_, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter, IsRepeat: true}))
				drain(m, cmd)
				m.View()
			}
			if len(runs) != 1 || len(*sends) != 0 || m.Draft() != "unfinished note" || m.replyTo != "" {
				t.Fatalf("one held Enter, %d Run request(s), %d outgoing chat message(s), reply target %q, draft %q, outgoing %+v", len(runs), len(*sends), m.replyTo, m.Draft(), *sends)
			}
		})
	}
}
