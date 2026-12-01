package tui

import (
	"bytes"
	"os"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/config"
)

// Review cases of the named layouts popup: a rename of this window's own
// layout, the wheel during Rename and Delete, the Delete question's words,
// the header's close mark, the name field's insertion point, and a
// spelling read from another window's rename.

func TestReviewNamedRenameThenLeave(t *testing.T) {
	for _, localEdit := range []bool{false, true} {
		name := "no local edit"
		if localEdit {
			name = "local edit before rename"
		}
		t.Run(name, func(t *testing.T) {
			a := layoutModel(t, config.LayoutSaveOnSwitchOrQuit)
			keptTab(t, a, attachCoder)
			listNow(t, a)
			submitName(t, a, pickerAssign, "review")
			b := layoutModel2(t, a)
			b.switchTo("dev", "review", diskA, false)
			keptTab(t, b, chatDev)
			b.saveLayout("dev")
			want := 2
			if localEdit {
				keptTab(t, a, logsCoder)
				keptTab(t, a, chatDev)
				want = 3
			}
			listNow(t, a)
			selectRow(t, a, "dev (review)")
			submitName(t, a, pickerRename, "ops")
			a.closeSpacePicker()
			a.saveLayout("dev") // Both Ctrl+D and an accepted switch call this.
			if got := namedTabs(t, "dev", diskA, "ops"); got != want {
				t.Fatalf("ops has %d tabs after leaving, want %d", got, want)
			}
		})
	}
}

func reviewLayoutPicker(t *testing.T) *model {
	t.Helper()
	m := layoutModel(t, config.LayoutSaveOnSwitchOrQuit)
	for _, name := range []string{"alpha", "beta"} {
		l := m.snapshotLayout("dev", diskA)
		l.Name = name
		if err := createNamedLayout(l); err != nil {
			t.Fatal(err)
		}
	}
	listNow(t, m)
	selectRow(t, m, "dev (alpha)")
	return m
}

func reviewLayoutExists(t *testing.T, name string) bool {
	t.Helper()
	l, err := readNamedLayout("dev", diskA, name)
	if err != nil {
		t.Fatal(err)
	}
	return l != nil
}

// Adapted for views (r3): the buttons act on the view this window is on, so
// the window is put on alpha first. Rename keeps acting on alpha while the
// wheel moves the list; Delete asks in the switch dialog, where the list
// is gone.
func TestReviewNamedLayoutWheelDuringAction(t *testing.T) {
	for _, action := range []string{pickerRename, pickerDelete} {
		t.Run(strings.TrimSpace(action), func(t *testing.T) {
			m := reviewLayoutPicker(t)
			m.closeSpacePicker()
			m.switchTo("dev", "alpha", diskA, false)
			listNow(t, m)
			selectRow(t, m, "dev (alpha)")
			m.pickerClickButton(action)
			if action == pickerRename {
				f := m.spacePicker.field
				for range "alpha" {
					f.Backspace()
				}
				f.Insert("ops")
				o := m.spacePickerOverlay()
				m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelDown, X: o.x + 3, Y: m.tabTop() + o.y + 2})
				m.spacePickerKey(tea.Key{Code: tea.KeyEnter})
			} else {
				if m.confirm == nil || m.confirm.deleteName != "alpha" {
					t.Fatalf("no delete dialog for alpha: %+v", m.confirm)
				}
				m.acceptSpaceSwitch()
			}
			if reviewLayoutExists(t, "alpha") || !reviewLayoutExists(t, "beta") {
				t.Fatal("wheel changed the layout acted upon")
			}
			if action == pickerRename && !reviewLayoutExists(t, "ops") {
				t.Fatal("rename did not publish the new name")
			}
		})
	}
}

func reviewLayoutClickText(t *testing.T, m *model, needle string) {
	t.Helper()
	o := m.spacePickerOverlay()
	for y, row := range m.renderPopup(o.frame, o.w, o.h) {
		plain := ansi.Strip(row)
		if i := strings.Index(plain, needle); i >= 0 {
			m.Update(tea.MouseClickMsg{Button: tea.MouseLeft,
				X: o.x + ansi.StringWidth(plain[:i]), Y: m.tabTop() + o.y + y})
			return
		}
	}
	t.Fatalf("picker did not draw %q", needle)
}

// Adapted for views (r3): the question in the popup is now the unnamed
// view's ("Forget what is saved for the view dev?"); its sentence stays
// inert and its drawn Delete forgets the unnamed view's file.
func TestReviewNamedDeleteQuestionIsInert(t *testing.T) {
	m := reviewLayoutPicker(t)
	keptTab(t, m, attachCoder)
	m.saveLayout("dev")
	saved := func() bool { _, err := os.Stat(must(layoutFilePath("dev", diskA))); return err == nil }
	m.pickerClickButton(pickerDelete)
	reviewLayoutClickText(t, m, "Forget what is saved")
	if !saved() || !m.spacePicker.deleting {
		t.Fatal("clicking the sentence confirmed deletion")
	}
	reviewLayoutClickText(t, m, "Delete  ") // button label followed by row padding
	if saved() {
		t.Fatal("clicking the button did not forget the unnamed view")
	}
}

func TestReviewNamedPickerCloseGlyph(t *testing.T) {
	m := reviewLayoutPicker(t)
	reviewLayoutClickText(t, m, "✕")
	if m.spacePicker != nil {
		t.Fatal("clicking the visible close control left the picker open")
	}
}

// Select a cell in the actual frame, including footer prose as well as buttons.
func reviewPickerPoint(t *testing.T, m *model, needle string) tea.Mouse {
	t.Helper()
	o := m.spacePickerOverlay()
	for y, styled := range m.renderPopup(o.frame, o.w, o.h) {
		line := ansi.Strip(styled)
		if i := strings.Index(line, needle); i >= 0 {
			return tea.Mouse{Button: tea.MouseLeft, X: o.x + ansi.StringWidth(line[:i]), Y: m.tabTop() + o.y + y}
		}
	}
	t.Fatalf("picker does not display %q", needle)
	return tea.Mouse{}
}

func TestReviewNamedPickerCloseMark(t *testing.T) {
	m := layoutModel(t, "")
	listNow(t, m)
	m.Update(tea.MouseClickMsg(reviewPickerPoint(t, m, "✕")))
	if m.spacePicker != nil {
		t.Fatal("clicking the picker close mark left it open")
	}
}

// Adapted for views (r3): the question is the unnamed view's; its sentence
// leaves the file and the Cancel-focused question in place, and Cancel
// changes nothing.
func TestReviewNamedDeleteQuestionIsText(t *testing.T) {
	m := layoutModel(t, "")
	keptTab(t, m, attachCoder)
	m.saveLayout("dev")
	n := layoutModel2(t, m)
	n.restoreLayout("dev")
	listNow(t, n)
	n.pickerClickButton(pickerDelete)
	unnamed := func() []byte { raw, _ := os.ReadFile(must(layoutFilePath("dev", diskA))); return raw }
	before := unnamed()
	n.Update(tea.MouseClickMsg(reviewPickerPoint(t, n, "Forget what is saved")))
	unchanged := len(before) > 0 && bytes.Equal(before, unnamed())
	if !unchanged || n.spacePicker == nil || !n.spacePicker.deleting || n.spacePicker.deleteYes {
		t.Fatal("the explanatory text should leave the file and Cancel-focused question in place")
	}
	n.pickerClickButton(pickerCancel)
	if !bytes.Equal(before, unnamed()) {
		t.Fatal("cancel changed the file")
	}
}

func TestReviewNamedRenameKeepsItsSourceWhileTyping(t *testing.T) {
	m := layoutModel(t, "")
	keptTab(t, m, attachCoder)
	listNow(t, m)
	submitName(t, m, pickerAssign, "ops")
	n := layoutModel2(t, m)
	n.restoreLayout("dev")
	keptTab(t, n, logsCoder)
	listNow(t, n)
	submitName(t, n, pickerAssign, "review")
	if namedTabs(t, "dev", diskA, "ops") != 1 || namedTabs(t, "dev", diskA, "review") != 2 {
		t.Fatal("setup requires two distinct arrangements")
	}
	listNow(t, m)
	selectRow(t, m, "dev (ops)")
	m.pickerClickButton(pickerRename)
	for range len("ops") {
		m.spacePickerKey(tea.Key{Code: tea.KeyBackspace})
	}
	m.Update(tea.PasteMsg{Content: "pairing"})
	point := reviewPickerPoint(t, m, "dev (ops)")
	point.Button = tea.MouseWheelDown
	m.Update(tea.MouseWheelMsg(point))
	m.spacePickerKey(tea.Key{Code: tea.KeyEnter})
	if got := namedTabs(t, "dev", diskA, "pairing"); got != 1 {
		t.Fatalf("pairing contains %d tabs, expected ops's one tab", got)
	}
	if got := namedTabs(t, "dev", diskA, "review"); got != 2 {
		t.Fatalf("review contains %d tabs, expected its two original tabs", got)
	}
}

func TestReviewNamedRenamePreservesAnotherWindowsSavedTabs(t *testing.T) {
	m := layoutModel(t, "")
	keptTab(t, m, attachCoder)
	listNow(t, m)
	submitName(t, m, pickerAssign, "review")
	n := layoutModel2(t, m)
	n.switchTo("dev", "review", diskA, false)
	keptTab(t, n, logsCoder)
	n.saveLayout("dev")
	// The first window has made no change to its tabs.
	m.saveLayout("dev")
	if namedTabs(t, "dev", diskA, "review") != 2 {
		t.Fatal("control: an unchanged window overwrote a newer save before Rename")
	}
	listNow(t, m)
	selectRow(t, m, "dev (review)")
	submitName(t, m, pickerRename, "ops")
	if namedTabs(t, "dev", diskA, "ops") != 2 {
		t.Fatal("Rename did not carry the newer arrangement")
	}
	m.closeSpacePicker()
	m.saveLayout("dev") // ordinary save at clean quit or switch
	if namedTabs(t, "dev", diskA, "ops") != 2 {
		t.Fatal("leaving without editing a tab overwrote the newer arrangement")
	}
	keptTab(t, m, chatDev)
	keptTab(t, m, logsCoder)
	m.saveLayout("dev")
	if namedTabs(t, "dev", diskA, "ops") != 3 {
		t.Fatal("a real edit should save the first window's arrangement")
	}
}

func TestReviewNamedFieldShowsInsertionPointAtHome(t *testing.T) {
	m := layoutModel(t, "")
	listNow(t, m)
	m.pickerClickButton(pickerAssign)
	name := "frontend-platform-release-candidate-checks-for-december"
	m.Update(tea.PasteMsg{Content: name})
	m.spacePickerKey(tea.Key{Code: tea.KeyHome})
	m.spacePickerKey(tea.Key{Text: "x", Code: 'x'})
	line, cursor := m.spacePicker.field.Line()
	if line != "x"+name || cursor != 1 {
		t.Fatalf("field state %q at %d", line, cursor)
	}
	o := m.spacePickerOverlay()
	view := ansi.Strip(strings.Join(m.renderPopup(o.frame, o.w, o.h), "\n"))
	if !strings.Contains(view, "x█f") {
		t.Fatalf("the field hides the edit at its insertion point\n%s", view)
	}
}

func TestReviewNamedPickerRefreshThenLeave(t *testing.T) {
	for _, tc := range []struct {
		name        string
		openPicker  bool
		editLocally bool
		wantTabs    int
	}{
		{"leave without reopening picker", false, false, 2},
		{"read new spelling only", true, false, 2},
		{"read new spelling with a local edit", true, true, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := layoutModel(t, config.LayoutSaveOnSwitchOrQuit)
			keptTab(t, a, attachCoder)
			listNow(t, a)
			submitName(t, a, pickerAssign, "review")

			b := layoutModel2(t, a)
			b.switchTo("dev", "review", diskA, false)
			keptTab(t, b, chatDev)
			b.saveLayout("dev")
			listNow(t, b)
			selectRow(t, b, "dev (review)")
			submitName(t, b, pickerRename, "Review")
			b.closeSpacePicker()
			if got := namedTabs(t, "dev", diskA, "Review"); got != 2 {
				t.Fatalf("after B's rename got %d saved tabs, want 2", got)
			}

			if tc.editLocally {
				keptTab(t, a, logsCoder)
				keptTab(t, a, chatDev)
			}
			if tc.openPicker {
				listNow(t, a)
				if a.layoutName != "Review" {
					t.Fatalf("picker has not observed B's spelling: %q", a.layoutName)
				}
				a.closeSpacePicker()
			}
			a.saveLayout("dev") // Shared Ctrl+D and switch-away path.
			if got := namedTabs(t, "dev", diskA, "Review"); got != tc.wantTabs {
				t.Fatalf("after A leaves got %d saved tabs, want %d", got, tc.wantTabs)
			}
		})
	}
}
