package tui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/session"
	"github.com/leogr/yoloctl/internal/termio"
	"github.com/leogr/yoloctl/internal/tui/term"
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
		standalone bool // a window of one view, without tabs
		open       bool // the popup is still open afterwards
		tabs       int
	}{
		{"Run as me", "Run as me", 0, false, false, 2},
		{"Cancel", "Cancel", 0, false, false, 1},
		{"Run as me on its own row", "Run as me", 20, false, false, 2},
		{"Cancel on its own row", "Cancel", 20, false, false, 1},
		{"the command", "recreate", 0, false, true, 1},
		{"Cancel in a window of one view", "Cancel", 0, true, false, 1},
		{"the command in a window of one view", "recreate", 0, true, true, 1},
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

// The popup can open over the chip, so Run as me may be painted where the chip
// was. The second press of a double click on the chip runs nothing.
func TestConfirmPopupIgnoresTheChipsDoubleClick(t *testing.T) {
	f := newPresentFixture(t, "yoloctl chat --space dev")
	f.confirm(1, "box destroy review --space dev")
	f.clickPainted(t, "Run as me")
	if f.m.browserDialog == nil || len(f.m.tabs.Tabs) != 1 {
		t.Fatal("a double click on the chip confirmed the command")
	}
}

// painted fails unless each text is on the screen.
func (f *presentFixture) painted(t *testing.T, texts ...string) {
	t.Helper()
	screen := ansi.Strip(f.m.View().Content)
	for _, text := range texts {
		if !strings.Contains(screen, text) {
			t.Fatalf("%q is not on the screen:\n%s", text, screen)
		}
	}
}

// Two chips are clicked before the first popup is up: a Confirm, then a Run.
// The Run's tab opens behind the popup. The popup still takes every click, so
// its command, losses and buttons stay on the screen until the person decides.
func TestConfirmPopupStaysShownWhenATabOpens(t *testing.T) {
	for _, tc := range []struct {
		name  string
		close func(*testing.T, *presentFixture)
		tabs  int
	}{
		{"Cancel", func(t *testing.T, f *presentFixture) { f.clickPainted(t, "Cancel") }, 2},
		{"Esc", func(_ *testing.T, f *presentFixture) { f.key(tea.KeyEscape, false) }, 2},
		{"Run as me", func(t *testing.T, f *presentFixture) { f.clickPainted(t, "Run as me") }, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPresentFixture(t, "yoloctl chat --space dev")
			now := time.Unix(1000, 0)
			old := clock
			clock = func() time.Time { return now }
			t.Cleanup(func() { clock = old })
			ask := termio.TabRequest{Op: "present", PresentLine: "box destroy review --space dev --force", PresentDisk: presentDisk, PresentBoxID: presentBox,
				PresentGesture: 1, PresentClass: termio.PresentConfirm, PresentWarning: "container,cache,declaration"}
			run := termio.TabRequest{Op: "present", PresentLine: "box list --space dev", PresentDisk: presentDisk, PresentGesture: 2}
			for _, r := range []termio.TabRequest{ask, run} {
				f.m.Update(tabRequestMsg{generation: f.m.spaceGeneration, req: r, from: f.source})
			}
			if len(f.m.tabs.Tabs) != 2 {
				t.Fatal("control: the Run opened no tab", f.lastNotice())
			}
			t.Cleanup(func() {
				for _, tab := range f.m.tabs.Tabs[1:] {
					tab.Layout.Focus().Session.Close()
				}
			})
			now = now.Add(time.Second)
			f.painted(t, "yoloctl box destroy review --space dev --force", presentLosses["container"][:30], "Cancel", "Run as me")
			tc.close(t, f)
			if f.m.browserDialog != nil || f.m.focusPalette || len(f.m.tabs.Tabs) != tc.tabs {
				t.Fatalf("popup open %v, palette focused %v, tabs %d; want %d tabs and the newest focused",
					f.m.browserDialog != nil, f.m.focusPalette, len(f.m.tabs.Tabs), tc.tabs)
			}
		})
	}
}

// A box asks to open a link while a Confirm is open, so its prompt waits.
// Run as me opens a tab and the prompt: it takes every key, so it is shown.
func TestLinkPromptIsShownAfterRunAsMe(t *testing.T) {
	f := newPresentFixture(t, "yoloctl chat --space dev")
	f.confirm(1, "box recreate review --space dev -f --no-attach")
	f.m.browserPrompts = map[*term.Session]browserPrompt{f.source: {surface: f.source,
		request: session.BrowserRequest{ID: "1", URL: "https://example.test/x"}, done: make(chan struct{})}}
	f.painted(t, "Run as me")
	f.key(tea.KeyTab, false)
	f.key(tea.KeyEnter, false)
	if len(f.m.tabs.Tabs) != 2 {
		t.Fatal("control: Run as me opened no tab", f.lastNotice())
	}
	defer f.m.tabs.Focused().Session.Close()
	f.painted(t, "example.test")
	f.key(tea.KeyEscape, false)
	if f.m.browserDialog != nil || f.m.focusPalette {
		t.Fatal("after the prompt the focus is not in the new tab")
	}
}
