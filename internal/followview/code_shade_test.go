package followview

import (
	"bytes"
	"context"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/leogr/yoloctl/internal/termio"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// A terminal that reports the 16-color profile gets the basic gray code
// shade, and a richer profile the derived one again.
func TestFollowCodeShadeFollowsTheColorProfile(t *testing.T) {
	m, _ := fileModel(t, "run `go test` now\n", Markdown)
	code := func(bg spaceview.Color) string {
		return spaceview.StyleText("go test", spaceview.Style{FG: m.theme.Brand, BG: bg})
	}
	derived := m.theme.Code
	if !strings.Contains(m.View().Content, code(derived)) {
		t.Fatalf("code is not shaded:\n%q", m.View().Content)
	}
	for _, c := range []struct {
		profile colorprofile.Profile
		want    spaceview.Color
	}{{colorprofile.ANSI, spaceview.PaletteColor(8)}, {colorprofile.ANSI256, derived}} {
		_, cmd := m.Update(tea.ColorProfileMsg{Profile: c.profile})
		applyWork(t, m, cmd)
		if !strings.Contains(m.View().Content, code(c.want)) {
			t.Fatalf("%v: code shade is not %v:\n%q", c.profile, c.want, m.View().Content)
		}
	}
}

// quitWhenDrawn ends the program once Follow has its color profile and has
// drawn the code.
type quitWhenDrawn struct {
	*Model
	profiled *bool
}

func (q quitWhenDrawn) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if _, ok := msg.(tea.ColorProfileMsg); ok {
		*q.profiled = true
	}
	_, cmd := q.Model.Update(msg)
	if *q.profiled && q.view != nil && strings.Contains(q.View().Content, "go test") {
		return q, tea.Quit
	}
	return q, cmd
}

// Inside the TUI on a 16-color host, Follow's program gets the host's depth
// from the tab's environment: it draws code on the basic gray, which the
// host shows, not on the derived tint reduced to black.
func TestFollowProgramDrawsForTheHostColors(t *testing.T) {
	path := fixtureDir(t) + "/doc.md"
	writeFixture(t, path, []byte("run `go test` now\n"))
	m := New(context.Background(), Options{Reader: HostReader{Path: path}, Path: path, Format: Markdown})
	t.Cleanup(m.Close)
	getenv := func(key string) string {
		if key == termio.HostColorsEnv {
			return "16"
		}
		return ""
	}
	var out bytes.Buffer
	options := append(programOptions(t.Context(), getenv), tea.WithInput(nil), tea.WithOutput(&out), tea.WithWindowSize(80, 12))
	if _, err := tea.NewProgram(quitWhenDrawn{m, new(bool)}, options...).Run(); err != nil {
		t.Fatal(err)
	}
	if m.theme.Code != spaceview.PaletteColor(8) {
		t.Fatalf("code shade %v, want palette 8", m.theme.Code)
	}
	// Palette 8 as a 16-color background is SGR 100.
	if !strings.Contains(out.String(), "100m") || strings.Contains(out.String(), "48;5;") {
		t.Fatalf("code is not on the basic gray:\n%q", out.String())
	}
}
