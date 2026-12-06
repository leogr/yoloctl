package tui

import (
	"fmt"
	"testing"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/leogr/yoloctl/internal/tui/panes"
	"github.com/leogr/yoloctl/internal/tui/tabs"
)

// SGR button-field modifier bits, as a host terminal reports them.
const (
	sgrPlain = 0
	sgrAlt   = 8
	sgrCtrl  = 16
)

// sgrMouse decodes one host SGR mouse report for screen cell x, y through
// the host decoder, as a terminal's press (M), held-left motion (bit 32) or
// release (m) with the given modifier bits reaches the TUI.
func sgrMouse(t *testing.T, mod int, kind byte, x, y int) tea.Msg {
	t.Helper()
	b := mod
	final := byte('M')
	switch kind {
	case 'm':
		b |= 32
	case 'r':
		final = 'm'
	}
	report := fmt.Sprintf("\x1b[<%d;%d;%d%c", b, x+1, y+1, final)
	var d uv.EventDecoder
	n, event := d.Decode([]byte(report))
	if n != len(report) {
		t.Fatalf("report %q decoded %d bytes", report, n)
	}
	switch e := event.(type) {
	case uv.MouseClickEvent:
		return tea.MouseClickMsg(e)
	case uv.MouseMotionEvent:
		return tea.MouseMotionMsg(e)
	case uv.MouseReleaseEvent:
		return tea.MouseReleaseMsg(e)
	}
	t.Fatalf("report %q decoded to %T", report, event)
	return nil
}

func modPress(t *testing.T, mod, x, y int) tea.Msg   { return sgrMouse(t, mod, 'p', x, y) }
func modMotion(t *testing.T, mod, x, y int) tea.Msg  { return sgrMouse(t, mod, 'm', x, y) }
func modRelease(t *testing.T, mod, x, y int) tea.Msg { return sgrMouse(t, mod, 'r', x, y) }

// fourPanes is a mixed layout, a | (b / (c | d)), in tree order a, b, c,
// d: a and c are not neighbours, b's bar separates stacked panes and a's
// is on the bottom edge.
func fourPanes(t *testing.T, m *model) (*tabs.Tab, []*panes.Pane) {
	t.Helper()
	tab := splitTab(t, m,
		paneSession(t, 20, 80, "sleep", "30"), paneSession(t, 20, 80, "sleep", "30"),
		paneSession(t, 20, 80, "sleep", "30"), paneSession(t, 20, 80, "sleep", "30"))
	ps := tab.Layout.Panes()
	if len(ps) != 4 {
		t.Fatalf("%d panes", len(ps))
	}
	if _, ok := tab.Layout.SplitBelow(ps[1]); !ok {
		t.Fatal("precondition: b's bar separates stacked panes")
	}
	if _, ok := tab.Layout.SplitBelow(ps[0]); ok {
		t.Fatal("precondition: a's bar is on the bottom edge")
	}
	return tab, ps
}

// contentCell is a screen cell inside p's content.
func contentCell(m *model, p *panes.Pane) (int, int) {
	r := p.Rect()
	return r.X + r.W/2, m.tabTop() + r.Y + r.H/2
}

// shownSwapTarget is the pane the tab's whole drop tints, or nil.
func shownSwapTarget(t *testing.T, tab *tabs.Tab) *panes.Pane {
	t.Helper()
	d, ok := tab.Layout.ShownDrop()
	if !ok {
		return nil
	}
	if !d.Whole || !d.OK {
		t.Fatalf("a swap target is a whole, passing drop: %+v", d)
	}
	return d.Pane
}

func assertSized(t *testing.T, ps ...*panes.Pane) {
	t.Helper()
	for _, p := range ps {
		g := p.Session.LocalGeometry()
		if g.Rows != p.Rect().H || g.Cols != p.Rect().W {
			t.Fatalf("%v: session %dx%d, rect %+v", p.Command, g.Rows, g.Cols, p.Rect())
		}
	}
}

// The same separator cell: a plain press drags the split as today, while
// Ctrl or Alt on that cell grabs the pane and a drop on the pane below
// swaps the two. The panes trade slots; the slots keep their sizes.
func TestSeparatorPlainResizesModifiedSwaps(t *testing.T) {
	for _, c := range []struct {
		name string
		mod  int
	}{{"plain", sgrPlain}, {"Ctrl", sgrCtrl}, {"Alt", sgrAlt}, {"Ctrl+Alt", sgrCtrl | sgrAlt}} {
		t.Run(c.name, func(t *testing.T) {
			m := newTestModel(t, 100, 26)
			tab := splitTab(t, m, paneSession(t, 20, 80, "sleep", "30"))
			if err := tab.Layout.Split(false, &panes.Pane{Session: paneSession(t, 20, 80, "sleep", "30"), Command: "below"}); err != nil {
				t.Fatal(err)
			}
			m.layoutTab(tab)
			upper, lower := tab.Layout.Panes()[0], tab.Layout.Panes()[1]
			ur, lr := upper.Rect(), lower.Rect()
			x, y := barCell(t, m, tab, upper, panes.BarTitle)
			lx, ly := contentCell(m, lower)
			_, _ = m.Update(modPress(t, c.mod, x, y))
			if tab.Focused() != upper || m.chrome == nil {
				t.Fatal("the press focuses its pane and starts a chrome gesture")
			}
			_, _ = m.Update(modMotion(t, c.mod, lx, ly))
			_, _ = m.Update(modRelease(t, c.mod, lx, ly))
			if m.chrome != nil || tab.Layout.Dropping() {
				t.Fatal("the release ends the gesture and its target")
			}
			if c.mod == sgrPlain {
				if tab.Layout.Panes()[0] != upper || upper.Rect().H != ly-m.tabTop() || lower.Rect().Y != upper.Rect().H+1 {
					t.Fatalf("a plain drag moves the border: %+v %+v", upper.Rect(), lower.Rect())
				}
			} else {
				if tab.Layout.Panes()[0] != lower || upper.Rect() != lr || lower.Rect() != ur || tab.Focused() != upper {
					t.Fatalf("a modified drag swaps the panes, focus follows: %+v %+v", upper.Rect(), lower.Rect())
				}
			}
			assertSized(t, upper, lower)
		})
	}
}

// A Ctrl+footer drag across a mixed layout: the first motion, even in the
// press cell, starts the swap; the whole pane under the pointer is the
// target by its content or footer, never the source, a button, a border or
// the strip; a release on a non-neighbour swaps the two.
func TestSwapDragAcrossNonNeighbours(t *testing.T) {
	m := newTestModel(t, 120, 30)
	tab, ps := fourPanes(t, m)
	a, b, c, d := ps[0], ps[1], ps[2], ps[3]
	ar, br, cr, dr := a.Rect(), b.Rect(), c.Rect(), d.Rect()
	tab.Layout.SetFocus(d)
	x, y := barCell(t, m, tab, a, panes.BarTitle)
	_, _ = m.Update(modPress(t, sgrCtrl, x, y))
	if m.chrome == nil || m.chrome.kind != chromeBarGrab || tab.Focused() != a {
		t.Fatal("Ctrl on a bottom-edge title grabs and focuses the pane")
	}
	_, _ = m.Update(modMotion(t, sgrCtrl, x, y))
	if m.chrome == nil || m.chrome.kind != chromeSwap || tab.Layout.Dropping() {
		t.Fatal("the first motion in the press cell starts the swap drag, without a target over the source")
	}
	cx, cy := contentCell(m, c)
	_, _ = m.Update(modMotion(t, sgrCtrl, cx, cy))
	if shownSwapTarget(t, tab) != c {
		t.Fatal("c's content is a target")
	}
	for name, at := range map[string][2]int{
		"a button":  func() [2]int { x, y := barCell(t, m, tab, b, panes.BarZoom); return [2]int{x, y} }(),
		"a border":  {ar.X + ar.W, m.tabTop() + 2},
		"the strip": {cx, m.tabStripRow()},
		"the source": func() [2]int {
			x, y := contentCell(m, a)
			return [2]int{x, y}
		}(),
	} {
		_, _ = m.Update(modMotion(t, sgrCtrl, cx, cy))
		_, _ = m.Update(modMotion(t, sgrCtrl, at[0], at[1]))
		if tab.Layout.Dropping() {
			t.Fatalf("%s is no target", name)
		}
	}
	bx, by := barCell(t, m, tab, d, panes.BarTitle)
	_, _ = m.Update(modMotion(t, sgrCtrl, bx, by))
	if shownSwapTarget(t, tab) != d {
		t.Fatal("another pane's footer title is a target")
	}
	gen := tab.Layout.Generation()
	_, _ = m.Update(modRelease(t, sgrCtrl, cx, cy))
	if got := tab.Layout.Panes(); got[0] != c || got[1] != b || got[2] != a || got[3] != d {
		t.Fatalf("a and c swap: %v", got)
	}
	if a.Rect() != cr || c.Rect() != ar || b.Rect() != br || d.Rect() != dr {
		t.Fatalf("the slots keep their sizes: a %+v c %+v", a.Rect(), c.Rect())
	}
	if tab.Focused() != a || tab.Layout.Generation() == gen || tab.Layout.Dropping() || m.chrome != nil {
		t.Fatal("focus follows the dragged pane; the target is cleared")
	}
	if _, ok := m.mouseOwners[tea.MouseLeft]; ok {
		t.Fatal("the release ends the consumed owner")
	}
	assertSized(t, a, b, c, d)
}

// The gesture is chosen once, at the press: a modifier pressed during a
// plain resize keeps it a resize, and a swap whose modifier is released
// mid-drag still swaps.
func TestSwapModifierChangesMidDrag(t *testing.T) {
	m := newTestModel(t, 120, 30)
	tab, ps := fourPanes(t, m)
	a, b, c := ps[0], ps[1], ps[2]
	x, y := barCell(t, m, tab, b, panes.BarTitle)
	cx, cy := contentCell(m, c)
	_, _ = m.Update(modPress(t, sgrPlain, x, y))
	_, _ = m.Update(modMotion(t, sgrCtrl, x, y+2))
	_, _ = m.Update(modRelease(t, sgrCtrl, x, y+2))
	if tab.Layout.Panes()[1] != b || b.Rect().H != y+2-m.tabTop() {
		t.Fatalf("a plain press stays a resize: %+v", b.Rect())
	}
	ar, cr := a.Rect(), c.Rect()
	ax, ay := barCell(t, m, tab, a, panes.BarTitle)
	_, _ = m.Update(modPress(t, sgrAlt, ax, ay))
	_, _ = m.Update(modMotion(t, sgrPlain, cx, cy))
	_, _ = m.Update(modRelease(t, sgrPlain, cx, cy))
	if a.Rect() != cr || c.Rect() != ar {
		t.Fatal("a modified press stays a swap when the modifier is released")
	}
}

// A modified click without motion only focuses; a drop on the source
// changes nothing; Esc, host focus loss, a tab switch and a layout change
// cancel and clear the target, and the release swaps nothing.
func TestSwapClickSelfDropAndCancel(t *testing.T) {
	m := newTestModel(t, 120, 30)
	tab, ps := fourPanes(t, m)
	a, c := ps[0], ps[2]
	tab.Layout.SetFocus(c)
	x, y := barCell(t, m, tab, a, panes.BarTitle)
	gen := tab.Layout.Generation()
	_, _ = m.Update(modPress(t, sgrCtrl, x, y))
	_, _ = m.Update(modRelease(t, sgrCtrl, x, y))
	if tab.Focused() != a || tab.Layout.Generation() != gen || m.chrome != nil {
		t.Fatal("a click without motion only focuses")
	}
	sx, sy := contentCell(m, a)
	_, _ = m.Update(modPress(t, sgrCtrl, x, y))
	_, _ = m.Update(modMotion(t, sgrCtrl, sx, sy))
	_, _ = m.Update(modRelease(t, sgrCtrl, sx, sy))
	if tab.Layout.Generation() != gen || tab.Layout.Panes()[0] != a {
		t.Fatal("a drop on the source changes nothing")
	}

	cx, cy := contentCell(m, c)
	addExitedTab(t, m, "other")
	m.tabs.Select(m.tabs.Index(tab))
	m.focusPalette = false
	for name, cancel := range map[string]func(){
		"Esc":        func() { _, _ = m.Update(key(tea.KeyEscape, 0, "")) },
		"focus loss": func() { _, _ = m.Update(tea.BlurMsg{}) },
		"tab switch": func() {
			m.tabs.Select(m.tabs.Index(tab) + 1)
			_, _ = m.Update(modMotion(t, sgrCtrl, cx, cy))
		},
		"layout change": func() {
			tab.Layout.Equalize()
			_, _ = m.Update(modMotion(t, sgrCtrl, cx, cy))
		},
	} {
		m.tabs.Select(m.tabs.Index(tab))
		gen := tab.Layout.Generation()
		_, _ = m.Update(modPress(t, sgrCtrl, x, y))
		_, _ = m.Update(modMotion(t, sgrCtrl, cx, cy))
		if shownSwapTarget(t, tab) != c {
			t.Fatalf("%s: precondition: c is the target", name)
		}
		cancel()
		if m.chrome != nil || tab.Layout.Dropping() {
			t.Fatalf("%s cancels the drag and clears its target", name)
		}
		gen = max(gen, tab.Layout.Generation())
		m.tabs.Select(m.tabs.Index(tab))
		_, _ = m.Update(modRelease(t, sgrCtrl, cx, cy))
		if tab.Layout.Panes()[0] != a || tab.Layout.Generation() != gen {
			t.Fatalf("%s: the release after a cancel swaps nothing", name)
		}
		if _, ok := m.mouseOwners[tea.MouseLeft]; ok {
			t.Fatalf("%s: the cancelled gesture's release is consumed", name)
		}
	}
}

// A host resize mid-drag: the release resolves its target in the current
// rectangles. A captured pane closing mid-drag cancels the gesture.
func TestSwapAcrossHostResizeAndPaneClose(t *testing.T) {
	m := newTestModel(t, 120, 30)
	tab, ps := fourPanes(t, m)
	a, c, d := ps[0], ps[2], ps[3]
	x, y := barCell(t, m, tab, a, panes.BarTitle)
	cx, cy := contentCell(m, c)
	_, _ = m.Update(modPress(t, sgrCtrl, x, y))
	_, _ = m.Update(modMotion(t, sgrCtrl, cx, cy))
	_, _ = m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	if m.chrome == nil {
		t.Fatal("a host resize keeps the drag")
	}
	m.laidOut(tab)
	cr := c.Rect()
	cx, cy = contentCell(m, c)
	_, _ = m.Update(modRelease(t, sgrCtrl, cx, cy))
	if a.Rect() != cr || tab.Layout.Panes()[2] != a {
		t.Fatalf("the release over c's current cells swaps: %+v want %+v", a.Rect(), cr)
	}
	assertSized(t, a, c)

	x, y = barCell(t, m, tab, d, panes.BarTitle)
	ax, ay := contentCell(m, c)
	_, _ = m.Update(modPress(t, sgrCtrl, x, y))
	_, _ = m.Update(modMotion(t, sgrCtrl, ax, ay))
	d.Exited = true
	m.detachPane(tab, d)
	_, _ = m.Update(modMotion(t, sgrCtrl, ax, ay+1))
	if m.chrome != nil || tab.Layout.Dropping() {
		t.Fatal("the dragged pane closing cancels the drag")
	}
	gen := tab.Layout.Generation()
	_, _ = m.Update(modRelease(t, sgrCtrl, ax, ay+1))
	if tab.Layout.Generation() != gen {
		t.Fatal("the release after the close swaps nothing")
	}
}

// Footer buttons keep their actions with either modifier, and an empty
// pane is a target.
func TestSwapLeavesButtonsAndTakesAnEmptyPane(t *testing.T) {
	m := newTestModel(t, 100, 26)
	tab, left, right := twoPanes(t, m)
	for _, mod := range []int{sgrCtrl, sgrAlt} {
		x, y := barCell(t, m, tab, left, panes.BarZoom)
		_, _ = m.Update(modPress(t, mod, x, y))
		_, _ = m.Update(modRelease(t, mod, x, y))
		if tab.Layout.Zoomed() != left {
			t.Fatalf("mod %d: ⤢ zooms", mod)
		}
		x, y = barCell(t, m, tab, left, panes.BarZoom)
		_, _ = m.Update(modPress(t, mod, x, y))
		_, _ = m.Update(modRelease(t, mod, x, y))
		if tab.Layout.Zoomed() != nil {
			t.Fatalf("mod %d: ⤢ again restores", mod)
		}
	}
	tab.Layout.SetFocus(left)
	m.openPlaceholder(tab, true)
	empty := tab.Focused()
	if !empty.Empty() {
		t.Fatal("precondition: an empty pane")
	}
	m.focusPalette = false
	er := empty.Rect()
	x, y := barCell(t, m, tab, right, panes.BarTitle)
	ex, ey := contentCell(m, empty)
	_, _ = m.Update(modPress(t, sgrCtrl, x, y))
	_, _ = m.Update(modMotion(t, sgrCtrl, ex, ey))
	if shownSwapTarget(t, tab) != empty {
		t.Fatal("the empty pane is a target")
	}
	_, _ = m.Update(modRelease(t, sgrCtrl, ex, ey))
	if right.Rect() != er || tab.Focused() != right {
		t.Fatalf("the pane takes the empty pane's slot: %+v want %+v", right.Rect(), er)
	}
}

// A swap delivers nothing to either child, and an application drag begun
// in a pane's content with Ctrl stays the application's across a footer.
func TestSwapDeliversNothingToChildren(t *testing.T) {
	m, left, right, leftInput, rightInput := twoCapturePanes(t)
	tab := m.tabs.Current()
	x, y := barCell(t, m, tab, left, panes.BarTitle)
	rx, ry := contentCell(m, right)
	lr, rr := left.Rect(), right.Rect()
	_, _ = m.Update(modPress(t, sgrCtrl, x, y))
	_, _ = m.Update(modMotion(t, sgrCtrl, rx, ry))
	_, _ = m.Update(modRelease(t, sgrCtrl, rx, ry))
	if left.Rect() != rr || right.Rect() != lr {
		t.Fatal("the panes swap")
	}
	// The right pane is now on the left: a Ctrl drag from its content over
	// its own footer belongs to its application.
	top := m.tabTop()
	_, _ = m.Update(modPress(t, sgrCtrl, 2, top+1))
	if m.chrome != nil {
		t.Fatal("a content press is never chrome")
	}
	_, _ = m.Update(modMotion(t, sgrCtrl, 2, top+right.Bar().Y))
	_, _ = m.Update(modRelease(t, sgrCtrl, 2, top+right.Bar().Y))
	if m.chrome != nil || tab.Layout.Panes()[0] != right {
		t.Fatal("crossing a footer never turns into a chrome gesture")
	}
	if got := leftInput(); got != "" {
		t.Fatalf("the dragged pane's child got %q", got)
	}
	by := right.Rect().H // the footer row clamps to the content's last row
	if got, want := rightInput(), fmt.Sprintf("\x1b[<16;3;2M\x1b[<48;3;%dM\x1b[<16;3;%dm", by, by); got != want {
		t.Fatalf("the application's own drag got %q, want %q", got, want)
	}
}

// An ended view's Close and Re-attach buttons sit on its last content row:
// they are buttons, not swap targets. Moving onto one clears the target, and
// a release there swaps nothing, also straight after a motion over valid
// content. The content beside them stays a target.
func TestSwapSkipsEndedViewButtons(t *testing.T) {
	old := executable
	t.Cleanup(func() { executable = old })
	executable = func() (string, error) { return truePath(t), nil } // never the test binary
	m := newTestModel(t, 100, 26)
	ended := endedAttach(t, "box", "attach", "api")
	tab, live := splitWithEnded(t, m, ended)
	slots := m.endedButtonSlots()
	if len(slots) != 2 || slots[0].label != endedCloseButton || slots[1].label != reattachButton {
		t.Fatalf("precondition: Close and Re-attach: %+v", slots)
	}
	top := m.tabTop()
	ex, ey := contentCell(m, ended)
	last := slots[1]
	beside := [2]int{last.x + len(last.label) + 1, top + last.y}
	x, y := barCell(t, m, tab, live, panes.BarTitle)
	for _, s := range slots {
		bx, by := s.x+1, top+s.y
		// Moving onto the button clears the target; the release there
		// swaps nothing.
		_, _ = m.Update(modPress(t, sgrCtrl, x, y))
		_, _ = m.Update(modMotion(t, sgrCtrl, ex, ey))
		if shownSwapTarget(t, tab) != ended {
			t.Fatalf("%q: precondition: the ended view's content is a target", s.label)
		}
		_, _ = m.Update(modMotion(t, sgrCtrl, bx, by))
		if tab.Layout.Dropping() {
			t.Fatalf("%q clears the target", s.label)
		}
		_, _ = m.Update(modRelease(t, sgrCtrl, bx, by))
		if tab.Layout.Panes()[0] != live || !ended.Exited {
			t.Fatalf("a release on %q swaps nothing and runs nothing", s.label)
		}
		// A release on the button straight after valid content.
		_, _ = m.Update(modPress(t, sgrCtrl, x, y))
		_, _ = m.Update(modMotion(t, sgrCtrl, ex, ey))
		_, _ = m.Update(modRelease(t, sgrCtrl, bx, by))
		if tab.Layout.Panes()[0] != live || tab.Layout.Dropping() || m.chrome != nil {
			t.Fatalf("a release on %q after a target swaps nothing", s.label)
		}
	}
	_, _ = m.Update(modPress(t, sgrCtrl, x, y))
	_, _ = m.Update(modMotion(t, sgrCtrl, beside[0], beside[1]))
	if shownSwapTarget(t, tab) != ended {
		t.Fatal("the content beside the buttons is a target")
	}
	_, _ = m.Update(modRelease(t, sgrCtrl, beside[0], beside[1]))
	if tab.Layout.Panes()[0] != ended || tab.Focused() != live {
		t.Fatal("a release beside the buttons swaps")
	}
}
