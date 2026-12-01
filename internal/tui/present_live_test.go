package tui

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/termio"
)

// childOutput waits for the fixture child's record to hold want.
func childOutput(t *testing.T, f *presentFixture, want string) string {
	t.Helper()
	var got string
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		raw, _ := os.ReadFile(f.out)
		if got = string(raw); strings.Contains(got, want) {
			break
		}
	}
	return got
}

// A chip's box attach or space view opens as the palette opens it: a view
// that is reopenable and kept like a typed one, its existing view brought
// forward on a second click, and the chip's binding on its first process
// only.
func TestRunLiveLineOpensAsThePalette(t *testing.T) {
	for _, line := range []string{"box attach review --space dev", "space view dev"} {
		t.Run(line, func(t *testing.T) {
			f := newPresentFixture(t, "yoloctl chat --space dev")
			decide := PresentRun
			PresentRun = func(l, space, disk, box, class string, warning []string) (PresentDecision, error) {
				d, err := decide(l, space, disk, box, class, warning)
				d.Live = true
				return d, err
			}
			f.run(1, line)
			if len(f.m.tabs.Tabs) != 2 {
				t.Fatal("no live tab", f.lastNotice())
			}
			p := f.m.tabs.Focused()
			defer p.Session.Close()
			if p.Presented || strings.Join(p.Args, " ") != line {
				t.Fatal("not the palette's view", p.Presented, p.Args)
			}
			if f.m.nextPaneEnv != nil {
				t.Fatal("the binding outlived its one pane")
			}
			if got := childOutput(t, f, "arg=dev\n"); !strings.Contains(got, "env=dev/"+presentDisk+"/"+presentBox+"\n") {
				t.Fatal("child binding", got)
			}
			// A second click brings the same view forward, as typing the line
			// in the palette does.
			f.m.tabs.Select(0)
			f.run(2, line)
			if len(f.m.tabs.Tabs) != 2 || f.m.tabs.Focused() != p {
				t.Fatal("a second click did not bring the view forward", len(f.m.tabs.Tabs))
			}
			// A view the person opens afterwards carries no binding.
			f.m.openLive([]string{"follow", "--space", "dev", "/p/notes.md"})
			if len(f.m.tabs.Tabs) != 3 {
				t.Fatal("the typed view did not open", f.lastNotice())
			}
			defer f.m.tabs.Focused().Session.Close()
			if got := childOutput(t, f, "arg=/p/notes.md\n"); strings.Count(got, "env=\n") != 1 {
				t.Fatal("a later view carried the binding", got)
			}
		})
	}
}

// Another space's box attach asks first; Run as me then opens it as the
// palette would, with the chip's binding.
func TestConfirmLiveLineOpensAsThePalette(t *testing.T) {
	old := spaceDiskID
	t.Cleanup(func() { spaceDiskID = old })
	prodDisk := strings.Repeat("b", 32)
	spaceDiskID = func(space string) (string, error) {
		if space != "prod" {
			return "", errors.New("unexpected space " + space)
		}
		return prodDisk, nil
	}
	f := newPresentFixture(t, "yoloctl chat --space dev")
	PresentRun = func(line, space, disk, box, class string, warning []string) (PresentDecision, error) {
		return PresentDecision{Argv: strings.Fields(line), Env: "YOLOCTL_PRESENT=prod-claim", Box: "review", Space: "prod", Live: true}, nil
	}
	line := "box attach review --space prod"
	f.m.handlePresentRequest(termio.TabRequest{Op: "present", PresentLine: line, PresentDisk: prodDisk, PresentSourceDisk: presentDisk, PresentBoxID: presentBox,
		PresentGesture: 1, PresentClass: termio.PresentConfirm, PresentWarning: "other-space"}, f.source)
	if f.m.browserDialog == nil || f.m.browserDialog.present == nil || len(f.m.tabs.Tabs) != 1 {
		t.Fatal("no popup first:", f.lastNotice())
	}
	f.m.View()
	f.key(tea.KeyTab, false)
	f.key(tea.KeyEnter, false)
	if len(f.m.tabs.Tabs) != 2 {
		t.Fatal("Run as me opened no view", f.lastNotice())
	}
	p := f.m.tabs.Focused()
	defer p.Session.Close()
	if p.Presented || strings.Join(p.Args, " ") != line || f.m.nextPaneEnv != nil {
		t.Fatal("not the palette's view", p.Presented, p.Args)
	}
	if got := childOutput(t, f, "arg=prod\n"); !strings.Contains(got, "env=prod-claim\n") {
		t.Fatal("child binding", got)
	}
}
