package main

import (
	"bytes"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/leogr/yoloctl/internal/termgate"
	"github.com/leogr/yoloctl/internal/termio"
)

// profileProbe records the profile its program reports and quits.
type profileProbe struct{ got *colorprofile.Profile }

func (p profileProbe) Init() tea.Cmd { return nil }
func (p profileProbe) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if m, ok := msg.(tea.ColorProfileMsg); ok {
		*p.got = m.Profile
		return p, tea.Quit
	}
	return p, nil
}
func (p profileProbe) View() tea.View { return tea.NewView("") }

// Inside the TUI on a 16-color host, the chat program reports the host's
// profile from the tab's environment, so chat takes the basic code shade
// (chatui's TestChatCodeShadeFollowsTheColorProfile); without it, the
// program's own detection stands.
func TestChatProgramUsesTheHostColors(t *testing.T) {
	for _, c := range []struct {
		host string
		want colorprofile.Profile
	}{{"16", colorprofile.ANSI}, {"", colorprofile.NoTTY}} {
		getenv := func(key string) string {
			if key == termio.HostColorsEnv {
				return c.host
			}
			return ""
		}
		var got colorprofile.Profile
		if _, err := termgate.NewProgram(profileProbe{&got}, bytes.NewReader(nil), &bytes.Buffer{}, chatProgramOptions(getenv)...).Run(); err != nil {
			t.Fatal(err)
		}
		if got != c.want {
			t.Fatalf("host %q: program profile %v, want %v", c.host, got, c.want)
		}
	}
}
