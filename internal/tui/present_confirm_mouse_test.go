package tui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// clickPainted presses and releases the left button in the middle of the
// lowest painted text on the screen, as a person clicking a button does.
func (f *presentFixture) clickPainted(t *testing.T, text string) {
	t.Helper()
	rows := strings.Split(ansi.Strip(f.m.View().Content), "\n")
	for y := len(rows) - 1; y >= 0; y-- {
		if i := strings.LastIndex(rows[y], text); i >= 0 {
			x := ansi.StringWidth(rows[y][:i]) + ansi.StringWidth(text)/2
			f.m.Update(click(x, y))
			if owner, ok := f.m.mouseOwners[tea.MouseLeft]; !ok || owner != (mouseOwner{}) {
				t.Fatalf("the press on %q went past the popup: %v", text, f.m.mouseOwners)
			}
			f.m.Update(releaseAt(x, y))
			return
		}
	}
	t.Fatalf("%q is not on the screen:\n%s", text, strings.Join(rows, "\n"))
}

// A click on a painted button of the Confirm popup acts on it, as Enter
// does; the other button need not have focus first. A click on the body does
// nothing.
func TestConfirmPopupButtonsTakeClicks(t *testing.T) {
	line := "box recreate review --space dev -f --no-attach"
	for _, tc := range []struct {
		name, text string
		width      int
		standalone bool // the popup is at the bottom
		open       bool // the popup is still open afterwards
		tabs       int
	}{
		{"Run as me", "Run as me", 0, false, false, 2},
		{"Cancel", "Cancel", 0, false, false, 1},
		{"Run as me on its own row", "Run as me", 20, false, false, 2},
		{"Cancel on its own row", "Cancel", 20, false, false, 1},
		{"the command", "recreate", 0, false, true, 1},
		{"Cancel at the bottom", "Cancel", 0, true, false, 1},
		{"the command at the bottom", "recreate", 0, true, true, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPresentFixture(t, "yoloctl chat --space dev")
			if tc.width > 0 {
				f.m.width = tc.width
			}
			now := time.Unix(1000, 0)
			old := clock
			clock = func() time.Time { return now }
			t.Cleanup(func() { clock = old })
			f.confirm(1, line)
			now = now.Add(presentDoubleClick)
			f.m.standalone = tc.standalone
			f.clickPainted(t, tc.text)
			if len(f.m.tabs.Tabs) == 2 {
				defer f.m.tabs.Focused().Session.Close()
			}
			if open := f.m.browserDialog != nil; open != tc.open || len(f.m.tabs.Tabs) != tc.tabs {
				t.Fatalf("popup open %v, tabs %d; want open %v, tabs %d", open, len(f.m.tabs.Tabs), tc.open, tc.tabs)
			}
			if tc.tabs == 2 {
				if p := f.m.tabs.Focused(); strings.Join(p.Args, " ") != line || !p.Presented {
					t.Fatal("ran", p.Args)
				}
			}
			if len(f.m.mouseOwners) != 0 {
				t.Fatal("the click left a held gesture behind", f.m.mouseOwners)
			}
		})
	}
}

// The popup opens over the chat, so Run as me may be painted where the chip
// was. The second press of a double click on the chip runs nothing.
func TestConfirmPopupIgnoresTheChipsDoubleClick(t *testing.T) {
	f := newPresentFixture(t, "yoloctl chat --space dev")
	f.confirm(1, "box destroy review --space dev")
	f.clickPainted(t, "Run as me")
	if f.m.browserDialog == nil || len(f.m.tabs.Tabs) != 1 {
		t.Fatal("a double click on the chip confirmed the command")
	}
}
