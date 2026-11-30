// archyAstra's and archyAstra2's review fixtures for B2b-2a r2, kept as
// regression tests.

package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestConfirmReview3ConfirmSizeTransition(t *testing.T) {
	for _, redraw := range []bool{true} {
		t.Run(fmt.Sprint("paint-", redraw), func(t *testing.T) {
			f := newPresentFixture(t, "yoloctl chat --space dev")
			f.confirm(1, "box exec review --space dev -- date")
			f.m.View()
			f.key(tea.KeyTab, false)
			frame := f.m.View().Content
			if !strings.Contains(frame, "\x1b[7m[ Run as me ]") {
				t.Fatalf("focus not visible before resize: %s", ansi.Strip(frame))
			}
			f.m.Update(tea.WindowSizeMsg{Width: 14, Height: 9})
			if redraw {
				frame = f.m.View().Content
				if strings.Contains(frame, "[ Run as me ]") {
					t.Fatalf("control still fits, adjust fixture: %s", ansi.Strip(frame))
				}
			}
			f.key(tea.KeyEnter, false)
			if len(f.m.tabs.Tabs) != 1 {
				defer f.m.tabs.Focused().Session.Close()
				t.Fatal("opened the dummy tab after shrinking past minimum approval size")
			}
		})
	}
}

func TestConfirmReview3HostKeepsFirstOfTwoPendingRequests(t *testing.T) {
	f := newPresentFixture(t, "yoloctl follow --space dev -- /workdir/notes.md")
	f.confirm(1, "box exec review --space dev -- date")
	f.confirm(2, "box exec review --space dev -- pwd")
	d := f.m.browserDialog
	if d == nil || d.present == nil || d.present.gesture != 1 || !strings.Contains(strings.Join(d.present.lines, " "), "-- date") || !strings.Contains(f.lastNotice(), "another prompt is open") {
		t.Fatalf("host pending %#v notice %q", d, f.lastNotice())
	}
	f.key(tea.KeyEscape, false)
}
