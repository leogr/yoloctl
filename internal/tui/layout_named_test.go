package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/config"
	"github.com/leogr/yoloctl/internal/strictyaml"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

const diskA, diskB = "3f1c0000000000000000000000000001", "3f1c0000000000000000000000000002"

// listNow opens the switch popup and gives it the spaces' layouts as the
// popup's own lister reads them.
func listNow(t *testing.T, m *model, spaces ...string) *spacePicker {
	t.Helper()
	if m.spacePicker == nil {
		m.openSpacePicker()
	}
	if m.spacePicker == nil {
		t.Fatal("no popup")
	}
	if len(spaces) == 0 {
		spaces = []string{"dev"}
	}
	m.spacePicker.request = m.spaceListRequest
	m.receiveSpaceList(spaceListMsg{generation: m.spaceGeneration, request: m.spacePicker.request, names: spaces, layouts: listSpaceLayouts(spaces, spaceDiskID)})
	return m.spacePicker
}

// pickerLabels is each row as drawn, without the count.
func pickerLabels(m *model) []string {
	var out []string
	for _, r := range m.spacePicker.rows {
		out = append(out, layoutLabel(r.space, r.name))
	}
	return out
}

func selectRow(t *testing.T, m *model, label string) {
	t.Helper()
	i := slices.Index(pickerLabels(m), label)
	if i < 0 {
		t.Fatalf("no row %q in %v", label, pickerLabels(m))
	}
	m.spacePicker.row, m.spacePicker.focus = i, 0
}

// submitName types name into Save as or Rename and presses Enter.
func submitName(t *testing.T, m *model, button, name string) {
	t.Helper()
	m.pickerClickButton(button)
	p := m.spacePicker
	if p == nil || p.field == nil {
		t.Fatalf("%q opened no field (notice %q)", button, p.notice)
	}
	p.field.End()
	for line, _ := p.field.Line(); line != ""; line, _ = p.field.Line() {
		p.field.Backspace()
	}
	p.field.Insert(name)
	m.pickerSubmit()
}

func namedFile(t *testing.T, space, disk, name string) []byte {
	t.Helper()
	path, err := namedLayoutPath(space, disk, name)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return raw
}

func namedTabs(t *testing.T, space, disk, name string) int {
	t.Helper()
	l, err := readNamedLayout(space, disk, name)
	if err != nil || l == nil {
		t.Fatalf("%s: %+v %v", name, l, err)
	}
	return len(l.Tabs)
}

// A named layout has its own owner-only file in the space's folder, named
// in lower case and keeping its spelling; the unnamed file is encoded as
// before named layouts, with no name.
func TestNamedLayoutFileAndTheUnnamedOneUnchanged(t *testing.T) {
	m := layoutModel(t, "")
	keptTab(t, m, attachCoder)
	m.saveLayout("dev")
	listNow(t, m)
	submitName(t, m, pickerAssign, "Review")
	if m.layoutName != "Review" || m.spacePicker != nil {
		t.Fatalf("on %q, popup %v", m.layoutName, m.spacePicker)
	}
	path, _ := namedLayoutPath("dev", diskA, "Review")
	if filepath.Base(path) != "review.yaml" || filepath.Base(filepath.Dir(path)) != "dev-"+diskA {
		t.Fatalf("path %s", path)
	}
	for p, mode := range map[string]os.FileMode{path: 0o600, filepath.Dir(path): 0o700} {
		if info, err := os.Stat(p); err != nil || info.Mode().Perm() != mode {
			t.Fatalf("%s: %v %v", p, info, err)
		}
	}
	if !strings.Contains(string(namedFile(t, "dev", diskA, "review")), "name: Review\n") {
		t.Fatal("the file does not keep the spelling")
	}
	// The unnamed file: byte for byte what the encoder wrote before the name.
	type before struct {
		Version int        `yaml:"version"`
		Space   string     `yaml:"space"`
		DiskID  string     `yaml:"disk_id"`
		Saved   time.Time  `yaml:"saved"`
		Shown   int        `yaml:"shown"`
		Tabs    []savedTab `yaml:"tabs"`
	}
	unnamed, _ := layoutFilePath("dev", diskA)
	raw, _ := os.ReadFile(unnamed)
	l, err := readLayoutFile("dev", diskA)
	if err != nil || l == nil {
		t.Fatal(err)
	}
	old, _ := strictyaml.Marshal(before{l.Version, l.Space, l.DiskID, l.Saved, l.Shown, l.Tabs})
	if string(raw) != string(old) {
		t.Fatalf("the unnamed file changed:\n%s\nwant\n%s", raw, old)
	}
	if _, err := readNamedLayout("dev", diskA, "ops"); err != nil {
		t.Fatalf("a missing name is none: %v", err)
	}
	for _, bad := range []string{"", "../x", "a/b", ".hidden", "x y"} {
		if err := validLayoutName(bad); err == nil {
			t.Fatalf("%q accepted", bad)
		}
	}
}

// Two windows claiming one name, in one or two spellings: the first file
// stays byte for byte, the second is refused and keeps its field.
func TestSaveAsRefusesATakenNameAtPublication(t *testing.T) {
	for _, second := range []string{"review", "Review"} {
		t.Run(second, func(t *testing.T) {
			m := layoutModel(t, "")
			keptTab(t, m, attachCoder)
			n := layoutModel2(t, m)
			n.restoreLayout("dev")
			keptTab(t, n, chatDev)
			keptTab(t, n, logsCoder)
			listNow(t, m)
			listNow(t, n)
			submitName(t, m, pickerAssign, "review")
			first := namedFile(t, "dev", diskA, "review")
			submitName(t, n, pickerAssign, second)
			if p := n.spacePicker; p == nil || p.field == nil || !strings.Contains(p.notice, "exists") {
				t.Fatalf("the second claim was not refused: %+v", p)
			}
			if line, _ := n.spacePicker.field.Line(); line != second {
				t.Fatalf("the field lost its text: %q", line)
			}
			if n.layoutName != "" || string(namedFile(t, "dev", diskA, "review")) != string(first) {
				t.Fatal("the second claim changed the window or the file")
			}
			entries, _ := os.ReadDir(filepath.Dir(must(namedLayoutPath("dev", diskA, "review"))))
			if names := dirNames(entries); !slices.Equal(names, []string{".lock", "review.yaml"}) {
				t.Fatalf("folder %v", names)
			}
		})
	}
}

// lastNotice is the newest notice the window posted, or "".
func lastNotice(m *model) string {
	if len(m.notices) == 0 {
		return ""
	}
	return m.notices[len(m.notices)-1].text
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func dirNames(entries []os.DirEntry) []string {
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

// Rename publishes the new name without replacing anything: a taken name
// keeps the source; a change of case rewrites the same file. A window on
// the renamed layout goes on in it.
func TestRenameKeepsItsSourceAndMovesTheWindow(t *testing.T) {
	m := layoutModel(t, "")
	keptTab(t, m, attachCoder)
	listNow(t, m)
	submitName(t, m, pickerAssign, "review")
	n := layoutModel2(t, m)
	n.restoreLayout("dev")
	keptTab(t, n, chatDev)
	listNow(t, n)
	submitName(t, n, pickerAssign, "ops")

	listNow(t, m)
	selectRow(t, m, "dev (review)")
	source := namedFile(t, "dev", diskA, "review")
	submitName(t, m, pickerRename, "OPS")
	if p := m.spacePicker; p == nil || !strings.Contains(p.notice, "exists") || string(namedFile(t, "dev", diskA, "review")) != string(source) {
		t.Fatalf("a refused rename changed its source: %+v", p)
	}
	m.spacePicker.field = nil
	submitName(t, m, pickerRename, "Review")
	if m.layoutName != "Review" || !strings.Contains(string(namedFile(t, "dev", diskA, "review")), "name: Review\n") {
		t.Fatalf("a case-only rename: window %q", m.layoutName)
	}
	listNow(t, m)
	selectRow(t, m, "dev (Review)")
	submitName(t, m, pickerRename, "pairing")
	if m.layoutName != "pairing" || namedTabs(t, "dev", diskA, "pairing") != 1 {
		t.Fatalf("renamed: window %q", m.layoutName)
	}
	if _, err := os.Stat(must(namedLayoutPath("dev", diskA, "review"))); !os.IsNotExist(err) {
		t.Fatalf("the old name stays: %v", err)
	}
	if got := m.contextChip(); got != "dev (pairing) ▾" {
		t.Fatalf("chip %q", got)
	}
	// An autosave into an open named layout replaces it: the last save wins.
	keptTab(t, m, logsCoder)
	m.saveLayout("dev")
	if namedTabs(t, "dev", diskA, "pairing") != 2 {
		t.Fatal("an ordinary save did not replace the named layout")
	}
}

// Rename against another window's save of the old name: the save lands
// wholly before the Rename (and moves with it) or wholly after it (and
// writes the old name again); it is never lost.
func TestRenameAgainstASave(t *testing.T) {
	setup := func(t *testing.T) (*model, *model) {
		m := layoutModel(t, "")
		keptTab(t, m, attachCoder)
		listNow(t, m)
		submitName(t, m, pickerAssign, "review")
		n := layoutModel2(t, m)
		n.switchTo("dev", "review", diskA, false)
		keptTab(t, n, chatDev) // two tabs now
		return m, n
	}
	t.Run("save first", func(t *testing.T) {
		m, n := setup(t)
		n.saveLayout("dev")
		listNow(t, m)
		selectRow(t, m, "dev (review)")
		submitName(t, m, pickerRename, "ops")
		if namedTabs(t, "dev", diskA, "ops") != 2 {
			t.Fatal("the earlier save did not move with the rename")
		}
		if _, err := os.Stat(must(namedLayoutPath("dev", diskA, "review"))); !os.IsNotExist(err) {
			t.Fatal("the old name stays")
		}
	})
	t.Run("save during the rename", func(t *testing.T) {
		m, n := setup(t)
		saved := make(chan struct{})
		old := renameStep
		t.Cleanup(func() { renameStep = old })
		renameStep = func() {
			go func() { n.saveLayout("dev"); close(saved) }()
			select {
			case <-saved:
				t.Error("the save did not wait for the rename's hold")
			case <-time.After(100 * time.Millisecond):
			}
		}
		listNow(t, m)
		selectRow(t, m, "dev (review)")
		submitName(t, m, pickerRename, "ops")
		<-saved
		if namedTabs(t, "dev", diskA, "ops") != 1 || namedTabs(t, "dev", diskA, "review") != 2 {
			t.Fatal("a save that waited for the rename was lost")
		}
	})
}

// A held folder lock makes a save wait, then the save lands; past the
// fail-safe the save says why it did not happen.
func TestTheFolderLockWaitsThenFails(t *testing.T) {
	m := layoutModel(t, "")
	keptTab(t, m, attachCoder)
	listNow(t, m)
	submitName(t, m, pickerAssign, "review")
	keptTab(t, m, chatDev)
	unlock, err := lockNamedLayouts("dev", diskA)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { m.saveLayout("dev"); close(done) }()
	select {
	case <-done:
		t.Fatal("a save did not wait for the held lock")
	case <-time.After(100 * time.Millisecond):
	}
	unlock()
	<-done
	if namedTabs(t, "dev", diskA, "review") != 2 {
		t.Fatal("the save after the hold did not land")
	}

	old := layoutLockWait
	t.Cleanup(func() { layoutLockWait = old })
	layoutLockWait = 50 * time.Millisecond
	unlock, _ = lockNamedLayouts("dev", diskA)
	defer unlock()
	keptTab(t, m, logsCoder)
	m.saveLayout("dev")
	if n := lastNotice(m); !strings.Contains(n, "view not saved: another yoloctl window holds the views of dev; try again") {
		t.Fatalf("notice %q", n)
	}
	if namedTabs(t, "dev", diskA, "review") != 2 {
		t.Fatal("a save past the fail-safe wrote")
	}
}

// The popup lists each space's unnamed layout, then its named ones, with
// counts and the current one; a space whose disk cannot be read lists its
// unnamed row only, and the folder's lock is not a layout.
func TestThePopupListsLayouts(t *testing.T) {
	m := layoutModel(t, "")
	keptTab(t, m, attachCoder)
	listNow(t, m)
	submitName(t, m, pickerAssign, "review")
	keptTab(t, m, chatDev)
	listNow(t, m)
	submitName(t, m, pickerAssign, "ops")
	spaceDiskID = func(space string) (string, error) {
		if space == "broken" {
			return "", os.ErrNotExist
		}
		return diskA, nil
	}
	listNow(t, m, "dev", "broken")
	if got := pickerLabels(m); !slices.Equal(got, []string{"broken", "dev", "dev (ops)", "dev (review)"}) {
		t.Fatalf("rows %v", got)
	}
	for _, width := range []int{120, 80, 40} {
		m.Update(tea.WindowSizeMsg{Width: width, Height: 30})
		o := m.spacePickerOverlay()
		text := ansi.Strip(strings.Join(m.renderPopup(o.frame, o.w, o.h), "\n"))
		for _, want := range []string{"dev (ops) · current", "2 tabs", "dev (review)", "1 tab", "View", "Rename", "Delete"} {
			if !strings.Contains(text, want) {
				t.Fatalf("width %d: %q missing:\n%s", width, want, text)
			}
		}
		for _, row := range m.renderPopup(o.frame, o.w, o.h) {
			if ansi.StringWidth(row) > width {
				t.Fatalf("width %d: a row is %d wide", width, ansi.StringWidth(row))
			}
		}
	}
}

// The buttons act on the view this window is on, labelled View: on a named
// view Rename and Delete. Tab, Shift+Tab, Left and Right move among them;
// Rename opens the field with the view's name, which takes a paste; Delete
// opens the switch dialog that deletes the view and switches to the unnamed
// one; Esc closes the field, then the popup.
func TestThePopupsButtonsByKeyAndMouse(t *testing.T) {
	m := layoutModel(t, "")
	keptTab(t, m, attachCoder)
	listNow(t, m)
	submitName(t, m, pickerAssign, "review")
	p := listNow(t, m)
	if bs := m.pickerButtons(); !slices.Equal(bs, []string{pickerRename, pickerDelete}) {
		t.Fatalf("buttons on a named view: %q", bs)
	}
	selectRow(t, m, "dev") // another row: the buttons still act on dev (review)
	for _, step := range []struct {
		key  tea.Key
		want int
	}{
		{tea.Key{Code: tea.KeyTab}, 1},
		{tea.Key{Code: tea.KeyTab}, 2},
		{tea.Key{Code: tea.KeyTab}, 0},
		{tea.Key{Code: tea.KeyTab, Mod: tea.ModShift}, 2},
		{tea.Key{Code: tea.KeyLeft}, 1},
		{tea.Key{Code: tea.KeyRight}, 2},
		{tea.Key{Code: tea.KeyRight}, 2}, // the last button: no further
	} {
		m.spacePickerKey(step.key)
		if p.focus != step.want {
			t.Fatalf("after %v focus %d, want %d", step.key, p.focus, step.want)
		}
	}
	clickButton(t, m, pickerRename)
	if p.field == nil || p.fieldFor != pickerRename {
		t.Fatal("Rename by mouse")
	}
	m.Update(tea.PasteMsg{Content: "-x"})
	if line, _ := p.field.Line(); line != "review-x" {
		t.Fatalf("Rename opens with this window's view, and takes a paste: %q", line)
	}
	m.spacePickerKey(tea.Key{Code: tea.KeyEscape})
	if p.field != nil || m.spacePicker == nil {
		t.Fatal("Esc closes the field first")
	}
	m.spacePickerKey(tea.Key{Code: tea.KeyEscape})
	if m.spacePicker != nil {
		t.Fatal("Esc closes the popup")
	}
	listNow(t, m)
	clickButton(t, m, pickerDelete)
	if m.spacePicker != nil || m.confirm == nil || m.confirm.deleteName != "review" {
		t.Fatalf("Delete on a named view opens the switch dialog: %+v", m.confirm)
	}
	if o := m.confirmOverlay(); !strings.Contains(o.frame.Title, "Delete view dev (review) and switch to dev?") {
		t.Fatalf("title %q", o.frame.Title)
	}
}

// clickButton presses a button where it is drawn: its word, looked for from
// the bottom of the popup up, so a focus mark on its first cell or the same
// word in a sentence above it does not matter.
func clickButton(t *testing.T, m *model, button string) {
	t.Helper()
	word := strings.TrimSpace(button)
	o := m.spacePickerOverlay()
	rows := m.renderPopup(o.frame, o.w, o.h)
	for y := len(rows) - 1; y >= 0; y-- {
		plain := ansi.Strip(rows[y])
		if i := strings.Index(plain, word); i >= 0 {
			m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: o.x + ansi.StringWidth(plain[:i]), Y: m.tabTop() + o.y + y})
			return
		}
	}
	t.Fatalf("no button %q", button)
}

// A click finds its button by where the popup put it, so the focused one
// (drawn with a mark in its first cell) and its neighbours all take a
// click, in a row and stacked after the View word; the dim ones use the
// dialog's disabled face. Here the window is on the unnamed view: Assign
// name and Delete, whose question forgets what is saved for it.
func TestPickerButtonsTakeClicksWithTheFocusMark(t *testing.T) {
	setup := func(t *testing.T, width int) *model {
		m := layoutModel(t, config.LayoutSaveOnSwitchOrQuit)
		m.Update(tea.WindowSizeMsg{Width: width, Height: 30})
		keptTab(t, m, attachCoder)
		m.saveLayout("dev") // the unnamed view has a saved arrangement
		listNow(t, m)
		return m
	}
	unnamedSaved := func(t *testing.T) bool {
		_, err := os.Stat(must(layoutFilePath("dev", diskA)))
		return err == nil
	}
	for _, width := range []int{120, 24} { // in a row, stacked
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			m := setup(t, width)
			m.spacePickerKey(tea.Key{Code: tea.KeyTab}) // Assign name focused
			o := m.spacePickerOverlay()
			if rows := ansi.Strip(strings.Join(m.renderPopup(o.frame, o.w, o.h), "\n")); !strings.Contains(rows, spaceview.DialogFocus+"Assign name") || !strings.Contains(rows, "View") {
				t.Fatalf("no View row with the focus mark:\n%s", rows)
			}
			clickButton(t, m, pickerDelete) // a neighbour of the focused one
			if !m.spacePicker.deleting {
				t.Fatal("a click on Delete beside the focused Assign name")
			}
			clickButton(t, m, pickerCancel) // the question opens with Cancel focused
			if m.spacePicker.deleting || !unnamedSaved(t) {
				t.Fatal("a click on the focused Cancel")
			}
			m.spacePicker.focus = 2 // Delete focused
			clickButton(t, m, pickerAssign)
			if p := m.spacePicker; p.field == nil || p.fieldFor != pickerAssign {
				t.Fatal("a click on Assign name beside the focused Delete")
			}
			m.spacePickerKey(tea.Key{Code: tea.KeyEscape})
			clickButton(t, m, pickerDelete)
			clickButton(t, m, pickerDelete) // the question's Delete, beside the focused Cancel
			if unnamedSaved(t) || len(m.tabs.Tabs) != 1 {
				t.Fatalf("Delete on the unnamed view forgets its file and keeps the tabs: saved %v, %d tabs", unnamedSaved(t), len(m.tabs.Tabs))
			}
		})
	}
	m := setup(t, 120)
	m.layoutDisk = "" // a window with no disk yet: nothing can act
	o := m.spacePickerOverlay()
	if !slices.Contains(o.frame.Disabled, pickerAssign) || !slices.Contains(o.frame.Disabled, pickerDelete) {
		t.Fatalf("dim buttons %v", o.frame.Disabled)
	}
	// As the popup paints it: its background again after every reset.
	dim := strings.ReplaceAll(spaceview.DialogButton(m.dialogTheme(), "Assign name", spaceview.ButtonAppearance{Disabled: true}), cReset, cReset+m.surfaceBg())
	if rows := strings.Join(m.renderPopup(o.frame, o.w, o.h), "\n"); !strings.Contains(rows, dim) {
		t.Fatal("a dim button is not drawn in the disabled face")
	}
}

// A switch within one space: the dialog names both layouts, the layout
// left is saved, and the chosen one comes back; Enter on the current row
// does nothing.
func TestSwitchWithinOneSpace(t *testing.T) {
	m := layoutModel(t, config.LayoutSaveOnSwitchOrQuit)
	keptTab(t, m, attachCoder)
	listNow(t, m)
	submitName(t, m, pickerAssign, "review")
	keptTab(t, m, chatDev)
	listNow(t, m)
	m.chooseSpace() // the current row
	if m.confirm != nil {
		t.Fatal("Enter on the current row opened a dialog")
	}
	listNow(t, m)
	selectRow(t, m, "dev")
	m.chooseSpace()
	if m.confirm == nil {
		t.Fatal("no dialog")
	}
	if o := m.confirmOverlay(); !strings.Contains(o.frame.Title, "Switch from dev (review) to dev?") {
		t.Fatalf("title %q", o.frame.Title)
	}
	m.acceptSpaceSwitch()
	if m.layoutName != "" || len(m.tabs.Tabs) != 1 || !slices.Equal(m.tabs.Tabs[0].Layout.Panes()[0].Args, attachCoder) {
		t.Fatalf("back on dev: %q, %d tabs", m.layoutName, len(m.tabs.Tabs))
	}
	if namedTabs(t, "dev", diskA, "review") != 2 {
		t.Fatal("the layout left was not saved")
	}
}

// The space destroyed and created again between selecting a named row and
// acting on it: the tabs stay, the new disk's files are untouched, and the
// popup lists again. A restore reads the disk the row came from.
func TestAReplacedSpaceKeepsTabsAndItsNewFiles(t *testing.T) {
	// setup leaves the window on dev's unnamed view (onNamed false) or on
	// dev (review), then replaces the space with a disk that has its own
	// review.
	setup := func(t *testing.T, onNamed bool) *model {
		m := layoutModel(t, "")
		keptTab(t, m, attachCoder)
		m.saveLayout("dev")
		listNow(t, m)
		submitName(t, m, pickerAssign, "review")
		if !onNamed {
			listNow(t, m)
			selectRow(t, m, "dev")
			m.chooseSpace()
			m.acceptSpaceSwitch() // on dev, the unnamed view
		}
		listNow(t, m)
		selectRow(t, m, "dev (review)")
		l := savedLayout{Version: layoutFileVersion, Space: "dev", Name: "review", DiskID: diskB}
		if err := createNamedLayout(l); err != nil {
			t.Fatal(err)
		}
		spaceDiskID = func(string) (string, error) { return diskB, nil }
		return m
	}
	replacement := func(t *testing.T) []byte { return namedFile(t, "dev", diskB, "review") }
	t.Run("switch", func(t *testing.T) {
		m := setup(t, false)
		before := replacement(t)
		m.chooseSpace()
		m.acceptSpaceSwitch()
		if m.layoutName != "" || len(m.tabs.Tabs) != 1 || m.spacePicker == nil || !strings.Contains(m.spacePicker.notice, "was replaced") {
			t.Fatalf("on %q with %d tabs, popup %+v", m.layoutName, len(m.tabs.Tabs), m.spacePicker)
		}
		if string(replacement(t)) != string(before) {
			t.Fatal("the replacement's file changed")
		}
	})
	t.Run("rename", func(t *testing.T) {
		m := setup(t, true)
		before := replacement(t)
		submitName(t, m, pickerRename, "ops")
		if !strings.Contains(m.spacePicker.notice, "was replaced") || string(replacement(t)) != string(before) || namedTabs(t, "dev", diskA, "review") != 1 {
			t.Fatalf("rename on a replaced space: %q", m.spacePicker.notice)
		}
	})
	t.Run("delete and switch", func(t *testing.T) {
		m := setup(t, true)
		before := replacement(t)
		m.pickerClickButton(pickerDelete) // the switch dialog
		if m.confirm == nil || m.confirm.deleteName != "review" {
			t.Fatalf("no delete dialog: %+v", m.confirm)
		}
		m.acceptSpaceSwitch()
		if n := m.activeNotice(); n == nil || !strings.Contains(n.text, "was replaced") || m.layoutName != "review" || len(m.tabs.Tabs) != 1 {
			t.Fatalf("delete on a replaced space: notice %+v, on %q with %d tabs", n, m.layoutName, len(m.tabs.Tabs))
		}
		if string(replacement(t)) != string(before) || namedTabs(t, "dev", diskA, "review") != 1 {
			t.Fatal("a file changed")
		}
	})
	t.Run("forget the unnamed view", func(t *testing.T) {
		m := setup(t, false)
		m.pickerClickButton(pickerDelete)
		m.pickerClickButton(pickerDelete) // the question's Delete
		if !strings.Contains(m.spacePicker.notice, "not forgotten: space dev is not on the disk this window opened") {
			t.Fatalf("forget on a replaced space: %q", m.spacePicker.notice)
		}
		if _, err := os.Stat(must(layoutFilePath("dev", diskA))); err != nil {
			t.Fatalf("the old disk's unnamed file went: %v", err)
		}
	})
	t.Run("restore reads the row's disk", func(t *testing.T) {
		m := setup(t, false)
		m.closeSpacePicker()
		for _, tab := range slices.Clone(m.tabs.Tabs) {
			m.detachTab(tab)
		}
		m.switchTo("dev", "review", diskA, false)
		if m.layoutDisk != diskA || len(m.tabs.Tabs) != 1 {
			t.Fatalf("restored from %s with %d tabs", m.layoutDisk, len(m.tabs.Tabs))
		}
		keptTab(t, m, chatDev)
		m.saveLayout("dev")
		if len(m.tabs.Tabs) != 2 || string(replacement(t)) != "" && namedTabs(t, "dev", diskB, "review") != 0 {
			t.Fatal("a window on the old disk wrote the replacement's layout")
		}
	})
}

// Another window changes only the spelling: this window's row is still its
// current one, with Delete dim, and the chip takes the file's spelling.
func TestACaseOnlyRenameElsewhereKeepsTheCurrentRow(t *testing.T) {
	m := layoutModel(t, "")
	keptTab(t, m, attachCoder)
	listNow(t, m)
	submitName(t, m, pickerAssign, "review")
	if err := renameNamedLayout("dev", diskA, "review", "Review"); err != nil {
		t.Fatal(err)
	}
	listNow(t, m)
	selectRow(t, m, "dev (Review)")
	r, _ := m.spacePicker.selectedRow()
	if !m.isCurrentRow(r) || m.layoutName != "Review" || m.currentRow().name != "Review" {
		t.Fatalf("current %v, name %q", m.isCurrentRow(r), m.layoutName)
	}
}

// A named file that cannot be read keeps its row: Assign name onto its name
// is refused; a window that opens it sees the read error and keeps the bytes
// until a real change, cannot rename it, and can delete it through the
// switch dialog.
func TestAnUnreadableNamedLayout(t *testing.T) {
	m := layoutModel(t, "")
	keptTab(t, m, attachCoder)
	listNow(t, m)
	submitName(t, m, pickerAssign, "review")
	listNow(t, m)
	selectRow(t, m, "dev")
	m.chooseSpace()
	m.acceptSpaceSwitch()
	path := must(namedLayoutPath("dev", diskA, "review"))
	if err := os.WriteFile(path, []byte("version: 9\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	listNow(t, m)
	for _, width := range []int{120, 80, 40} {
		m.Update(tea.WindowSizeMsg{Width: width, Height: 30})
		o := m.spacePickerOverlay()
		if text := ansi.Strip(strings.Join(m.renderPopup(o.frame, o.w, o.h), "\n")); !strings.Contains(text, "dev (review) · cannot be read") {
			t.Fatalf("width %d:\n%s", width, text)
		}
	}
	submitName(t, m, pickerAssign, "Review")
	if !strings.Contains(m.spacePicker.notice, "exists") {
		t.Fatalf("save as onto it: %q", m.spacePicker.notice)
	}
	m.spacePicker.field = nil
	n := layoutModel2(t, m)
	n.switchTo("dev", "review", diskA, false)
	if note := lastNotice(n); !strings.Contains(note, "saved view not read") {
		t.Fatalf("opening it: %q", note)
	}
	n.saveLayout("dev")
	if raw, _ := os.ReadFile(path); string(raw) != "version: 9\n" {
		t.Fatal("an unread layout was replaced without an edit")
	}
	listNow(t, n)
	if why := n.pickerWhy(pickerRename); !strings.Contains(why, "cannot be read") {
		t.Fatalf("rename why %q", why)
	}
	n.pickerClickButton(pickerDelete) // asks in the switch dialog
	if n.confirm == nil || n.confirm.deleteName != "review" {
		t.Fatalf("Delete did not ask: %+v", n.confirm)
	}
	n.acceptSpaceSwitch()
	if _, err := os.Stat(path); !os.IsNotExist(err) || n.layoutName != "" {
		t.Fatalf("not deleted (%v), or the window stayed on it (%q)", err, n.layoutName)
	}
}

// The proposal's two terminals on one space: on different layouts each gets
// its own tabs; on the same one the last save wins; a layout deleted by a
// window on it is written again by the next save of another window that
// still shows it.
func TestTwoWindowsOnOneSpace(t *testing.T) {
	m := layoutModel(t, "")
	keptTab(t, m, attachCoder)
	m.saveLayout("dev")
	listNow(t, m)
	submitName(t, m, pickerAssign, "review")
	keptTab(t, m, chatDev)
	m.saveLayout("dev")
	n := layoutModel2(t, m)
	n.restoreLayout("dev")
	if len(n.tabs.Tabs) != 1 || namedTabs(t, "dev", diskA, "review") != 2 {
		t.Fatal("one on dev, one on dev (review): each its own tabs")
	}
	o := layoutModel2(t, m)
	o.switchTo("dev", "review", diskA, false)
	keptTab(t, o, logsCoder)
	o.saveLayout("dev")
	m.saveLayout("dev") // unchanged since its last save: nothing written
	if namedTabs(t, "dev", diskA, "review") != 3 {
		t.Fatal("both on dev (review): the last save wins")
	}
	d := layoutModel2(t, m) // a third window on dev (review) deletes it
	d.switchTo("dev", "review", diskA, false)
	listNow(t, d)
	d.pickerClickButton(pickerDelete)
	d.acceptSpaceSwitch()
	if _, err := os.Stat(must(namedLayoutPath("dev", diskA, "review"))); !os.IsNotExist(err) || d.layoutName != "" || len(d.tabs.Tabs) != 1 {
		t.Fatalf("not deleted, or the deleting window is not on dev's unnamed view: %q with %d tabs", d.layoutName, len(d.tabs.Tabs))
	}
	keptTab(t, o, attachCoder)
	o.saveLayout("dev")
	if namedTabs(t, "dev", diskA, "review") != 4 {
		t.Fatal("a window on a deleted layout saves it again")
	}
}

// Assign name needs a window bound to its space's disk.
func TestAssignNameNeedsABoundWindow(t *testing.T) {
	m := layoutModel(t, "")
	m.layoutDisk = ""
	listNow(t, m)
	if why := m.pickerWhy(pickerAssign); !strings.Contains(why, "no disk yet") {
		t.Fatalf("why %q", why)
	}
}
