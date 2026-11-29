package chatui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/markdownview"
)

// A Run chip that appears while another action is selected never takes
// that action's place: Enter does what was selected.
func TestChatRunDoesNotTakeTheSelectedAction(t *testing.T) {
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
	m.Update(IncomingMsg{Message: Message{ID: "m1", Nick: "Alice", Account: "alice", Text: "```yoloctl\nbox list\n```"}})
	m.View()
	m.pick(messageKey(m.messages[0]))
	m.focus = focusMessages
	for i := 0; i < len(m.messageActions()) && m.messageActions()[m.actionIndex].id != "mention"; i++ {
		m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	}
	if got := m.messageActions()[m.actionIndex].id; got != "mention" {
		t.Fatalf("fixture focus %q", got)
	}
	ready = true
	m.Update(commandsChangedMsg{})
	m.View()
	if got := m.messageActions()[m.actionIndex].id; got != "mention" {
		t.Fatalf("the refresh moved the selection to %q", got)
	}
	_, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	drain(m, cmd)
	if runs != 0 {
		t.Fatal("Enter on Mention ran the new chip")
	}
}

// A selected Run whose target changes is no longer selected: Enter then
// runs nothing.
func TestChatSelectedRunRetiresWhenItsTargetChanges(t *testing.T) {
	target := "trial/review · 4f2a91c0"
	m, _, runs := runChatModel(t, &target)
	m.pick(messageKey(m.messages[0]))
	m.focus = focusMessages
	for i := 0; i < len(m.messageActions()) && !strings.HasPrefix(m.messageActions()[m.actionIndex].id, "run:"); i++ {
		m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	}
	if !strings.HasPrefix(m.messageActions()[m.actionIndex].id, "run:") {
		t.Fatal("fixture: Run not selected")
	}
	target = "trial/review · 7c1e0b55"
	m.Update(commandsChangedMsg{})
	m.View()
	if strings.HasPrefix(m.messageActions()[m.actionIndex].id, "run:") {
		t.Fatal("a Run for another box stayed selected")
	}
	_, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	drain(m, cmd)
	if len(*runs) != 0 {
		t.Fatal("Enter ran the new box without a fresh selection")
	}
}

// The view reports only the cards on screen (and the footer's Run actions):
// a card scrolled away leaves the report, and comes back with it.
func TestChatReportsOnlyTheCardsOnScreen(t *testing.T) {
	m, _ := readyModel()
	var reports [][]string
	m.opts.CommandsShown = func(lines []string) { reports = append(reports, slices.Clone(lines)) }
	const line = "box exec review --space trial -- pwd"
	m.opts.Commands = func(f markdownview.CommandFence) (markdownview.CommandCard, bool) {
		return markdownview.CommandCard{Line: line, Note: "checking", Watch: "box:review"}, true
	}
	m.Update(IncomingMsg{Message: Message{ID: "card", Nick: "Alice", Text: "```yoloctl\nbox exec review -- pwd\n```"}})
	m.View()
	if len(reports) == 0 || !slices.Equal(reports[len(reports)-1], []string{"box:review"}) {
		t.Fatalf("the visible card was not reported: %v", reports)
	}
	for i := range 50 {
		m.Update(IncomingMsg{Message: Message{ID: fmt.Sprint("msg", i), Nick: "Alice", Text: fmt.Sprint("plain row ", i)}})
	}
	frame := m.View().Content
	if strings.Contains(frame, "review") {
		t.Fatal("fixture did not scroll past the card")
	}
	if last := reports[len(reports)-1]; len(last) != 0 {
		t.Fatalf("an offscreen card is still reported: %v", last)
	}
	n := len(reports)
	for range 3 {
		m.Update(commandsChangedMsg{})
		m.View()
	}
	if len(reports) != n {
		t.Fatal("redraws with the same cards on screen reported again")
	}
	m.showMessage("card") // back in view
	if frame := m.View().Content; !strings.Contains(frame, "review") {
		t.Fatal("fixture does not show the card again")
	}
	if last := reports[len(reports)-1]; !slices.Equal(last, []string{"box:review"}) {
		t.Fatalf("the card back on screen was not reported: %v", last)
	}
}

// Enter right after the chip notice, before anything is drawn again, still
// acts on the action the person selected.
func TestChatEnterBeforeTheRedrawKeepsTheSelection(t *testing.T) {
	m, _ := readyModel()
	ready := false
	runs := 0
	const line = "box list --space trial"
	m.opts.Commands = func(markdownview.CommandFence) (markdownview.CommandCard, bool) {
		c := markdownview.CommandCard{Line: line, Note: "checking", Watch: "box:"}
		if ready {
			c.Label = "▶ Run · trial"
			c.Chip = markdownview.Action{Kind: markdownview.IntentRun, Value: line, Extra: markdownview.RunExtra("trial", "d1", "")}
		}
		return c, true
	}
	m.opts.Run = func(markdownview.Action) tea.Cmd { runs++; return nil }
	m.Update(IncomingMsg{Message: Message{ID: "m1", Nick: "Alice", Account: "alice", Text: "```yoloctl\nbox list\n```"}})
	m.View()
	m.pick(messageKey(m.messages[0]))
	m.focus = focusMessages
	for i := 0; i < len(m.messageActions()) && m.messageActions()[m.actionIndex].id != "mention"; i++ {
		m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	}
	ready = true
	m.Update(commandsChangedMsg{})
	_, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter})) // no View in between
	drain(m, cmd)
	if runs != 0 {
		t.Fatal("Enter before the redraw ran the new chip")
	}
}
