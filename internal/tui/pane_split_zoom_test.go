package tui

import (
	"testing"
)

// A split while a pane is zoomed is refused because of the zoom, at any size.
func TestBughuntF9SplitWhileZoomedNamesTheZoom(t *testing.T) {
	for _, binding := range []rune{'|', '-'} {
		m := newTestModel(t, 200, 60)
		tab := splitTab(t, m, paneSession(t, 20, 80, "sleep", "30"), paneSession(t, 20, 80, "sleep", "30"))
		m.focusPalette = false
		tab.Layout.ToggleZoom()
		prefixed(m, key(binding, 0, string(binding)))
		if got := shownNotice(m); got != "zoomed: press z first" {
			t.Errorf("%q at 200x60: %q", binding, got)
		}
	}
}
