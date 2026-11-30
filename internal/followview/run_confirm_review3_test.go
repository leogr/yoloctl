// archyAstra's and archyAstra2's review fixtures for B2b-2a r2, kept as
// regression tests.

package followview

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/markdownview"
)

// The only callback is a counter. There is no host tab or command runner.
func TestConfirmReview3UnchangedFollowFenceAcrossLayoutAndProse(t *testing.T) {
	const intro = "Please read the instructions below before reviewing the command in this example."
	const body = "\n\n```yoloctl\nbox exec review -- date\n```\n"
	for _, change := range []string{"same", "narrow", "paragraph above", "paragraph below"} {
		t.Run(change, func(t *testing.T) {
			original := intro + body
			m, path := fileModel(t, original, Markdown)
			const command = "box exec review -- date"
			m.opts.CommandsAt = func(string) func(markdownview.CommandFence) (markdownview.CommandCard, bool) {
				return func(markdownview.CommandFence) (markdownview.CommandCard, bool) {
					return markdownview.CommandCard{
						Line: command, Label: "Confirm review",
						Chip: markdownview.Action{Kind: markdownview.IntentRun, Value: command,
							Extra: markdownview.ConfirmExtra("dev/review", "disk", "box", "privileged")},
					}, true
				}
			}
			opens, withdrawals := 0, 0
			m.opts.Run = func(markdownview.Action) tea.Cmd { opens++; return nil }
			m.opts.Withdraw = func(int) tea.Cmd { withdrawals++; return nil }
			m.gen++
			applyWork(t, m, m.work(false, true))
			key(m, tea.KeyTab, 0)
			key(m, tea.KeyEnter, 0)
			if opens != 1 || len(m.confirmChips) == 0 {
				t.Fatal("fixture did not open the original chip")
			}
			switch change {
			case "narrow":
				_, cmd := m.Update(tea.WindowSizeMsg{Width: 40, Height: 12})
				applyWork(t, m, cmd)
			default:
				next := original
				if change == "paragraph above" {
					next = strings.Replace(original, "below", "here", 1)
				}
				if change == "paragraph below" {
					next += "See also the examples.\n"
				}
				writeFixture(t, path, []byte(next))
				applyWork(t, m, key(m, 'r', 0))
			}
			// r4: a reflow keeps the popup; any content change withdraws it.
			if want := map[bool]int{true: 0, false: 1}[change == "narrow" || change == "same"]; withdrawals != want {
				t.Fatalf("%s: got %d withdrawals, want %d", change, withdrawals, want)
			}
		})
	}
}
