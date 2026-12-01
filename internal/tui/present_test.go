package tui

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/config"
	"github.com/leogr/yoloctl/internal/termio"
	"github.com/leogr/yoloctl/internal/tui/term"
	"github.com/spf13/pflag"
)

const (
	presentDisk = "0123456789abcdef0123456789abcdef"
	presentBox  = "4f2a91c0aaaaaaaaaaaaaaaaaaaaaaaa"
)

// presentFixture is a host TUI window on dev, entered on presentDisk, with
// a chat view pane; its child script records its argv and environment.
type presentFixture struct {
	m      *model
	source *term.Session
	out    string
	calls  [][]string
}

func newPresentFixture(t *testing.T, view string) *presentFixture {
	t.Helper()
	old, oldRun := executable, PresentRun
	t.Cleanup(func() { executable, PresentRun = old, oldRun })
	dir := t.TempDir()
	f := &presentFixture{out: filepath.Join(dir, "out")}
	script := filepath.Join(dir, "child")
	body := "#!/bin/sh\nprintf 'env=%s\\n' \"$YOLOCTL_PRESENT\" >> " + f.out + "\nprintf 'arg=%s\\n' \"$@\" >> " + f.out + "\nexec sleep 20\n"
	if err := os.WriteFile(script, []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
	executable = func() (string, error) { return script, nil }
	PresentRun = func(line, space, disk, box, class string, warning []string) (PresentDecision, error) {
		f.calls = append(f.calls, []string{line, space, disk, box})
		if strings.Contains(line, "destroy") && class != "confirm" {
			return PresentDecision{}, errors.New("box destroy always asks first")
		}
		// The flag as pflag reads it, as cmd/yoloctl decides AsksAgain.
		flags := pflag.NewFlagSet("line", pflag.ContinueOnError)
		flags.ParseErrorsAllowlist.UnknownFlags = true
		forced := flags.BoolP("force", "f", false, "")
		_ = flags.Parse(strings.Fields(line))
		return PresentDecision{Argv: strings.Fields(line), Env: "YOLOCTL_PRESENT=" + space + "/" + disk + "/" + box, Box: "review",
			AsksAgain: strings.Contains(line, "recreate") && !*forced}, nil
	}
	f.m = newTestModel(t, 100, 26)
	f.m.cfg = &config.TUI{}
	f.m.ctxSpace, f.m.layoutDisk = "dev", presentDisk
	f.source = paneSession(t, 10, 40, "sleep", "20")
	t.Cleanup(func() { f.source.Close() })
	home := testTab(f.source, view, false)
	f.m.tabs.Add(home)
	f.m.layoutTab(home)
	return f
}

func (f *presentFixture) run(gesture uint64, line string) {
	f.m.handlePresentRequest(termio.TabRequest{Op: "present", PresentLine: line, PresentDisk: presentDisk, PresentBoxID: presentBox, PresentGesture: gesture}, f.source)
}

func (f *presentFixture) lastNotice() string {
	if len(f.m.notices) == 0 {
		return ""
	}
	return f.m.notices[len(f.m.notices)-1].text
}

func TestRunOpensOneTabWithTheBindingAndNoReopen(t *testing.T) {
	for _, view := range []string{"yoloctl chat --space dev", "yoloctl follow --space dev --link-root=/p /p/steps.md", "yoloctl follow --host /h/steps.md"} {
		t.Run(view, func(t *testing.T) {
			f := newPresentFixture(t, view)
			line := "box exec review --space dev -- git status --short"
			f.run(1, line)
			if len(f.m.tabs.Tabs) != 2 {
				t.Fatal("no Run tab", f.lastNotice())
			}
			p := f.m.tabs.Focused()
			defer p.Session.Close()
			if !p.Presented || !slices.Equal(p.Args, strings.Fields(line)) {
				t.Fatal("Run tab", p.Presented, p.Args)
			}
			if _, ok := viewActionForPane(p); ok {
				t.Fatal("a Run tab offers Reopen or is kept by a saved layout")
			}
			if want := []string{line, "dev", presentDisk, presentBox}; len(f.calls) != 1 || !slices.Equal(f.calls[0], want) {
				t.Fatal("decision inputs", f.calls)
			}
			var got string
			for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
				raw, _ := os.ReadFile(f.out)
				if got = string(raw); strings.Contains(got, "arg=--short") {
					break
				}
			}
			if !strings.Contains(got, "env=dev/"+presentDisk+"/"+presentBox+"\n") || !strings.Contains(got, "arg=box\narg=exec\narg=review\narg=--space\narg=dev\narg=--\n") {
				t.Fatal("child argv or binding", got)
			}
			// The same activation again, or an older one, opens nothing.
			f.run(1, line)
			f.run(0, line)
			if len(f.m.tabs.Tabs) != 2 {
				t.Fatal("a repeated gesture ran again")
			}
			f.run(2, line)
			if len(f.m.tabs.Tabs) != 3 {
				t.Fatal("a fresh click did not run")
			}
			f.m.tabs.Focused().Session.Close()
		})
	}
}

// A shell a chip opened is a palette-equal reopenable view by its argv;
// as a Run tab it offers no Reopen and a saved layout never keeps it.
func TestRunShellIsNeverReopened(t *testing.T) {
	f := newPresentFixture(t, "yoloctl chat --space dev")
	line := "box exec review --space dev -- bash"
	if _, ok := viewEndAction(strings.Fields(line)); !ok {
		t.Fatal("the fixture's shell is not reopenable from the palette")
	}
	f.run(1, line)
	if len(f.m.tabs.Tabs) != 2 {
		t.Fatal("no Run tab", f.lastNotice())
	}
	p := f.m.tabs.Focused()
	defer p.Session.Close()
	if _, ok := viewActionForPane(p); ok {
		t.Fatal("a chip's shell offers Reopen or is kept by a saved layout")
	}
}

func TestRunRefusals(t *testing.T) {
	line := "box exec review --space dev -- ls"
	for _, tc := range []struct {
		name, view string
		edit       func(*presentFixture)
		req        func(*termio.TabRequest)
		notice     string
	}{
		{name: "box TUI", view: "yoloctl chat --space dev", edit: func(f *presentFixture) { f.m.spaceBound = true }, notice: "only in a host TUI"},
		{name: "standalone", view: "yoloctl chat --space dev", edit: func(f *presentFixture) { f.m.standalone = true }, notice: "only in a host TUI"},
		{name: "no decision hook", view: "yoloctl chat --space dev", edit: func(*presentFixture) { PresentRun = nil }, notice: "only in a host TUI"},
		{name: "window not on a disk", view: "yoloctl chat --space dev", edit: func(f *presentFixture) { f.m.layoutDisk = "" }, notice: "not on the disk the chip showed"},
		{name: "another disk", view: "yoloctl chat --space dev", edit: func(f *presentFixture) { f.m.layoutDisk = strings.Repeat("e", 32) }, notice: "not on the disk the chip showed"},
		{name: "another space's chat, its disk unknown", view: "yoloctl chat --space prod", notice: "space prod is not on the disk the chip showed"},
		{name: "a Confirm line sent as a Run", view: "yoloctl chat --space dev", req: func(r *termio.TabRequest) { r.PresentLine = "box destroy review --space dev" }, notice: "always asks first"},
		{name: "a field of another kind", view: "yoloctl chat --space dev", req: func(r *termio.TabRequest) { r.Box = "review" }, notice: "invalid request"},
		{name: "a newline in the line", view: "yoloctl chat --space dev", req: func(r *termio.TabRequest) { r.PresentLine += "\nbox destroy review" }, notice: "invalid request"},
		{name: "space view", view: "yoloctl space view dev"},
		{name: "an attach pane", view: "yoloctl box attach review --space dev"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPresentFixture(t, tc.view)
			if tc.edit != nil {
				tc.edit(f)
			}
			r := termio.TabRequest{Op: "present", PresentLine: line, PresentDisk: presentDisk, PresentBoxID: presentBox, PresentGesture: 1}
			if tc.req != nil {
				tc.req(&r)
			}
			f.m.handlePresentRequest(r, f.source)
			if len(f.m.tabs.Tabs) != 1 {
				f.m.tabs.Focused().Session.Close()
				t.Fatal("a refused Run opened a tab")
			}
			if got := f.lastNotice(); tc.notice == "" && got != "" || !strings.Contains(got, tc.notice) {
				t.Fatalf("notice %q, want %q", got, tc.notice)
			}
		})
	}
}

// A request still queued from a closed view, or from a session that no
// longer owns its pane, opens nothing.
func TestRunFromAClosedViewOpensNothing(t *testing.T) {
	f := newPresentFixture(t, "yoloctl chat --space dev")
	stale := paneSession(t, 10, 40, "sleep", "20")
	stale.Close()
	f.m.handlePresentRequest(termio.TabRequest{Op: "present", PresentLine: "box list --space dev", PresentDisk: presentDisk, PresentGesture: 1}, stale)
	f.m.tabs.Tabs[0].Layout.Panes()[0].Exited = true
	f.run(1, "box list --space dev")
	if len(f.m.tabs.Tabs) != 1 || len(f.calls) != 0 {
		t.Fatal("a closed view ran a chip")
	}
}

func TestWindowDiskReachesOnlyThisWindowsChildren(t *testing.T) {
	t.Setenv(termio.WindowDiskEnv, strings.Repeat("e", 32))
	m := newTestModel(t, 100, 26)
	m.cfg = &config.TUI{}
	m.ctxSpace = "dev"
	has := func(want string) bool {
		n := 0
		for _, v := range m.childEnv() {
			if strings.HasPrefix(v, termio.WindowDiskEnv+"=") {
				n++
				if v != want {
					return false
				}
			}
		}
		return want == "" && n == 0 || want != "" && n == 1
	}
	if !has("") {
		t.Fatal("an outer window's disk reached this window's children")
	}
	m.layoutDisk = presentDisk
	if !has(termio.WindowDiskEnv + "=" + presentDisk) {
		t.Fatal("the window's disk is missing")
	}
	m.spaceBound = true
	if !has("") {
		t.Fatal("a box's TUI offered Run")
	}
	m.spaceBound, m.standalone = false, true
	if !has("") {
		t.Fatal("a standalone view offered Run")
	}
}

// A pane of another space runs on that space's disk, as its host record
// names it; a request bound to another disk opens nothing.
func TestRunInAPaneOfAnotherSpace(t *testing.T) {
	old := spaceDiskID
	t.Cleanup(func() { spaceDiskID = old })
	prodDisk := strings.Repeat("a", 32)
	spaceDiskID = func(space string) (string, error) {
		if space != "prod" {
			return "", errors.New("unexpected space " + space)
		}
		return prodDisk, nil
	}
	f := newPresentFixture(t, "yoloctl follow --space prod --link-root=/p /p/steps.md")
	line := "box list --space prod"
	f.m.handlePresentRequest(termio.TabRequest{Op: "present", PresentLine: line, PresentDisk: presentDisk, PresentGesture: 1}, f.source)
	if len(f.m.tabs.Tabs) != 1 || !strings.Contains(f.lastNotice(), "not on the disk the chip showed") {
		t.Fatal("a request bound to the window's disk ran in a prod pane", f.lastNotice())
	}
	f.m.handlePresentRequest(termio.TabRequest{Op: "present", PresentLine: line, PresentDisk: prodDisk, PresentGesture: 2}, f.source)
	if len(f.m.tabs.Tabs) != 2 {
		t.Fatal("no Run tab", f.lastNotice())
	}
	defer f.m.tabs.Focused().Session.Close()
	if want := []string{line, "prod", prodDisk, ""}; !slices.Equal(f.calls[len(f.calls)-1], want) {
		t.Fatal("decision inputs", f.calls)
	}
}

// A view that ran a chip leaves nothing behind when it ends.
func TestRunGesturesEndWithTheirView(t *testing.T) {
	f := newPresentFixture(t, "yoloctl chat --space dev")
	f.run(1, "box list --space dev")
	if len(f.m.tabs.Tabs) != 2 || f.m.presentGestures[f.source] != 1 {
		t.Fatal("no Run", f.lastNotice())
	}
	f.m.tabs.Focused().Session.Close()
	f.m.Update(tabExitMsg{session: f.source})
	if _, kept := f.m.presentGestures[f.source]; kept {
		t.Fatal("an ended view's gesture count was kept")
	}
}

// A line naming another space than its pane's is bound to that space's
// disk: from a dev chat, box list --space prod needs prod's host record.
func TestPresentLineOfAnotherSpaceBindsItsDisk(t *testing.T) {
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
		return PresentDecision{Argv: strings.Fields(line), Env: "YOLOCTL_PRESENT=x", Space: "prod"}, nil
	}
	line := "box list --space prod"
	req := termio.TabRequest{Op: "present", PresentLine: line, PresentDisk: presentDisk, PresentSourceDisk: presentDisk, PresentGesture: 1, PresentClass: termio.PresentConfirm, PresentWarning: "other-space"}
	f.m.handlePresentRequest(req, f.source)
	if f.m.browserDialog != nil || !strings.Contains(f.lastNotice(), "space prod is not on the disk the chip showed") {
		t.Fatal("bound to dev's disk:", f.lastNotice())
	}
	req.PresentDisk, req.PresentGesture = prodDisk, 2
	f.m.handlePresentRequest(req, f.source)
	if f.m.browserDialog == nil || f.m.browserDialog.present == nil || !strings.Contains(strings.Join(f.m.browserDialog.present.lines, "\n"), "On prod:") {
		t.Fatal("no popup for prod:", f.lastNotice())
	}
}
