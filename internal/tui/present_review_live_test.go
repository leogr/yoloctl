package tui

// archyAstra's review fixture for a011d804: a chip's live line opens as the
// palette opens it, into an empty split first, and its brought-forward
// status fades.

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/termio"
	"github.com/leogr/yoloctl/internal/tui/panes"
)

func TestCardAndPaletteOpeningALiveView(t *testing.T) {
	const line = "box attach review --space dev"
	for _, via := range []string{"palette", "card"} {
		for _, layout := range []string{"empty split", "reuse header"} {
			t.Run(via+"/"+layout, func(t *testing.T) {
				f := newPresentFixture(t, "yoloctl chat --space dev")
				decide := PresentRun
				PresentRun = func(l, space, disk, box, class string, w []string) (PresentDecision, error) {
					d, err := decide(l, space, disk, box, class, w)
					d.Live = true
					return d, err
				}
				home := f.m.tabs.Current()
				f.run(1, line)
				view := f.m.tabs.Focused()
				t.Cleanup(func() { view.Session.Close() })
				f.m.tabs.Select(0)
				if layout == "empty split" {
					if err := home.Layout.Split(false, &panes.Pane{}); err != nil {
						t.Fatal(err)
					}
					f.m.layoutTab(home)
					_, source := f.m.tabs.Owner(func(p *panes.Pane) bool { return p.Session == f.source })
					home.Layout.SetFocus(source)
				}
				var cmd tea.Cmd
				if via == "palette" {
					cmd = f.m.dispatch(strings.Fields(line))
				} else {
					req := termio.TabRequest{Op: "present", PresentLine: line, PresentDisk: presentDisk, PresentBoxID: presentBox, PresentGesture: 2}
					_, cmd = f.m.Update(tabRequestMsg{from: f.source, req: req, generation: f.m.spaceGeneration})
				}
				if layout == "empty split" {
					if home.Layout.Empty() != nil || f.m.tabs.Current() != home {
						t.Fatalf("the empty split is still empty and active tab is %d", f.m.tabs.Active)
					}
					if p := f.m.tabs.Focused(); p.Session != nil && p != view && p.Session != f.source {
						t.Cleanup(func() { p.Session.Close() })
					}
					return
				}
				header := ansi.Strip(f.m.inputLine())
				if !strings.Contains(header, "already open") || f.m.tabs.Focused() != view {
					t.Fatalf("reuse did not reach view with notice: %q", header)
				}
				if cmd == nil {
					t.Fatalf("header has no scheduled expiry: %q", header)
				}
				for _, msg := range runPaletteCmd(cmd) {
					if expire, ok := msg.(headerStatusExpireMsg); ok {
						f.m.Update(expire)
					}
				}
				if strings.Contains(ansi.Strip(f.m.inputLine()), "already open") {
					t.Fatal("the commands returned by this action never cleared the header notice")
				}
			})
		}
	}
}
