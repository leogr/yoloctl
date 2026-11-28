package followview

import (
	"context"
	"regexp"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/filelink"
	"github.com/leogr/yoloctl/internal/markdownview"
)

const stepsFile = "# Steps\n\n```yoloctl\nfollow -- notes.md\n```\n"

// commandModel is a Markdown Follow of text in /p whose command cards pin
// space dev and offer Show for notes.md; every file is readable.
func commandModel(t *testing.T, text string) (*Model, *[]filelink.Target) {
	t.Helper()
	m, _ := fileModel(t, text, Markdown)
	m.opts.Commands = func(f markdownview.CommandFence) (markdownview.CommandCard, bool) {
		line := "follow --space dev -- notes.md"
		return markdownview.CommandCard{Line: line, Label: "▤ Show notes.md", Chip: markdownview.Action{Kind: markdownview.IntentLocalFile, Value: "notes.md", Extra: markdownview.ShowExtra(line, "/p/notes.md")}}, true
	}
	m.opts.Navigation = &filelink.Navigator{Context: filelink.Context{Mode: "host", Base: "/p", Root: "/p"}, Probe: func(_ context.Context, ts []filelink.Target) map[filelink.Target]error {
		out := map[filelink.Target]error{}
		for _, v := range ts {
			out[v] = nil
		}
		return out
	}}
	var opened []filelink.Target
	m.opts.OpenFile = func(t filelink.Target) tea.Cmd {
		return func() tea.Msg { opened = append(opened, t); return nil }
	}
	m.gen++
	applyWork(t, m, m.work(false, true))
	return m, &opened
}

func chipRow(m *Model) (int, int) {
	for r, row := range m.view.rows {
		x := 0
		for _, run := range row.Runs {
			if run.Act.Extra != "" {
				return r, x
			}
			x += m.method.StringWidth(run.Text)
		}
	}
	return -1, -1
}

func run(t *testing.T, m *Model, cmd tea.Cmd) {
	t.Helper()
	for cmd != nil {
		msg := cmd()
		if msg == nil {
			return
		}
		_, cmd = m.Update(msg)
	}
}

func TestFollowShowChipOpensTheResolvedFile(t *testing.T) {
	m, opened := commandModel(t, stepsFile)
	r, x := chipRow(m)
	if r < 0 {
		t.Fatal("no chip row")
	}
	var shown bool
	for _, row := range m.view.rows {
		if strings.Contains(rowText(row), "follow --space dev -- notes.md") {
			shown = true
		}
	}
	if !shown {
		t.Fatal("the command as typed is not on the card")
	}
	y := r - m.top
	m.mouse(tea.MouseClickMsg(tea.Mouse{X: x, Y: y, Button: tea.MouseLeft}))
	run(t, m, m.mouse(tea.MouseReleaseMsg(tea.Mouse{X: x, Y: y, Button: tea.MouseLeft})))
	if len(*opened) != 1 || (*opened)[0].Path != "/p/notes.md" {
		t.Fatalf("click opened %+v", *opened)
	}
	// The keyboard: Tab focuses the chip, its hint names the file and the
	// command, Enter shows it once, a held Enter adds nothing, Esc clears.
	key(m, tea.KeyTab, 0)
	if m.chipFocus.Value != "notes.md" || !strings.Contains(squeeze(m.View().Content), squeeze("▤ follow --space dev -- notes.md · opens /p/notes.md")) || !strings.Contains(m.View().Content, "Enter shows · Esc") {
		t.Fatalf("focus %+v", m.chipFocus)
	}
	_, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	run(t, m, cmd)
	if _, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter, IsRepeat: true})); cmd != nil {
		t.Fatal("a held Enter activated again")
	}
	if len(*opened) != 2 {
		t.Fatalf("Enter opened %d", len(*opened))
	}
	key(m, tea.KeyEscape, 0)
	if m.chipFocus.Kind != markdownview.IntentNone {
		t.Fatal("Esc kept the focus")
	}
	if _, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter})); cmd != nil {
		t.Fatal("Enter without a focused chip did something")
	}
}

// Copy copies the command as it would be typed.
func TestFollowCommandCardCopiesThePinnedLine(t *testing.T) {
	m, _ := commandModel(t, stepsFile)
	var copy markdownview.Action
	for _, row := range m.view.rows {
		for _, run := range row.Runs {
			if run.Act.Kind == markdownview.IntentCopyCode {
				copy = run.Act
			}
		}
	}
	if copy.Value != "follow --space dev -- notes.md" {
		t.Fatalf("copy %+v", copy)
	}
}

// A hidden character in a fence's raw bytes keeps that fence a code card,
// even though the drawn text drops it; a control character in the prose
// leaves the other fences alone.
func TestFollowHiddenCharactersKeepFencesAsCode(t *testing.T) {
	m, _ := commandModel(t, "# Steps\n\n```yoloctl\nfollow\x07 -- notes.md\n```\n")
	if r, _ := chipRow(m); r >= 0 {
		t.Fatal("a chip for a fence with a control character")
	}
	m, _ = commandModel(t, "note\x1b[2J\n\n"+stepsFile)
	if r, _ := chipRow(m); r < 0 {
		t.Fatal("a control character in the prose removed the chip")
	}
}

// A changed fence retires the chip focus.
func TestFollowChangedFenceRetiresTheFocus(t *testing.T) {
	m, _ := commandModel(t, stepsFile)
	key(m, tea.KeyTab, 0)
	if m.chipFocus.Kind == markdownview.IntentNone {
		t.Fatal("no focus")
	}
	m.opts.Commands = func(markdownview.CommandFence) (markdownview.CommandCard, bool) {
		return markdownview.CommandCard{Line: "follow --space dev -- other.md", Label: "▤ Show other.md", Chip: markdownview.Action{Kind: markdownview.IntentLocalFile, Value: "other.md", Extra: markdownview.ShowExtra("follow --space dev -- other.md", "/p/other.md")}}, true
	}
	m.gen++
	applyWork(t, m, m.work(false, true))
	if m.chipFocus.Kind != markdownview.IntentNone {
		t.Fatalf("focus survived its fence: %+v", m.chipFocus)
	}
}

func rowText(row markdownview.BodyRow) string {
	var b strings.Builder
	for _, run := range row.Runs {
		b.WriteString(run.Text)
	}
	return b.String()
}

var sgr = regexp.MustCompile("\x1b\\[[0-9;:]*m")

// squeeze is painted text without escapes or spaces: wrapped rows read as one.
func squeeze(s string) string {
	return strings.Join(strings.Fields(sgr.ReplaceAllString(s, "")), "")
}

// The chip's file and whole command are readable on hover and on keyboard
// focus at every width from 20 to 120, down to the last argument.
func TestFollowChipDetailIsNeverCut(t *testing.T) {
	const last = "release-notes-for-the-final-check.md"
	line := "follow --space development -- " + last
	for width := 20; width <= 120; width++ {
		for _, hover := range []bool{false, true} {
			m, _ := commandModel(t, stepsFile)
			m.opts.Commands = func(markdownview.CommandFence) (markdownview.CommandCard, bool) {
				return markdownview.CommandCard{Line: line, Label: "▤ Show " + last, Chip: markdownview.Action{Kind: markdownview.IntentLocalFile, Value: "notes.md", Extra: markdownview.ShowExtra(line, "/p/"+last)}}, true
			}
			_, cmd := m.Update(tea.WindowSizeMsg{Width: width, Height: 16})
			applyWork(t, m, cmd)
			if hover {
				m.hoverAction = m.commandChips()[0]
			} else {
				key(m, tea.KeyTab, 0)
			}
			view := m.View().Content
			if !strings.Contains(squeeze(view), squeeze("▤ "+line+" · opens /p/"+last)) {
				t.Fatalf("width %d hover %v: %q", width, hover, sgr.ReplaceAllString(view, ""))
			}
			for _, row := range strings.Split(view, "\n") {
				if w := ansi.StringWidth(row); w > width {
					t.Fatalf("width %d: a row of %d cells", width, w)
				}
			}
		}
	}
}

// Enter inside a paste, or right after Ctrl+S selects the source view (its
// redraw still pending), shows nothing.
func TestFollowChipEnterNeedsAFreshGesture(t *testing.T) {
	m, opened := commandModel(t, stepsFile)
	key(m, tea.KeyTab, 0)
	m.Update(tea.PasteStartMsg{})
	if _, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter})); cmd != nil {
		run(t, m, cmd)
	}
	m.Update(tea.PasteEndMsg{})
	if len(*opened) != 0 {
		t.Fatal("a pasted Enter showed the file")
	}
	key(m, 's', tea.ModCtrl)
	if _, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter})); cmd != nil {
		t.Fatal("Enter after Ctrl+S acted")
	}
	if len(*opened) != 0 || m.chipFocus.Kind != markdownview.IntentNone {
		t.Fatalf("opened %d, focus %+v", len(*opened), m.chipFocus)
	}
}

// The chip's detail covers rows that are then no click target: a click on
// it opens nothing it covers and keeps the chip focused.
func TestFollowChipDetailIsNotAClickTarget(t *testing.T) {
	m, opened := commandModel(t, stepsFile+"\n[other](other.md)\n")
	_, cmd := m.Update(tea.WindowSizeMsg{Width: 28, Height: 8})
	applyWork(t, m, cmd)
	key(m, tea.KeyTab, 0)
	m.View()
	if m.detailRows == 0 {
		t.Fatal("no detail rows")
	}
	for y := m.bodyHeight() - m.detailRows; y < m.bodyHeight(); y++ {
		for x := 0; x < 28; x++ {
			m.mouse(tea.MouseClickMsg(tea.Mouse{X: x, Y: y, Button: tea.MouseLeft}))
			run(t, m, m.mouse(tea.MouseReleaseMsg(tea.Mouse{X: x, Y: y, Button: tea.MouseLeft})))
		}
	}
	if len(*opened) != 0 || m.chipFocus.Kind == markdownview.IntentNone {
		t.Fatalf("opened %+v, focus %+v", *opened, m.chipFocus)
	}
}

// At 20x12 with a 134-character file name the card's rows hold the whole
// command (yolo-cla's ruling: only the hint may end in a visible "…" when the
// window cannot hold it), and the hint never shows half a file.
func TestFollowChipDetailAtShortHeight(t *testing.T) {
	name := strings.Repeat("release-", 16) + "rel" + "END.md"
	line := "follow --space dev -- " + name
	m, _ := commandModel(t, stepsFile)
	m.opts.Commands = func(markdownview.CommandFence) (markdownview.CommandCard, bool) {
		return markdownview.CommandCard{Line: line, Label: "▤ Show " + name, Chip: markdownview.Action{Kind: markdownview.IntentLocalFile, Value: "notes.md", Extra: markdownview.ShowExtra(line, "/p/"+name)}}, true
	}
	_, cmd := m.Update(tea.WindowSizeMsg{Width: 20, Height: 12})
	applyWork(t, m, cmd)
	var card strings.Builder
	for _, row := range m.view.rows {
		if dl := m.view.doc.Lines[row.Line]; dl.Command && strings.HasPrefix(dl.Text, markdownview.CommandArrow) {
			card.WriteString(rowText(row))
		}
	}
	if !strings.Contains(squeeze(card.String()), squeeze(line)) {
		t.Fatalf("the card's rows: %q", card.String())
	}
	key(m, tea.KeyTab, 0)
	v := squeeze(m.View().Content)
	if !strings.Contains(v, squeeze("▤ "+line)) && !strings.Contains(v, "…") {
		t.Fatalf("a hint neither whole nor visibly cut: %q", sgr.ReplaceAllString(m.View().Content, ""))
	}
	if strings.Contains(v, "opens") { // never a half-shown file
		t.Fatalf("a cut file part: %q", sgr.ReplaceAllString(m.View().Content, ""))
	}
}

// A hovered chip stays visible and clickable under its own hint at 28x8.
func TestFollowHoveredChipStaysClickable(t *testing.T) {
	m, opened := commandModel(t, stepsFile)
	_, cmd := m.Update(tea.WindowSizeMsg{Width: 28, Height: 8})
	applyWork(t, m, cmd)
	r, x := chipRow(m)
	if r < m.top || r >= m.top+m.bodyHeight() {
		m.top = min(r, m.maxTop())
	}
	y := r - m.top
	m.mouse(tea.MouseMotionMsg(tea.Mouse{X: x, Y: y}))
	m.View()
	m.mouse(tea.MouseClickMsg(tea.Mouse{X: x, Y: y, Button: tea.MouseLeft}))
	run(t, m, m.mouse(tea.MouseReleaseMsg(tea.Mouse{X: x, Y: y, Button: tea.MouseLeft})))
	if len(*opened) != 1 {
		t.Fatalf("a click on the hovered chip opened %d", len(*opened))
	}
}

// At 20x12 a Show label long enough to fill the body leaves the hint the
// rows other than the one under the pointer (or a visible mark), and the
// click there still opens the file once.
func TestFollowLongChipLabelKeepsItsHint(t *testing.T) {
	name := strings.Repeat("release-", 26) + "END.md"
	line := "follow --space dev -- " + name
	m, opened := commandModel(t, stepsFile)
	m.opts.Commands = func(markdownview.CommandFence) (markdownview.CommandCard, bool) {
		return markdownview.CommandCard{Line: line, Label: "▤ Show " + name, Chip: markdownview.Action{Kind: markdownview.IntentLocalFile, Value: "notes.md", Extra: markdownview.ShowExtra(line, "/p/"+name)}}, true
	}
	_, cmd := m.Update(tea.WindowSizeMsg{Width: 20, Height: 12})
	applyWork(t, m, cmd)
	first, last := -1, -1
	for r, row := range m.view.rows {
		for _, run := range row.Runs {
			if run.Act.Extra != "" {
				if first < 0 {
					first = r
				}
				last = r
			}
		}
	}
	if last-first+1 < m.bodyHeight() {
		t.Fatalf("the label takes %d rows, the body %d", last-first+1, m.bodyHeight())
	}
	m.top = first
	y := m.bodyHeight() / 2
	m.mouse(tea.MouseMotionMsg(tea.Mouse{X: 3, Y: y}))
	view := sgr.ReplaceAllString(m.View().Content, "")
	if !strings.Contains(view, "▤ follow") { // all rows but the pointer's are the hint's
		t.Fatalf("no hint: %q", view)
	}
	m.mouse(tea.MouseClickMsg(tea.Mouse{X: 3, Y: y, Button: tea.MouseLeft}))
	run(t, m, m.mouse(tea.MouseReleaseMsg(tea.Mouse{X: 3, Y: y, Button: tea.MouseLeft})))
	if len(*opened) != 1 {
		t.Fatalf("the pointer row opened %d", len(*opened))
	}
}

// With no row left for the hint (a one-row body whose row is the focused
// chip's), the footer says the hint is cut.
func TestFollowFooterMarksAHintWithNoRow(t *testing.T) {
	m, _ := commandModel(t, stepsFile)
	_, cmd := m.Update(tea.WindowSizeMsg{Width: 40, Height: 2})
	applyWork(t, m, cmd)
	key(m, tea.KeyTab, 0)
	if m.bodyHeight() != 1 {
		t.Fatalf("body of %d rows", m.bodyHeight())
	}
	if view := sgr.ReplaceAllString(m.View().Content, ""); !strings.Contains(view, "▤ …") {
		t.Fatalf("no mark: %q", view)
	}
}
