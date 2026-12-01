package tui

import (
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestReviewWheelAtLastRowKeepsSaveAs(t *testing.T) {
	m := layoutModel(t, "")
	p := listNow(t, m, "dev")
	m.spacePickerKey(tea.Key{Code: tea.KeyTab})
	if p.focus != 1 {
		t.Fatalf("Tab should focus Save as, got focus %d", p.focus)
	}
	o := m.spacePickerOverlay()
	m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelDown, X: o.x + 3, Y: m.tabTop() + o.y + 2})
	m.spacePickerKey(tea.Key{Code: tea.KeyEnter})
	if m.spacePicker == nil || p.field == nil || p.fieldFor != pickerAssign {
		t.Fatal("wheel at the last row changed what Enter did on Save as")
	}
}
