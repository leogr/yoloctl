package chatui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/leogr/yoloctl/internal/markdownview"
)

// Two links of "only
// the cards on screen are read" that no test holds today.

// A card is on screen when any of its rows is: with its top rows scrolled
// away and its last rows (the note or the chip) left, it is still reported.
func TestChatPartlyVisibleCardIsReported(t *testing.T) {
	m, _ := readyModel()
	var last []string
	m.opts.CommandsShown = func(lines []string) { last = slices.Clone(lines) }
	const line = "box exec review --space trial -- pwd"
	m.opts.Commands = func(markdownview.CommandFence) (markdownview.CommandCard, bool) {
		return markdownview.CommandCard{Line: line, Note: "trial/review: checking…", Watch: "box:review"}, true
	}
	m.Update(IncomingMsg{Message: Message{ID: "card", Nick: "Alice", Text: "```yoloctl\nbox exec review -- pwd\n```"}})
	found := false
	for i := range 60 {
		m.Update(IncomingMsg{Message: Message{ID: fmt.Sprint("p", i), Nick: "Alice", Text: fmt.Sprint("plain row ", i)}})
		frame := ansi.Strip(m.View().Content)
		if strings.Contains(frame, "checking…") && !strings.Contains(frame, "review -- pwd") {
			found = true // the card's first row (the line as written) is above the screen, its note is on it
			if !slices.Equal(last, []string{"box:review"}) {
				t.Fatalf("a card with its first row above the screen is not reported: %v\n%s", last, frame)
			}
		}
	}
	if !found {
		t.Fatal("fixture: the card never had its first row alone above the screen")
	}
}

// The footer's Run action is read while it is offered, also when its card
// is not on screen: a selected message taller than the pane, its card below
// the last visible row.
func TestChatFooterRunIsReported(t *testing.T) {
	m, _ := readyModel()
	var last []string
	m.opts.CommandsShown = func(lines []string) { last = slices.Clone(lines) }
	const line = "box exec review --space trial -- pwd"
	m.opts.Commands = func(markdownview.CommandFence) (markdownview.CommandCard, bool) {
		return markdownview.CommandCard{Line: line, Label: "▶ Run · trial/review · 4f2a91c0",
			Watch: "box:review", Chip: markdownview.Action{Kind: markdownview.IntentRun, Value: line, Extra: markdownview.RunExtra("trial/review · 4f2a91c0", "d1", "b1")}}, true
	}
	var text strings.Builder
	for i := range 60 {
		fmt.Fprintf(&text, "tall row %d\n\n", i)
	}
	text.WriteString("```yoloctl\nbox exec review -- pwd\n```")
	m.Update(IncomingMsg{Message: Message{ID: "tall", Nick: "Alice", Text: text.String()}})
	m.View()
	m.pick(messageKey(m.messages[0]))
	m.focus = focusMessages
	m.showMessage("tall")
	frame := ansi.Strip(m.View().Content)
	offered := slices.ContainsFunc(m.messageActions(), func(a messageAction) bool { return strings.HasPrefix(a.id, "run:") })
	if strings.Contains(frame, "-- pwd") || !offered || !m.actionsShown() {
		t.Fatalf("fixture: card on screen %v, footer offers Run %v, actions shown %v\n%s", strings.Contains(frame, "-- pwd"), offered, m.actionsShown(), frame)
	}
	if !slices.Equal(last, []string{"box:review"}) {
		t.Fatalf("the footer offers Run for a card that is not on screen, and it is not reported: %v", last)
	}
}
