package followview

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/markdownview"
)

// Follow reports only the cards on screen: prose alone reports none, and
// scrolling back to the card reports it.
func TestFollowReportsOnlyTheCardsOnScreen(t *testing.T) {
	m, _ := fileModel(t, "```yoloctl\nbox exec review -- pwd\n```\n"+strings.Repeat("plain tail\n\n", 45), Markdown)
	applyWork(t, m, key(m, tea.KeyEnd, 0)) // this case reads the end
	const line = "box exec review --space dev -- pwd"
	m.opts.CommandsAt = func(string) func(markdownview.CommandFence) (markdownview.CommandCard, bool) {
		return func(markdownview.CommandFence) (markdownview.CommandCard, bool) {
			return markdownview.CommandCard{Line: line, Note: "checking", Watch: "box:review"}, true
		}
	}
	var reports [][]string
	m.opts.CommandsShown = func(lines []string) { reports = append(reports, slices.Clone(lines)) }
	m.gen++
	applyWork(t, m, m.work(false, true))
	if frame := m.View().Content; strings.Contains(frame, "review") {
		t.Fatal("fixture shows the card")
	}
	if len(reports) == 0 || len(reports[len(reports)-1]) != 0 {
		t.Fatalf("prose alone reported cards: %v", reports)
	}
	n := len(reports)
	for range 3 {
		m.View()
	}
	if len(reports) != n {
		t.Fatal("redraws with the same screen reported again")
	}
	m.following, m.top = false, 0 // back at the card
	if frame := m.View().Content; !strings.Contains(frame, "review") {
		t.Fatal("fixture does not show the card at the top")
	}
	if last := reports[len(reports)-1]; !slices.Equal(last, []string{"box:review"}) {
		t.Fatalf("the card on screen was not reported: %v (top %d)", reports, m.top)
	}
}
