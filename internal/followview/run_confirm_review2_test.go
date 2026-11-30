// archyAstra's and archyAstra2's review fixtures for B2b-2a r1, kept as
// regression tests.

package followview

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/markdownview"
)

func TestConfirmReview2FollowWithdrawsOnlyWhenClickedStepIsRemoved(t *testing.T) {
	const one = "Nearest step\n\n```yoloctl\nbox exec review -- date\n```\n\n"
	const two = "Second step\n\n```yoloctl\nbox exec review -- date\n```\n\n"
	for _, tc := range []struct {
		name, next string
		want       int
	}{{"clicked step removed", two, 1}, {"other step removed", one, 0}, {"unchanged", one + two, 0}} {
		t.Run(tc.name, func(t *testing.T) {
			m, path := fileModel(t, one+two, Markdown)
			m.opts.CommandsAt = func(string) func(markdownview.CommandFence) (markdownview.CommandCard, bool) {
				return func(markdownview.CommandFence) (markdownview.CommandCard, bool) {
					return markdownview.CommandCard{Line: "box exec review --space dev -- date", Label: "Confirm review", Watch: "box:review", Chip: markdownview.Action{Kind: markdownview.IntentRun, Value: "box exec review --space dev -- date", Extra: markdownview.ConfirmExtra("dev/review", "disk", "box", "privileged")}}, true
				}
			}
			asks, withdraws := 0, 0
			m.opts.Run = func(markdownview.Action) tea.Cmd { asks++; return nil }
			m.opts.Withdraw = func(int) tea.Cmd { withdraws++; return nil }
			m.gen++
			applyWork(t, m, m.work(false, true))
			r, x := chipRow(m)
			y := r - m.top
			if y < 0 {
				t.Fatalf("first chip offscreen %d", y)
			}
			m.Update(tea.MouseClickMsg(tea.Mouse{X: x, Y: y, Button: tea.MouseLeft}))
			m.Update(tea.MouseReleaseMsg(tea.Mouse{X: x, Y: y, Button: tea.MouseLeft}))
			if asks != 1 {
				t.Fatalf("got %d asks", asks)
			}
			writeFixture(t, path, []byte(tc.next))
			applyWork(t, m, key(m, 'r', 0))
			want := 0 // r4: any content change withdraws; the same bytes keep it
			if tc.next != one+two {
				want = 1
			}
			if withdraws != want {
				t.Fatalf("file now shows %q; got %d withdrawals, want %d", tc.next, withdraws, want)
			}
		})
	}
}
