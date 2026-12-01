package chatui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/markdownview"
)

const chatRunLine = "box exec review --space trial -- git status --short"

// runChatModel shows one message with a ▶ Run card whose chip names
// *target; runs collects each chip the view asks to run.
func runChatModel(t *testing.T, target *string) (*Model, *[]Outgoing, *[]markdownview.Action) {
	t.Helper()
	m, sends := readyModel()
	m.opts.Commands = func(markdownview.CommandFence) (markdownview.CommandCard, bool) {
		return markdownview.CommandCard{Line: chatRunLine, Label: "▶ Run · " + *target, Watch: "box:review",
			Chip: markdownview.Action{Kind: markdownview.IntentRun, Value: chatRunLine, Extra: markdownview.RunExtra(*target, "d1", "b1")}}, true
	}
	var runs []markdownview.Action
	m.opts.Run = func(a markdownview.Action) tea.Cmd {
		return func() tea.Msg { runs = append(runs, a); return nil }
	}
	m.Update(IncomingMsg{Message: Message{ID: "a", Text: "Check:\n\n```yoloctl\nbox exec review -- git status --short\n```"}})
	m.View()
	return m, sends, &runs
}

func runChipAt(m *Model) (x, y int, chip action) {
	for i, row := range m.lastTranscript {
		col := 0
		for _, run := range row.runs {
			if run.Act.Kind == markdownview.IntentRun {
				return m.layout.transcriptX + col, m.layout.bodyTop + i - m.scroll, run.Act
			}
			col += m.widthMethod.StringWidth(run.Text)
		}
	}
	return -1, -1, action{}
}

func TestChatRunChipFromTheKeyboard(t *testing.T) {
	target := "trial/review · 4f2a91c0"
	m, sends, runs := runChatModel(t, &target)
	// Enter in the input sends the draft and never runs a chip.
	if err := m.SetDraft("box exec review -- ls"); err != nil {
		t.Fatal(err)
	}
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if len(*runs) != 0 || len(*sends) != 1 {
		t.Fatalf("Enter in the input: ran %d, sent %d", len(*runs), len(*sends))
	}
	m.Update(IncomingMsg{Message: Message{ID: "a", Text: "Check:\n\n```yoloctl\nbox exec review -- git status --short\n```"}})
	m.View()
	m.pick(messageKey(m.messages[0]))
	i := -1
	for k, a := range m.messageActions() {
		if strings.HasPrefix(a.id, "run:"+chatRunLine) && a.label == "▶ Run · "+target {
			i = k
		}
	}
	if i < 0 {
		t.Fatalf("no Run action in %+v", m.messageActions())
	}
	m.focus, m.actionIndex = focusMessages, i
	if !strings.Contains(squeezed(m.View().Content), squeezed("▶ "+chatRunLine+" · runs in "+target)) {
		t.Fatal("the focused Run action names no command and target")
	}
	_, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	drain(m, cmd)
	_, cmd = m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter, IsRepeat: true}))
	drain(m, cmd)
	if len(*runs) != 1 || (*runs)[0].Value != chatRunLine {
		t.Fatalf("Enter ran %+v", *runs)
	}
}

// A click runs the chip pressed and released; a chip whose box changed in
// between (its target was read again) runs nothing.
func TestChatRunChipClick(t *testing.T) {
	for _, tc := range []struct {
		name, next string
		runs       int
	}{
		{"same box", "trial/review · 4f2a91c0", 1},
		{"another box", "trial/review · 7c1e0b55", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := "trial/review · 4f2a91c0"
			m, _, runs := runChatModel(t, &target)
			x, y, chip := runChipAt(m)
			if chip.Kind != markdownview.IntentRun {
				t.Fatal("no Run chip")
			}
			m.Update(tea.MouseClickMsg(tea.Mouse{X: x, Y: y, Button: tea.MouseLeft}))
			target = tc.next
			changed := make(chan struct{}, 1)
			changed <- struct{}{}
			m.opts.CommandsChanged = changed
			msg := m.watchCommands()()
			m.opts.CommandsChanged = nil
			m.Update(msg)
			m.View()
			_, cmd := m.Update(tea.MouseReleaseMsg(tea.Mouse{X: x, Y: y, Button: tea.MouseLeft}))
			drain(m, cmd)
			if len(*runs) != tc.runs {
				t.Fatalf("ran %d, want %d", len(*runs), tc.runs)
			}
		})
	}
}

func TestChatRunChipRefreshInvalidatesCachedBody(t *testing.T) {
	const first = "trial/review · 4f2a91c0"
	const second = "trial/review · 7c1e0b55"
	target := first
	m, _, _ := runChatModel(t, &target)

	_, _, chip := runChipAt(m)
	if want := markdownview.RunExtra(first, "d1", "b1"); chip.Kind != markdownview.IntentRun || chip.Extra != want {
		t.Fatalf("initial Run chip = %+v, want target %q", chip, want)
	}

	target = second
	m.Update(commandsChangedMsg{})
	m.View()

	_, _, chip = runChipAt(m)
	if want := markdownview.RunExtra(second, "d1", "b1"); chip.Kind != markdownview.IntentRun || chip.Extra != want {
		t.Fatalf("refreshed Run chip = %+v, want target %q", chip, want)
	}
}
