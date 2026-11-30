// archyAstra's and archyAstra2's review fixtures for B2b-2a r2, kept as
// regression tests.

package followview

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/markdownview"
)

func TestConfirmReview3ConfirmOccurrence(t *testing.T) {
	const date = "Check status\n\n```yoloctl\nbox exec review -- date\n```\n\n"
	const other = "Check status\n\n```yoloctl\nbox exec review -- pwd\n```\n\n"
	const intro = "# Checklist Monday\n\n"
	for _, tc := range []struct {
		name, doc       string
		click, withdraw int
	}{
		{"middle fence edited in place", intro + date + other + date, 1, 1},
		{"last fence edited in place", intro + date + date + other, 1, 0},
		{"only introductory prose edited", strings.Replace(intro, "Monday", "Friday", 1) + date + date + date, 0, 0},
		{"untouched", intro + date + date + date, 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, path := fileModel(t, intro+date+date+date, Markdown)
			_, cmd := m.Update(tea.WindowSizeMsg{Width: 80, Height: 45})
			if cmd != nil {
				applyWork(t, m, cmd)
			}
			m.opts.CommandsAt = func(string) func(markdownview.CommandFence) (markdownview.CommandCard, bool) {
				return func(f markdownview.CommandFence) (markdownview.CommandCard, bool) {
					return markdownview.CommandCard{Line: f.Line, Label: "Confirm review", Watch: "box:review", Chip: markdownview.Action{Kind: markdownview.IntentRun, Value: f.Line, Extra: markdownview.ConfirmExtra("dev/review", "disk", "box", "privileged")}}, true
				}
			}
			asks, withdraws := 0, 0
			m.opts.Run = func(markdownview.Action) tea.Cmd { asks++; return nil }
			m.opts.Withdraw = func(int) tea.Cmd { withdraws++; return nil }
			m.gen++
			applyWork(t, m, m.work(false, true))
			seen := 0
			hit := false
			for n, row := range m.view.rows {
				x := 0
				for _, r := range row.Runs {
					if r.Act.Kind == markdownview.IntentRun {
						if seen == tc.click {
							y := n - m.top
							if y < 0 || y >= m.bodyHeight() {
								t.Fatal("chip outside view")
							}
							m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
							m.Update(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
							hit = true
						}
						seen++
						break
					}
					x += m.method.StringWidth(r.Text)
				}
				if hit {
					break
				}
			}
			if !hit || asks != 1 || len(m.confirmChips) == 0 {
				t.Fatalf("clicked %t, asks %d", hit, asks)
			}
			writeFixture(t, path, []byte(tc.doc))
			applyWork(t, m, key(m, 'r', 0))
			want := 0 // r4: any content change withdraws; the same bytes keep it
			if tc.doc != intro+date+date+date {
				want = 1
			}
			if withdraws != want {
				t.Fatalf("clicked occurrence %d; withdrawals %d want %d", tc.click+1, withdraws, want)
			}
		})
	}
}

// The host can receive both clicks after the view has accepted them. Keep
// tracking the first gesture while the host still has the first popup open.
func TestConfirmReview3TwoConfirmClicksThenFirstFenceChanges(t *testing.T) {
	const first = "# First\n\n```yoloctl\nbox exec review -- date\n```\n\n"
	const second = "# Second\n\n```yoloctl\nbox exec review -- pwd\n```\n"
	m, path := fileModel(t, first+second, Markdown)
	_, cmd := m.Update(tea.WindowSizeMsg{Width: 80, Height: 45})
	if cmd != nil {
		applyWork(t, m, cmd)
	}
	m.opts.CommandsAt = func(string) func(markdownview.CommandFence) (markdownview.CommandCard, bool) {
		return func(f markdownview.CommandFence) (markdownview.CommandCard, bool) {
			return markdownview.CommandCard{Line: f.Line, Label: "Confirm review", Chip: markdownview.Action{Kind: markdownview.IntentRun, Value: f.Line, Extra: markdownview.ConfirmExtra("dev/review", "disk", "box", "privileged")}}, true
		}
	}
	var activations []string
	var events []string
	m.opts.Run = func(a markdownview.Action) tea.Cmd {
		activations = append(activations, a.Value)
		events = append(events, "activate "+a.Value)
		return nil
	}
	m.opts.Withdraw = func(n int) tea.Cmd { events = append(events, "withdraw "+activations[n-1]); return nil }
	m.gen++
	applyWork(t, m, m.work(false, true))
	for n, row := range m.view.rows {
		x := 0
		for _, r := range row.Runs {
			if r.Act.Kind == markdownview.IntentRun {
				y := n - m.top
				if y < 0 || y >= m.bodyHeight() {
					t.Fatal("chip outside view")
				}
				m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
				m.Update(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
				break
			}
			x += m.method.StringWidth(r.Text)
		}
	}
	if len(activations) < 1 || activations[0] != "box exec review -- date" {
		t.Fatalf("initial click %v", events)
	}
	// Leave the second card's text, position and target untouched.
	writeFixture(t, path, []byte(strings.Replace(first, " -- date", " -- echo", 1)+second))
	applyWork(t, m, key(m, 'r', 0))
	// r4: the file changed, so both pending popups are withdrawn, the
	// first one (the one the host shows) included.
	if !slices.Contains(events, "withdraw box exec review -- date") || !slices.Contains(events, "withdraw box exec review -- pwd") {
		t.Fatalf("a pending popup of the changed file was not withdrawn: %v", events)
	}
}
