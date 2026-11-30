// archyAstra's and archyAstra2's review fixtures for B2b-2a r1, kept as
// regression tests.

package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestConfirmReviewConfirmInHostView(t *testing.T) {
	for _, tc := range []struct {
		name          string
		width, height int
		paletteMax    string
	}{
		{"default20", 20, 12, ""}, {"default40", 40, 12, ""}, {"shortPalette", 80, 24, "4"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPresentFixture(t, "yoloctl chat --space dev")
			f.m.cfg.PaletteMaxHeight = tc.paletteMax
			f.m.Update(tea.WindowSizeMsg{Width: tc.width, Height: tc.height})
			f.confirm(1, "box destroy review --space dev --keep-manifest")
			var seen strings.Builder
			for range 48 {
				seen.WriteString(ansi.Strip(f.m.View().Content) + "\n")
				f.key(tea.KeyDown, false)
			}
			for _, word := range []string{"--keep-manifest", "dev/review", "separate cache"} {
				if !strings.Contains(seen.String(), word) {
					t.Errorf("never displayed %q", word)
				}
			}
			f.key(tea.KeyTab, false)
			screen := f.m.View().Content
			if !strings.Contains(screen, "\x1b[7m[ Run as me ]") {
				t.Errorf("focused button not visible as selected:\n%s", ansi.Strip(screen))
			}
		})
	}
}
