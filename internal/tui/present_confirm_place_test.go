package tui

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/tui/panes"
)

const placeLine = "box destroy review --space dev --force"

// screen is the painted window, and the first and last row and the first
// column of the question in it (-1 when it is not there).
func (f *presentFixture) screen() (rows []string, top, bottom, left int) {
	rows = strings.Split(ansi.Strip(f.m.View().Content), "\n")
	top, bottom, left = -1, -1, -1
	for y, row := range rows {
		i := strings.Index(row, presentTitle)
		if i < 0 {
			continue
		}
		top, left = y, ansi.StringWidth(row[:strings.LastIndex(row[:i], "╭")])
		for b := y; b < len(rows); b++ {
			if ansi.Cut(rows[b], left, left+1) == "╰" {
				bottom = b
				break
			}
		}
		return
	}
	return
}

// mousePane makes the view's program own the mouse, as chat and Follow do.
func (f *presentFixture) mousePane(t *testing.T) *panes.Pane {
	t.Helper()
	source := paneSession(t, 24, 100, "sh", "-c", `stty -echo; printf '\033[?1002h\033[?1006hready'; sleep 20`)
	_, p := f.m.tabs.Owner(func(p *panes.Pane) bool { return p.Session == f.source })
	p.Session, f.source = source, source
	f.m.focusPalette = false // with the palette focused, a click only focuses the pane
	f.m.layoutTab(f.m.tabs.Current())
	waitFor(t, func() bool { return source.MouseMode().Tracking != 0 })
	return p
}

// The question opens on the row under the clicked chip, or above it when it
// has no room below. The chip stays visible and the tabs do not move.
func TestConfirmOpensBesideTheClickedChip(t *testing.T) {
	for _, tc := range []struct {
		name  string
		row   int // the clicked row in the pane; negative counts from the bottom
		below bool
	}{
		{"near the top", 3, true},
		{"in the last row", -1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPresentFixture(t, "yoloctl chat --space dev")
			p := f.mousePane(t)
			before, _, _, _ := f.screen()
			y := f.m.tabTop() + p.Rect().Y + tc.row
			if tc.row < 0 {
				y += p.Rect().H
			}
			const x = 12
			f.m.Update(click(x, y))
			f.m.Update(releaseAt(x, y))
			f.confirm(1, placeLine)
			rows, top, bottom, left := f.screen()
			if top < 0 || bottom < 0 {
				t.Fatalf("no question on the screen:\n%s", strings.Join(rows, "\n"))
			}
			if tc.below && top != y+1 || !tc.below && bottom != y-1 {
				t.Errorf("the question is on rows %d to %d, the click on row %d", top, bottom, y)
			}
			if left != x {
				t.Errorf("the question starts at column %d, the click was at %d", left, x)
			}
			if !slices.Equal(rows[:f.m.tabTop()], before[:f.m.tabTop()]) {
				t.Errorf("the rows above the pane changed:\n%s\n---\n%s", strings.Join(before[:f.m.tabTop()], "\n"), strings.Join(rows[:f.m.tabTop()], "\n"))
			}
			f.key(tea.KeyEscape, false)
			if after, _, _, _ := f.screen(); f.m.browserDialog != nil || !slices.Equal(after, before) {
				t.Error("Esc did not bring the window back as it was")
			}
		})
	}
}

// A chip chosen with the keyboard has no clicked cell, not even the one of an
// older click: the question opens at its pane's top left, like the close popup.
func TestConfirmFromTheKeyboardOpensAtThePanesTopLeft(t *testing.T) {
	f := newPresentFixture(t, "yoloctl chat --space dev")
	p := f.mousePane(t)
	f.m.Update(click(12, f.m.tabTop()+5))
	f.m.Update(releaseAt(12, f.m.tabTop()+5))
	f.key(tea.KeyEnter, false)
	f.confirm(1, placeLine)
	if rows, top, _, left := f.screen(); top != f.m.tabTop()+p.Rect().Y+1 || left != p.Rect().X+1 {
		t.Fatalf("the question starts at row %d, column %d:\n%s", top, left, strings.Join(rows, "\n"))
	}
}

// In a split window the question stays in the pane that asked. A pane too
// small to show all of it centers it over the tab area, where all of it fits.
func TestConfirmInASplitWindow(t *testing.T) {
	for _, tc := range []struct {
		name     string
		vertical bool
		inside   bool
	}{{"side by side", true, true}, {"one above the other", false, false}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPresentFixture(t, "yoloctl chat --space dev")
			tab := f.m.tabs.Current()
			_, p := f.m.tabs.Owner(func(p *panes.Pane) bool { return p.Session == f.source })
			if err := tab.Layout.Split(tc.vertical, &panes.Pane{Session: paneSession(t, 10, 40, "sleep", "20"), Command: "next"}); err != nil {
				t.Fatal(err)
			}
			f.m.layoutTab(tab)
			f.m.lastPress = &panePress{session: f.source, x: 4, y: 2}
			f.confirm(1, placeLine)
			o, r := f.m.presentOverlay(), p.Rect()
			if in := o.x >= r.X && o.x+o.w <= r.X+r.W && o.y >= r.Y && o.y+o.h <= r.Y+r.H; in != tc.inside {
				t.Fatalf("question %d,%d %d×%d, pane %+v", o.x, o.y, o.w, o.h, r)
			}
			f.painted(t, presentLosses["declaration"][:20], "Cancel", "Run as me")
			if strings.Contains(strings.Join(o.frame.Lines, "\n"), "↓ more") {
				t.Fatal("the question is clipped although the window has room")
			}
		})
	}
}

// The window changes its size while the question is open: it stays whole and
// on the screen, and its buttons take the clicks where they are painted now.
func TestConfirmFollowsAResize(t *testing.T) {
	f := newPresentFixture(t, "yoloctl chat --space dev")
	f.m.lastPress = &panePress{session: f.source, x: 60, y: 20}
	f.confirm(1, placeLine)
	f.painted(t, "Run as me")
	for _, size := range []tea.WindowSizeMsg{{Width: 60, Height: 16}, {Width: 120, Height: 40}} {
		f.m.Update(size)
		o := f.m.presentOverlay()
		if aw, ah := f.m.tabArea(); o.x < 0 || o.y < 0 || o.x+o.w > aw || o.y+o.h > ah {
			t.Fatalf("at %d×%d the question is at %d,%d %d×%d", size.Width, size.Height, o.x, o.y, o.w, o.h)
		}
		f.painted(t, "Cancel", "Run as me")
	}
	f.m.browserDialog.present.opened = f.m.browserDialog.present.opened.Add(-presentDoubleClick)
	f.clickPainted(t, "Cancel")
	if f.m.browserDialog != nil {
		t.Fatal("a click on Cancel left the question open")
	}
}

// A window or a pane too narrow for the buttons never wraps the command, where
// a wide character would not fit. The question comes back whole when there is
// room again, with Cancel selected.
func TestConfirmWithAWidePathInANarrowPlace(t *testing.T) {
	const line = "box cp review:/tmp/表 - --space dev"
	open := func(t *testing.T) *presentFixture {
		t.Helper()
		f := newPresentFixture(t, "yoloctl chat --space dev")
		f.m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
		f.m.lastPress = &panePress{session: f.source, x: 4, y: 2}
		f.confirm(1, line)
		f.painted(t, "review:/tmp/表", "Cancel", "Run as me")
		return f
	}
	t.Run("window", func(t *testing.T) {
		f := open(t)
		f.key(tea.KeyTab, false) // Run as me
		f.m.Update(tea.WindowSizeMsg{Width: 5, Height: 40})
		if text := popupText(f.m); strings.Contains(text, "Run as me") || f.m.browserDialog.present.ready {
			t.Fatalf("five columns still offer the command:\n%s", text)
		}
		f.m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
		f.painted(t, "review:/tmp/表", "Cancel", "Run as me")
		if f.m.browserDialog.present.run {
			t.Fatal("Cancel is not selected after the window grew again")
		}
		f.key(tea.KeyEscape, false)
		if len(f.m.tabs.Tabs) != 1 || f.m.browserDialog != nil {
			t.Fatal("Esc did not close the question without a run")
		}
	})
	t.Run("pane", func(t *testing.T) {
		f := open(t)
		tab := f.m.tabs.Current()
		_, p := f.m.tabs.Owner(func(p *panes.Pane) bool { return p.Session == f.source })
		if err := tab.Layout.Split(true, &panes.Pane{Session: paneSession(t, 10, 40, "sleep", "20"), Command: "next"}); err != nil {
			t.Fatal(err)
		}
		f.m.layoutTab(tab)
		tab.Layout.ResizeFocused(panes.Left, 120)
		width := 120
		for ; p.Rect().W > 7 && width > 40; width-- {
			f.m.Update(tea.WindowSizeMsg{Width: width - 1, Height: 40})
		}
		if p.Rect().W != 7 {
			t.Fatalf("the pane is %d columns wide in a window of %d", p.Rect().W, width)
		}
		o := f.m.presentOverlay()
		if aw, _ := f.m.tabArea(); o.x != (aw-o.w)/2 {
			t.Errorf("the question is at column %d, %d wide, in %d columns: not centered", o.x, o.w, aw)
		}
		f.painted(t, "review:/tmp/表", "Cancel", "Run as me")
	})
}
