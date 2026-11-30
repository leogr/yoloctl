package followview

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/markdownview"
)

// The popup of a ⚠ Confirm chip activated in Follow is withdrawn when its
// card changes (another target read), never on an identical redraw.
func TestFollowConfirmWithdrawsWhenItsCardChanges(t *testing.T) {
	for _, tc := range []struct {
		name     string
		next     string
		withdraw int
	}{{"identical redraw", "b1", 0}, {"another box", "b2", 1}} {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := fileModel(t, stepsFile, Markdown)
			box := "b1"
			m.opts.CommandsAt = func(string) func(markdownview.CommandFence) (markdownview.CommandCard, bool) {
				return func(markdownview.CommandFence) (markdownview.CommandCard, bool) {
					return markdownview.CommandCard{Line: runLine, Label: "⚠ Confirm · dev/review", Watch: "box:review",
						Chip: markdownview.Action{Kind: markdownview.IntentRun, Value: runLine, Extra: markdownview.ConfirmExtra("dev/review", "d1", box, "privileged")}}, true
				}
			}
			m.opts.Run = func(markdownview.Action) tea.Cmd { return nil }
			withdrawn := 0
			m.opts.Withdraw = func(int) tea.Cmd { withdrawn++; return nil }
			m.gen++
			applyWork(t, m, m.work(false, true))
			chips := m.commandChips()
			if len(chips) == 0 {
				t.Fatal("no chip")
			}
			m.activateChipAt(chips[0], m.chipLine(chips[0]))
			box = tc.next
			m.gen++
			applyWork(t, m, m.work(false, true))
			m.Update(tea.KeyPressMsg(tea.Key{Code: 'j'}))
			if withdrawn != tc.withdraw {
				t.Fatalf("withdrawn %d, want %d", withdrawn, tc.withdraw)
			}
		})
	}
}

// A change only to line endings (LF to CRLF above the fence) renders the
// same text, yet it changes the file's bytes: the popup is withdrawn.
func TestConfirmWithdrawsOnALineEndingChange(t *testing.T) {
	const doc = "# Steps\nRun this one:\n\n```yoloctl\nbox cache clear review\n```\n"
	m, path := fileModel(t, doc, Markdown)
	m.opts.CommandsAt = func(string) func(markdownview.CommandFence) (markdownview.CommandCard, bool) {
		return func(markdownview.CommandFence) (markdownview.CommandCard, bool) {
			return markdownview.CommandCard{Line: "box cache clear review", Label: "⚠ Confirm", Chip: markdownview.Action{Kind: markdownview.IntentRun, Value: "box cache clear review", Extra: markdownview.ConfirmExtra("dev/review", "d1", "b1", "cache")}}, true
		}
	}
	asks, withdrawn := 0, 0
	m.opts.Run = func(markdownview.Action) tea.Cmd { asks++; return nil }
	m.opts.Withdraw = func(int) tea.Cmd { withdrawn++; return nil }
	m.gen++
	applyWork(t, m, m.work(false, true))
	key(m, tea.KeyTab, 0)
	key(m, tea.KeyEnter, 0)
	if asks != 1 {
		t.Fatal("no confirmation")
	}
	before := m.view.text
	writeFixture(t, path, []byte(strings.Replace(doc, "# Steps\n", "# Steps\r\n", 1)))
	applyWork(t, m, key(m, 'r', 0))
	if m.view.text != before {
		t.Fatalf("fixture: the rendered text changed too, %q", m.view.text)
	}
	if withdrawn != 1 {
		t.Fatalf("a line-ending change withdrew %d time(s), want 1", withdrawn)
	}
}
