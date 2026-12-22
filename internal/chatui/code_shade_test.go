package chatui

import (
	"image/color"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// A terminal that reports the 16-color profile gets the basic gray code
// shade, and a richer profile the derived one again; the background the
// terminal reported is kept.
func TestChatCodeShadeFollowsTheColorProfile(t *testing.T) {
	m, _ := readyModel()
	m.Update(tea.BackgroundColorMsg{Color: color.RGBA{R: 250, G: 250, B: 250, A: 255}})
	m.Update(IncomingMsg{Message: Message{ID: "a", Nick: "x", Text: "run `go test` now"}})
	derived := m.theme.Code
	code := func(bg spaceview.Color) string {
		return spaceview.StyleText("go test", spaceview.Style{FG: m.theme.Brand, BG: bg})
	}
	if m.theme.Dark || !strings.Contains(m.View().Content, code(derived)) {
		t.Fatalf("code is not shaded on the light background:\n%q", m.View().Content)
	}
	for _, c := range []struct {
		profile colorprofile.Profile
		want    spaceview.Color
	}{{colorprofile.ANSI, spaceview.PaletteColor(7)}, {colorprofile.TrueColor, derived}} {
		m.Update(tea.ColorProfileMsg{Profile: c.profile})
		if !strings.Contains(m.View().Content, code(c.want)) {
			t.Fatalf("%v: code shade is not %v:\n%q", c.profile, c.want, m.View().Content)
		}
	}
}
