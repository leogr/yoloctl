package tui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/config"
	"github.com/leogr/yoloctl/internal/tui/panes"
	"github.com/leogr/yoloctl/internal/tui/tabs"
	"github.com/leogr/yoloctl/pkg/prettylog"
)

// layoutModel is a host TUI on space dev, with its layout file under a
// fresh config root and a fixed disk identity.
func layoutModel(t *testing.T, mode string) *model {
	t.Helper()
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	disk := "3f1c0000000000000000000000000001"
	old := spaceDiskID
	t.Cleanup(func() { spaceDiskID = old })
	spaceDiskID = func(string) (string, error) { return disk, nil }
	m := newTestModel(t, 120, 40)
	m.cfg = &config.TUI{LayoutRestore: mode}
	m.ctxSpace = "dev"
	m.layoutRestored = true
	m.restoreLayout("dev") // nothing saved yet: the window is bound to its disk
	return m
}

// keptTab is a tab whose panes are closed views with the given openers.
func keptTab(t *testing.T, m *model, openers ...[]string) *tabs.Tab {
	t.Helper()
	var tab *tabs.Tab
	for i, open := range openers {
		p := m.keptPane(open, mustTime(t))
		if p == nil {
			t.Fatal("kept pane")
		}
		if i == 0 {
			tab = tabs.New(p)
			m.tabs.Add(tab)
			m.layoutTab(tab)
			continue
		}
		if err := tab.Layout.Split(true, p); err != nil {
			t.Fatal(err)
		}
	}
	return tab
}

var attachCoder = []string{"box", "attach", "coder", "--space", "dev"}
var logsCoder = []string{"box", "logs", "coder", "--follow", "--space", "dev"}
var chatDev = []string{"chat", "--space", "dev"}

// Save then restore gives the same tabs, splits, openers and shown tab,
// each pane closed with its button; nothing runs.
func TestLayoutSavesAndRestoresClosedPanes(t *testing.T) {
	m := layoutModel(t, "")
	keptTab(t, m, attachCoder, logsCoder)
	keptTab(t, m, chatDev)
	m.tabs.Select(0)
	m.saveLayout("dev")
	path, _ := layoutFilePath("dev", m.layoutDisk)
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("layout file: %v %v", info, err)
	}
	if info, err := os.Stat(filepath.Dir(path)); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("layout dir: %v %v", info, err)
	}

	n := layoutModel2(t, m)
	n.restoreLayout("dev")
	if len(n.tabs.Tabs) != 2 || n.tabs.Active != 0 {
		t.Fatalf("restored %d tabs, shown %d", len(n.tabs.Tabs), n.tabs.Active)
	}
	ps := n.tabs.Tabs[0].Layout.Panes()
	if len(ps) != 2 || !slices.Equal(ps[0].Args, attachCoder) || !slices.Equal(ps[1].Args, logsCoder) || !n.tabs.Tabs[0].Layout.Shape().Vertical {
		t.Fatalf("first tab: %+v", ps)
	}
	for _, p := range append(ps, n.tabs.Tabs[1].Layout.Panes()...) {
		if !p.Exited || !p.Session.Kept() {
			t.Fatalf("%v is not a closed, kept pane", p.Args)
		}
		if _, ok := viewActionForPane(p); !ok {
			t.Fatalf("%v has no button", p.Args)
		}
	}
	if view := ansi.Strip(strings.Join(ps[0].Session.RenderLines(), "\n")); !strings.Contains(view, "reopens box coder by name") {
		t.Fatalf("a box slot says it reopens by name:\n%s", view)
	}
}

// layoutModel2 is a second TUI on the same config root and disk.
func layoutModel2(t *testing.T, m *model) *model {
	t.Helper()
	n := newTestModel(t, 120, 40)
	n.cfg, n.ctxSpace, n.layoutRestored = m.cfg, m.ctxSpace, true
	return n
}

// A line today's button would not run, one for another space, an attach
// with a flag the TUI does not know, a finite command and a mismatched key
// are dropped with a notice; the rest of the layout comes back.
func TestLayoutDropsLinesItWouldNotRun(t *testing.T) {
	m := layoutModel(t, "")
	keptTab(t, m, attachCoder)
	m.saveLayout("dev")
	disk, _ := spaceDiskID("dev")
	l, err := readLayoutFile("dev", disk)
	if err != nil || l == nil {
		t.Fatal(err)
	}
	good := l.Tabs[0].Root
	bad := func(open []string) *savedNode {
		return &savedNode{Open: open, View: savedViewOf(openerViewKey(open))}
	}
	mismatched := bad(attachCoder)
	mismatched.View.Box = "other"
	for _, n := range []*savedNode{
		bad([]string{"box", "exec", "coder", "--space", "dev", "--", "rm", "-rf", "/"}),
		bad([]string{"box", "attach", "coder", "--space", "prod"}),
		bad([]string{"box", "attach", "coder", "--space", "dev", "--bogus"}),
		bad([]string{"box", "edit", "coder", "--space", "dev"}),
		mismatched,
	} {
		l.Tabs = append(l.Tabs, savedTab{Root: n})
	}
	if err := writeLayoutFile(*l); err != nil {
		t.Fatal(err)
	}
	n := layoutModel2(t, m)
	n.restoreLayout("dev")
	if len(n.tabs.Tabs) != 1 || !slices.Equal(n.tabs.Tabs[0].Layout.Panes()[0].Args, good.Open) {
		t.Fatalf("restored %d tabs", len(n.tabs.Tabs))
	}
}

// A layout of another disk (the space was destroyed and created again) is
// none; teardown never saves; closing the last tab yourself saves it empty.
func TestLayoutBindsToTheDiskAndNeverSavesOnTeardown(t *testing.T) {
	m := layoutModel(t, "")
	keptTab(t, m, attachCoder)
	m.saveLayout("dev")
	spaceDiskID = func(string) (string, error) { return "3f1c0000000000000000000000000002", nil }
	n := layoutModel2(t, m)
	n.restoreLayout("dev")
	if len(n.tabs.Tabs) != 0 {
		t.Fatal("another disk's layout came back")
	}
}

// Reopen all and reopen_all reopen each kept pane in its place, keeping
// its view instance; a mode that saves only on switch or quit does not
// autosave.
func TestReopenAllReopensInPlace(t *testing.T) {
	old := executable
	t.Cleanup(func() { executable = old })
	executable = func() (string, error) { return truePath(t), nil }
	m := layoutModel(t, config.LayoutReopenAll)
	keptTab(t, m, logsCoder, chatDev)
	m.saveLayout("dev")
	n := layoutModel2(t, m)
	n.restoreLayout("dev")
	ps := n.tabs.Tabs[0].Layout.Panes()
	for _, p := range ps {
		if p.Session.Kept() {
			t.Fatalf("%v still closed under reopen_all", p.Args)
		}
		p.Session.Close()
	}
	q := layoutModel(t, config.LayoutSaveOnSwitchOrQuit)
	keptTab(t, q, chatDev)
	if q.syncLayoutSave() != nil {
		t.Fatal("save_on_switch_or_quit autosaved")
	}
}

func mustTime(t *testing.T) time.Time {
	t.Helper()
	return time.Date(2026, 11, 28, 18, 40, 0, 0, time.Local)
}

// The strip shows Reopen all while a restore left closed panes; a click
// on it reopens each in its place, as the same view instance.
func TestReopenAllButtonInTheStrip(t *testing.T) {
	old := executable
	t.Cleanup(func() { executable = old })
	executable = func() (string, error) { return truePath(t), nil }
	m := layoutModel(t, "")
	keptTab(t, m, logsCoder, chatDev)
	ids := []uint64{}
	for _, p := range m.tabs.Tabs[0].Layout.Panes() {
		ids = append(ids, p.ID)
	}
	m.focusPalette = false
	if strip := ansi.Strip(m.tabStrip()); !strings.HasSuffix(strip, reopenAllButton) {
		t.Fatalf("strip %q", strip)
	}
	_, _ = m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: m.width - 3, Y: m.tabStripRow()})
	_, _ = m.Update(tea.MouseReleaseMsg{Button: tea.MouseLeft, X: m.width - 3, Y: m.tabStripRow()})
	for i, p := range m.tabs.Tabs[0].Layout.Panes() {
		if p.Session.Kept() || p.ID != ids[i] {
			t.Fatalf("pane %d: kept %v id %d want %d", i, p.Session.Kept(), p.ID, ids[i])
		}
		p.Session.Close()
	}
	if m.reopenAllShown() || strings.Contains(ansi.Strip(m.tabStrip()), reopenAllButton) {
		t.Fatal("the button stays after everything reopened")
	}
}

// A space switch saves the old space's layout before its tabs close, and
// restores the new one's; switching back brings the first one back.
// Closing the last tab yourself saves the empty layout.
func TestSwitchSavesBeforeClosingAndRestores(t *testing.T) {
	m := layoutModel(t, config.LayoutSaveOnSwitchOrQuit)
	keptTab(t, m, logsCoder)
	selectSpaceForTest(m, "second")
	if m.confirm == nil {
		t.Fatal("no switch dialog")
	}
	m.confirm.close = true
	m.acceptSpaceSwitch()
	if m.ctxSpace != "second" || len(m.tabs.Tabs) != 0 {
		t.Fatalf("switched to %s with %d tabs", m.ctxSpace, len(m.tabs.Tabs))
	}
	disk, _ := spaceDiskID("first")
	if l, err := readLayoutFile("dev", disk); err != nil || l == nil || len(l.Tabs) != 1 {
		t.Fatalf("dev's layout before its tabs closed: %+v %v", l, err)
	}
	m.switchSpace("dev", false)
	if len(m.tabs.Tabs) != 1 || !slices.Equal(m.tabs.Tabs[0].Layout.Panes()[0].Args, logsCoder) {
		t.Fatalf("back in dev: %d tabs", len(m.tabs.Tabs))
	}
	m.tabs.CloseTab(m.tabs.Tabs[0])
	m.saveLayout("dev")
	if l, _ := readLayoutFile("dev", disk); l == nil || len(l.Tabs) != 0 {
		t.Fatalf("closing the last tab saves it empty: %+v", l)
	}
}

// An old window does not write over a space destroyed and created again on
// another disk; the same disk still saves.
func TestAnOldWindowKeepsOffAReplacedSpace(t *testing.T) {
	m := layoutModel(t, "")
	keptTab(t, m, attachCoder)
	spaceDiskID = func(string) (string, error) { return "3f1c0000000000000000000000000002", nil }
	n := layoutModel2(t, m)
	n.restoreLayout("dev")
	keptTab(t, n, chatDev)
	n.saveLayout("dev")
	m.saveLayout("dev") // the old window quits
	l, err := readLayoutFile("dev", "3f1c0000000000000000000000000002")
	if err != nil || l == nil || !slices.Equal(l.Tabs[0].Root.Open, chatDev) {
		t.Fatalf("the replacement disk's layout: %+v %v", l, err)
	}
}

// Nothing is saved before the window's layout was read, and a file that
// could not be read stays as it is until a real edit.
func TestAnUnreadLayoutIsNotOverwritten(t *testing.T) {
	m := layoutModel(t, "")
	keptTab(t, m, attachCoder)
	m.saveLayout("dev")
	path, _ := layoutFilePath("dev", m.layoutDisk)
	before, _ := os.ReadFile(path)

	early := layoutModel2(t, m)
	early.layoutRestored = false // the first window size has not come yet
	if early.syncLayoutSave() != nil {
		t.Fatal("an autosave before the layout was read")
	}
	early.saveLayout("dev")

	bad := strings.Replace(string(before), "version: 1", "version: 9", 1)
	if err := os.WriteFile(path, []byte(bad), 0o600); err != nil {
		t.Fatal(err)
	}
	n := layoutModel2(t, m)
	n.restoreLayout("dev")
	n.saveLayout("dev") // leaving without an edit
	if after, _ := os.ReadFile(path); string(after) != bad {
		t.Fatal("an unreadable layout was replaced without an edit")
	}
	keptTab(t, n, chatDev) // a real edit
	n.saveLayout("dev")
	if after, _ := os.ReadFile(path); string(after) == bad {
		t.Fatal("a real edit is saved")
	}
}

// A changed split ratio is saved; unchanged wakes read no bootstrap.
func TestRatioChangesSaveAndWakesReadNothing(t *testing.T) {
	m := layoutModel(t, "")
	tab := keptTab(t, m, attachCoder, logsCoder)
	m.saveLayout("dev")
	reads := 0
	disk := m.layoutDisk
	spaceDiskID = func(string) (string, error) { reads++; return disk, nil }
	for range 100 {
		_ = m.syncLayoutSave()
		m.layoutSaveDue = false
	}
	if reads != 0 {
		t.Fatalf("%d bootstrap reads on unchanged wakes", reads)
	}
	shape := tab.Layout.Shape()
	shape.Ratio = 0.05
	lay, _ := panes.FromShape(shape, tab.Layout.Focus())
	tab.Layout = lay
	m.saveLayout("dev")
	l, _ := readLayoutFile("dev", disk)
	if l == nil || l.Tabs[0].Root.Ratio != 0.05 {
		t.Fatalf("ratio saved: %+v", l)
	}
	// Exactly a tenth of where it was (0.8 then 0.08) is a change too.
	for _, r := range []float64{0.8, 0.08} {
		shape := tab.Layout.Shape()
		shape.Ratio = r
		lay, _ := panes.FromShape(shape, tab.Layout.Focus())
		tab.Layout = lay
		m.saveLayout("dev")
		if l, _ := readLayoutFile("dev", disk); l == nil || l.Tabs[0].Root.Ratio != r {
			t.Fatalf("ratio %v saved as %+v", r, l)
		}
	}
}

// Reopen all keeps the shown tab and each split's focused pane.
func TestReopenAllKeepsTheShownTabAndFocus(t *testing.T) {
	old := executable
	t.Cleanup(func() { executable = old })
	executable = func() (string, error) { return truePath(t), nil }
	m := layoutModel(t, config.LayoutReopenAll)
	first := keptTab(t, m, chatDev, logsCoder)
	first.Layout.SetFocus(first.Layout.Panes()[0]) // chat, not the last pane reopened
	keptTab(t, m, attachCoder)
	m.tabs.Select(0)
	focused := first.Layout.Focus().Args
	m.saveLayout("dev")
	n := layoutModel2(t, m)
	n.restoreLayout("dev")
	if n.tabs.Active != 0 || !slices.Equal(n.tabs.Tabs[0].Layout.Focus().Args, focused) {
		t.Fatalf("shown tab %d, focus %v (want 0, %v)", n.tabs.Active, n.tabs.Tabs[0].Layout.Focus().Args, focused)
	}
	for _, tab := range n.tabs.Tabs {
		for _, p := range tab.Layout.Panes() {
			p.Session.Close()
		}
	}
}

// The switch dialog counts only what a restore would bring back (an
// exact-session attach is not kept) and says what reopen_all does.
func TestSwitchDialogMatchesTheRestore(t *testing.T) {
	m := layoutModel(t, config.LayoutReopenAll)
	keptTab(t, m, chatDev)
	exact := []string{"box", "attach", "coder", "--space", "dev", "--chat-room-id", "r", "--chat-member-id", "m", "--chat-box-id", "b", "--chat-generation", "3", "--chat-holder", "41@t"}
	m.tabs.Tabs[0].Layout.Panes()[0].Args = exact
	m.tabs.Tabs[0].Layout.Panes()[0].Command = "yoloctl " + strings.Join(exact, " ")
	keptTab(t, m, logsCoder)
	m.confirm = &closeConfirm{space: "second", all: m.switchPanes()}
	text := strings.Join(m.switchSummary(), "\n")
	if !strings.Contains(text, "1 tab / 1 pane are kept") || !strings.Contains(text, "reopens them") || !strings.Contains(text, "Not kept: box attach coder") {
		t.Fatalf("dialog:\n%s", text)
	}
}

// Reopen all stays reachable at every width: the strip is never wider than
// the window and ends with the button, which a click on its last cell runs.
func TestReopenAllFitsEveryWidth(t *testing.T) {
	old := executable
	t.Cleanup(func() { executable = old })
	executable = func() (string, error) { return truePath(t), nil }
	for _, width := range []int{40, 20, 12, 8} {
		m := layoutModel(t, "")
		keptTab(t, m, logsCoder, chatDev)
		keptTab(t, m, attachCoder)
		_, _ = m.Update(tea.WindowSizeMsg{Width: width, Height: 20})
		m.focusPalette = false
		strip := m.tabStrip()
		if w := ansi.StringWidth(strip); w != width || !strings.HasSuffix(ansi.Strip(strip), m.reopenAllLabel()) {
			t.Fatalf("width %d: strip %d cells %q", width, w, ansi.Strip(strip))
		}
		_, _ = m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: width - 1, Y: m.tabStripRow()})
		_, _ = m.Update(tea.MouseReleaseMsg{Button: tea.MouseLeft, X: width - 1, Y: m.tabStripRow()})
		if len(m.keptPanes()) != 0 {
			t.Fatalf("width %d: %d panes still closed", width, len(m.keptPanes()))
		}
		for _, tab := range m.tabs.Tabs {
			for _, p := range tab.Layout.Panes() {
				p.Session.Close()
			}
		}
	}
}

// An opener that changes after the pane started (Follow learns its full
// path, a box start publishes its target) schedules a save.
func TestAChangedOpenerIsSaved(t *testing.T) {
	m := layoutModel(t, "")
	tab := keptTab(t, m, logsCoder)
	m.saveLayout("dev")
	_ = m.syncLayoutSave()
	m.layoutSaveDue = false
	p := tab.Layout.Panes()[0]
	p.Args = []string{"box", "logs", "api", "--follow", "--space", "dev"}
	if m.syncLayoutSave() == nil {
		t.Fatal("a changed opener was not scheduled for saving")
	}
}

// A window that started on a space not yet created binds to it once it
// exists, and saves.
func TestAWindowBindsToASpaceCreatedLater(t *testing.T) {
	m := layoutModel(t, "")
	disk := m.layoutDisk
	spaceDiskID = func(string) (string, error) { return "", os.ErrNotExist }
	n := layoutModel2(t, m)
	n.restoreLayout("dev")
	if n.layoutDisk != "" {
		t.Fatal("bound to a space that does not exist")
	}
	spaceDiskID = func(string) (string, error) { return disk, nil } // created from the palette
	keptTab(t, n, chatDev)
	n.saveLayout("dev")
	if l, err := readLayoutFile("dev", disk); err != nil || l == nil || !slices.Equal(l.Tabs[0].Root.Open, chatDev) {
		t.Fatalf("after the space was created: %+v %v", l, err)
	}
}

// Two windows racing over a space destroyed and created again: each disk
// has its own file, so the old window's write never reaches the new disk's.
func TestRacingWindowsKeepTheirOwnDisks(t *testing.T) {
	m := layoutModel(t, "")
	keptTab(t, m, attachCoder)
	diskA := m.layoutDisk
	diskB := "3f1c0000000000000000000000000002"
	spaceDiskID = func(string) (string, error) { return diskB, nil }
	n := layoutModel2(t, m)
	n.restoreLayout("dev")
	keptTab(t, n, chatDev)
	n.saveLayout("dev")
	spaceDiskID = func(string) (string, error) { return diskA, nil } // A's read was taken before B's create
	m.saveLayout("dev")
	if l, _ := readLayoutFile("dev", diskB); l == nil || !slices.Equal(l.Tabs[0].Root.Open, chatDev) {
		t.Fatalf("the new disk's layout: %+v", l)
	}
}

// Every cell of Reopen all runs it, whatever tab lies under it, at every
// width from 1 to 45.
func TestEveryButtonCellReopensAll(t *testing.T) {
	old := executable
	t.Cleanup(func() { executable = old })
	executable = func() (string, error) { return truePath(t), nil }
	for width := 1; width <= 45; width++ {
		label := ""
		for x := 0; ; x++ {
			m := layoutModel(t, "")
			keptTab(t, m, logsCoder, chatDev)
			keptTab(t, m, attachCoder)
			_, _ = m.Update(tea.WindowSizeMsg{Width: width, Height: 20})
			m.focusPalette = false
			label = m.reopenAllLabel()
			if x >= ansi.StringWidth(label) {
				break
			}
			cell := width - ansi.StringWidth(label) + x
			tabs := len(m.tabs.Tabs)
			_, _ = m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: cell, Y: m.tabStripRow()})
			_, _ = m.Update(tea.MouseReleaseMsg{Button: tea.MouseLeft, X: cell, Y: m.tabStripRow()})
			if len(m.keptPanes()) != 0 || len(m.tabs.Tabs) != tabs {
				t.Fatalf("width %d cell %d (%q): %d closed panes, %d tabs", width, cell, label, len(m.keptPanes()), len(m.tabs.Tabs))
			}
			for _, tab := range m.tabs.Tabs {
				for _, p := range tab.Layout.Panes() {
					p.Session.Close()
				}
			}
		}
		if want := map[bool]string{true: reopenAllButton, false: "↻"}[width >= 12]; width < 40 && label != want {
			t.Fatalf("width %d label %q", width, label)
		}
	}
}

// A window that started before its space existed publishes nothing until a
// real layout edit: its quit or autosave leaves another window's save alone.
func TestALateBoundWindowPublishesOnlyAfterAnEdit(t *testing.T) {
	m := layoutModel(t, "")
	disk := m.layoutDisk
	spaceDiskID = func(string) (string, error) { return "", os.ErrNotExist }
	a := layoutModel2(t, m)
	a.restoreLayout("dev") // dev does not exist yet
	spaceDiskID = func(string) (string, error) { return disk, nil }
	b := layoutModel2(t, m)
	b.restoreLayout("dev")
	keptTab(t, b, chatDev)
	b.saveLayout("dev")
	a.saveLayout("dev") // Ctrl+D or an autosave tick, with no edit
	if l, _ := readLayoutFile("dev", disk); l == nil || len(l.Tabs) != 1 || !slices.Equal(l.Tabs[0].Root.Open, chatDev) {
		t.Fatalf("B's layout after A left without an edit: %+v", l)
	}
	keptTab(t, a, logsCoder) // a real edit: A binds and saves (the last save wins)
	a.saveLayout("dev")
	if l, _ := readLayoutFile("dev", disk); l == nil || !slices.Equal(l.Tabs[0].Root.Open, logsCoder) {
		t.Fatalf("A's edit: %+v", l)
	}
}

// A disk ID in upper case, valid for the host bootstrap, names a layout
// file too.
func TestAnUpperCaseDiskIDSaves(t *testing.T) {
	m := layoutModel(t, "")
	upper := "3F1C0000000000000000000000000ABC"
	spaceDiskID = func(string) (string, error) { return upper, nil }
	m.restoreLayout("dev")
	keptTab(t, m, logsCoder)
	m.saveLayout("dev")
	if l, err := readLayoutFile("dev", upper); err != nil || l == nil || len(l.Tabs) != 1 {
		t.Fatalf("upper-case disk: %+v %v", l, err)
	}
}

// The change signature parses no command: with eight unchanged attach
// tabs it allocates about as little as tabs and generations alone.
func TestTheSignatureIsCheap(t *testing.T) {
	m := layoutModel(t, "")
	for range 8 {
		keptTab(t, m, attachCoder)
	}
	allocs := testing.AllocsPerRun(50, func() { _ = m.layoutSignature() })
	t.Logf("%.0f allocations per signature", allocs)
	if allocs > 40 {
		t.Fatalf("%.0f allocations per signature with 8 tabs", allocs)
	}
}

// A window whose space has no bootstrap schedules nothing until a real
// layout edit (no tick in an unrelated command's batch).
func TestAnUnboundWindowSchedulesNothing(t *testing.T) {
	m := layoutModel(t, "")
	spaceDiskID = func(string) (string, error) { return "", os.ErrNotExist }
	n := layoutModel2(t, m)
	n.restoreLayout("dev")
	for range 3 {
		if n.syncLayoutSave() != nil {
			t.Fatal("an unbound, unedited window scheduled a save")
		}
	}
	keptTab(t, n, chatDev)
	if n.syncLayoutSave() == nil {
		t.Fatal("a real edit schedules a save")
	}
}

// A window edited before its own space existed saves that edit once the
// space is created from its palette; an untouched one still writes nothing.
func TestCreatingTheWindowsSpaceSavesItsEdit(t *testing.T) {
	for _, c := range []struct{ edited, newer bool }{{true, false}, {true, true}, {false, false}, {false, true}} {
		edited := c.edited
		m := followModel(t, map[string]bool{"default": true})
		t.Setenv("YOLOCTL_HOME", t.TempDir())
		old := spaceDiskID
		t.Cleanup(func() { spaceDiskID = old })
		spaceDiskID = func(string) (string, error) { return "", os.ErrNotExist }
		m.cfg = &config.TUI{}
		m.layoutRestored = true
		m.restoreLayout("default")
		chat := []string{"chat", "--space", "default"}
		if edited {
			keptTab(t, m, chat)
			if m.syncLayoutSave() == nil {
				t.Fatal("the edit was not scheduled")
			}
			m.layoutSaveTick(layoutSaveMsg{m.spaceGeneration}) // no space yet: nothing bound
			if m.syncLayoutSave() != nil {
				t.Fatal("rescheduled with nothing changed")
			}
		}
		disk := "3f1c0000000000000000000000000009"
		spaceDiskID = func(string) (string, error) { return disk, nil }
		msg := answer(t, runToEnd(t, m, "space", "create", "default"))
		if c.newer { // another command ran before the answer reached the view
			_ = runToEnd(t, m, "version")
		}
		_, cmd := m.Update(msg)
		if cmd != nil {
			m.layoutSaveTick(layoutSaveMsg{m.spaceGeneration})
		}
		l, err := readLayoutFile("default", disk)
		if edited && (err != nil || l == nil || len(l.Tabs) != 1 || !slices.Equal(l.Tabs[0].Root.Open, chat)) {
			t.Fatalf("the edit after the create (newer command %v): %+v %v", c.newer, l, err)
		}
		if !edited && (cmd != nil || l != nil) {
			t.Fatalf("an untouched window: cmd %v, file %+v", cmd != nil, l)
		}
	}
}

// A box start whose program names its box later, with the same command
// text, schedules a save: the published box is part of the change check.
func TestAPublishedBoxIsSaved(t *testing.T) {
	m := layoutModel(t, "")
	m.ctxSpace = "resolved"
	m.restoreLayout("resolved")
	args := []string{"box", "start", "copy-dst", "--no-autoupdate", "--passthrough"}
	p := &panes.Pane{Session: lifecycleTargetSession(t, args, "unpublished"), Args: args}
	tab := tabs.New(p)
	m.tabs.Add(tab)
	m.layoutTab(tab)
	m.saveLayout("resolved")
	_ = m.syncLayoutSave()
	m.layoutSaveDue = false
	if m.syncLayoutSave() != nil {
		t.Fatal("scheduled with nothing changed")
	}
	p.Session = lifecycleTargetSession(t, args, "failed-attach") // the program named its box
	if _, ok := p.Session.ResumeTarget(); !ok {
		t.Fatal("no published target")
	}
	if m.syncLayoutSave() == nil {
		t.Fatal("the published box was not scheduled for saving")
	}
}

// Moving the focus to another pane of a kept tab is a layout change: the
// signature includes each tab's focused pane, so the save is scheduled.
func TestAFocusChangeIsSaved(t *testing.T) {
	m := layoutModel(t, "")
	tab := keptTab(t, m, logsCoder, attachCoder)
	m.saveLayout("dev")
	_ = m.syncLayoutSave()
	m.layoutSaveDue = false
	panes := tab.Layout.Panes()
	if len(panes) < 2 {
		t.Fatalf("fixture: %d panes", len(panes))
	}
	other := panes[0]
	if tab.Layout.Focus() == other {
		other = panes[1]
	}
	if !tab.Layout.SetFocus(other) {
		t.Fatal("fixture: the focus did not move")
	}
	if m.syncLayoutSave() == nil {
		t.Fatal("a focus change was not scheduled for saving")
	}
}

func TestRestoredPaneAndNoticeShowAnOffDayDate(t *testing.T) {
	t.Setenv("LC_ALL", "C")
	now := time.Date(2026, 12, 3, 0, 1, 0, 0, time.Local)
	oldClock := clock
	clock = func() time.Time { return now }
	t.Cleanup(func() { clock = oldClock })
	m := newTestModel(t, 120, 40)
	at := now.Add(-3 * time.Minute)
	pane := m.keptPane(attachCoder, at)
	if pane == nil {
		t.Fatal("kept pane")
	}
	if text := ansi.Strip(strings.Join(pane.Session.RenderLines(), "\n")); !strings.Contains(text, "kept from 2026-12-02 23:58") {
		t.Errorf("pane: %s", text)
	}
	m.postNotice(prettylog.KindWarn, "a retained warning")
	m.notices[0].when = at
	if text := ansi.Strip(strings.Join(m.toastLayout().rows, "\n")); !strings.Contains(text, "2026-12-02 23:58:00") {
		t.Errorf("notice: %s", text)
	}
}
