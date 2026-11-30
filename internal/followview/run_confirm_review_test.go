// archyAstra's and archyAstra2's review fixtures for B2b-2a r1, kept as
// regression tests.

package followview

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/markdownview"
)

func TestConfirmReviewUnrelatedFollowEditKeepsConfirmation(t *testing.T) {
	const initial = "# Steps\n\n```yoloctl\nbox cache clear review\n```\n"
	m, path := fileModel(t, initial, Markdown)
	m.opts.CommandsAt = func(string) func(markdownview.CommandFence) (markdownview.CommandCard, bool) {
		return func(markdownview.CommandFence) (markdownview.CommandCard, bool) {
			return markdownview.CommandCard{Line: "box cache clear review", Label: "⚠ Confirm", Chip: markdownview.Action{Kind: markdownview.IntentRun, Value: "box cache clear review", Extra: markdownview.ConfirmExtra("dev/review", "d1", "b1", "cache")}}, true
		}
	}
	activated, withdrawn := 0, 0
	m.opts.Run = func(markdownview.Action) tea.Cmd { activated++; return nil }
	m.opts.Withdraw = func(int) tea.Cmd { withdrawn++; return nil }
	m.gen++
	applyWork(t, m, m.work(false, true))
	key(m, tea.KeyTab, 0)
	key(m, tea.KeyEnter, 0)
	if activated != 1 || len(m.confirmChips) == 0 {
		t.Fatal("no confirmation")
	}
	writeFixture(t, path, []byte(initial+"A note below the card.\n"))
	applyWork(t, m, key(m, 'r', 0))
	if withdrawn != 1 { // r4: any content change withdraws
		t.Errorf("an edit below the card withdrew the popup %d time(s), want 1", withdrawn)
	}
}
