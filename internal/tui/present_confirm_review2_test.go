// archyAstra's and archyAstra2's review fixtures for B2b-2a r1, kept as
// regression tests.

package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/termio"
	"github.com/spf13/pflag"
)

func TestConfirmReview2ConfirmHostFrame(t *testing.T) {
	for _, tc := range []struct {
		name  string
		width int
		cap   string
	}{{"ordinary", 80, ""}, {"narrow", 20, ""}, {"small palette", 40, "3"}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPresentFixture(t, "yoloctl chat --space dev")
			f.m.cfg.PaletteMaxHeight = tc.cap
			f.m.Update(tea.WindowSizeMsg{Width: tc.width, Height: 12})
			r := termio.TabRequest{Op: "present", PresentLine: "box exec review --space dev -- echo ARG-END", PresentDisk: presentDisk, PresentBoxID: presentBox, PresentGesture: 1, PresentClass: termio.PresentConfirm, PresentWarning: "privileged"}
			f.m.Update(tabRequestMsg{req: r, from: f.source})
			if f.m.browserDialog == nil {
				t.Fatal("missing popup")
			}
			view := func() string { return f.m.View().Content }
			first := view()
			f.key(tea.KeyTab, false)
			focus := view()
			// The focus must be visible even when the footer wraps.
			focusChanged := first != focus
			var seen strings.Builder
			for range 25 {
				seen.WriteString(ansi.Strip(view()) + "\n")
				f.key(tea.KeyDown, false)
			}
			text := seen.String()
			for _, w := range []string{"ARG-END", "dev/review", "root"} {
				if !strings.Contains(text, w) {
					t.Errorf("unreachable %q; first frame:\n%s", w, ansi.Strip(first))
				}
			}
			if !focusChanged || !strings.Contains(focus, "48;5;67mRun as me") {
				t.Errorf("Run as me is selected but not visibly highlighted:\n%s", ansi.Strip(focus))
			}
		})
	}
}

func TestConfirmReview2ConfirmEndedBeforeApproval(t *testing.T) {
	f := newPresentFixture(t, "yoloctl chat --space dev")
	f.confirm(1, "box exec review --space dev -- date")
	f.key(tea.KeyTab, false)
	f.source.Close()
	<-f.source.Done()
	f.key(tea.KeyEnter, false)
	if len(f.m.tabs.Tabs) > 1 {
		f.m.tabs.Focused().Session.Close()
		t.Fatal("opened a command tab after the source had ended, before its queued exit was processed")
	}
}

// Compare only the second-question note with the CLI boolean semantics;
// this fixture never approves the action.
func TestConfirmReview2ConfirmRecreateSecondQuestion(t *testing.T) {
	for _, flags := range []string{"", "-f", "--force=false", "--force=1", "-f --force=false"} {
		t.Run(flags, func(t *testing.T) {
			parser := pflag.NewFlagSet("recreate", pflag.ContinueOnError)
			forced := parser.BoolP("force", "f", false, "")
			if err := parser.Parse(strings.Fields(flags)); err != nil {
				t.Fatal(err)
			}
			f := newPresentFixture(t, "yoloctl chat --space dev")
			f.confirm(1, strings.TrimSpace("box recreate review --space dev "+flags))
			note := strings.Contains(strings.Join(f.m.browserDialog.present.lines, " "), "asks again")
			if note == *forced {
				t.Errorf("force=%v, shows the second-question note=%v", *forced, note)
			}
		})
	}
}
