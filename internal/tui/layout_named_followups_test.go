package tui

import (
	"os"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/config"
	"github.com/mattn/go-runewidth"
)

// A long layout name gives way before the command line: the chip cuts the
// name, down to "…", so the line keeps chipPaletteKeep cells (half the row
// when that is less) as far as cutting the name allows; a short name, or a
// wide window, shows it in full.
func TestTheChipCutsALongLayoutName(t *testing.T) {
	long := "frontend-platform-release-candidate-checks-for-december"
	for _, tc := range []struct {
		width int
		name  string
		full  bool
	}{
		{80, long, false},
		{120, long, true},
		{80, "review", true},
		{40, long, false},
	} {
		m := layoutModel(t, "")
		m.Update(tea.WindowSizeMsg{Width: tc.width, Height: 30})
		m.layoutName = tc.name
		chip := m.contextChip()
		if got := strings.Contains(chip, "("+tc.name+")"); got != tc.full {
			t.Fatalf("width %d, %q: chip %q", tc.width, tc.name, chip)
		}
		if !strings.HasPrefix(chip, "dev (") || !strings.HasSuffix(chip, ") ▾") {
			t.Fatalf("width %d: chip %q lost its space or its arrow", tc.width, chip)
		}
		shortest := m.width - len([]rune(brandPrefix())) - runewidth.StringWidth("dev (…) ▾") - 2 // the most the name can give
		if keep := min(chipPaletteKeep, tc.width/2, shortest); m.paletteRegion() < keep {
			t.Fatalf("width %d, %q: command line %d cells, want at least %d", tc.width, tc.name, m.paletteRegion(), keep)
		}
		if tc.width == 40 && chip != "dev (…) ▾" {
			t.Fatalf("width 40: the name gives all it can: chip %q", chip)
		}
		if w := runewidth.StringWidth(m.headerChips()); w > tc.width {
			t.Fatalf("width %d: chips %d wide", tc.width, w)
		}
	}
}

// A refused name is explained in plain words, never with the pattern.
func TestARefusedLayoutNameInPlainWords(t *testing.T) {
	m := layoutModel(t, "")
	listNow(t, m)
	for name, want := range map[string]string{
		"my review": "A–Z, a–z, 0–9, '.', '_' and '-'",
		"café":      "A–Z, a–z, 0–9",
		"   ":       "type a name",
	} {
		submitName(t, m, pickerAssign, name)
		p := m.spacePicker
		if p == nil || !strings.Contains(p.notice, want) || strings.Contains(p.notice, "^[") {
			t.Fatalf("%q: notice %q", name, p.notice)
		}
		p.field = nil
	}
}

// A reason shown for a dim button goes when the selection moves, by key or
// by wheel; Tab passing over a dim button says why, as a click does. A
// refusal of the typed name stays while the list moves under the field.
func TestADimReasonFollowsTheSelectionAndTheKeyboard(t *testing.T) {
	m := layoutModel(t, "")
	listNow(t, m)
	submitName(t, m, pickerAssign, "review")
	listNow(t, m)
	selectRow(t, m, "dev")
	m.chooseSpace()
	m.acceptSpaceSwitch() // back on dev's unnamed view, with dev (review) listed
	p := listNow(t, m)
	disk := m.layoutDisk
	m.layoutDisk = "" // as a window whose space has no disk yet: nothing can act
	selectRow(t, m, "dev")
	clickButton(t, m, pickerAssign)
	if !strings.Contains(p.notice, "no disk yet") {
		t.Fatalf("a click on the dim Assign name: %q", p.notice)
	}
	m.spacePickerKey(tea.Key{Code: tea.KeyDown})
	if p.notice != "" {
		t.Fatalf("Down kept the old reason: %q", p.notice)
	}
	selectRow(t, m, "dev")
	clickButton(t, m, pickerDelete)
	o := m.spacePickerOverlay()
	m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelDown, X: o.x + 3, Y: m.tabTop() + o.y + 2})
	if p.notice != "" {
		t.Fatalf("the wheel kept the old reason: %q", p.notice)
	}
	selectRow(t, m, "dev")
	m.spacePickerKey(tea.Key{Code: tea.KeyTab}) // passes over Assign name and Delete to the list
	if p.focus != 0 || !strings.Contains(p.notice, "Assign name: this window's space has no disk yet") || !strings.Contains(p.notice, "Delete: this window's space has no disk yet") {
		t.Fatalf("Tab over the dim buttons: focus %d, notice %q", p.focus, p.notice)
	}
	m.layoutDisk = disk
	m.spacePickerKey(tea.Key{Code: tea.KeyTab})
	if p.focus != 1 || p.notice != "" {
		t.Fatalf("Tab with nothing passed over: focus %d, notice %q", p.focus, p.notice)
	}
	// A refusal of the typed name belongs to the open field.
	submitName(t, m, pickerAssign, "review")
	if !strings.Contains(p.notice, "exists") || p.field == nil {
		t.Fatalf("fixture: %q", p.notice)
	}
	o = m.spacePickerOverlay()
	row := p.row
	m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelDown, X: o.x + 3, Y: m.tabTop() + o.y + 2})
	if p.row == row || !strings.Contains(p.notice, "exists") {
		t.Fatalf("the wheel under the field: row %d (was %d), notice %q", p.row, row, p.notice)
	}
}

// Delete on a named view with unsaved edits removes it for good: the window
// switches to the unnamed view without saving the deleted one on the way.
func TestDeletingANamedViewDoesNotSaveIt(t *testing.T) {
	m := layoutModel(t, config.LayoutSaveOnSwitchOrQuit)
	keptTab(t, m, attachCoder)
	m.saveLayout("dev")
	listNow(t, m)
	submitName(t, m, pickerAssign, "review")
	keptTab(t, m, chatDev) // an edit not saved yet
	listNow(t, m)
	m.pickerClickButton(pickerDelete)
	if m.confirm == nil || m.confirm.deleteName != "review" {
		t.Fatalf("no delete dialog: %+v", m.confirm)
	}
	m.acceptSpaceSwitch()
	if _, err := os.Stat(must(namedLayoutPath("dev", diskA, "review"))); !os.IsNotExist(err) {
		t.Fatalf("the deleted view was saved on the way out: %v", err)
	}
	if m.layoutName != "" || len(m.tabs.Tabs) != 1 {
		t.Fatalf("not on dev's unnamed view: %q with %d tabs", m.layoutName, len(m.tabs.Tabs))
	}
}
