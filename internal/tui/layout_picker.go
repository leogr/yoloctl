package tui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/atomicfile"
	"github.com/leogr/yoloctl/internal/tui/palette"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
	"github.com/leogr/yoloctl/pkg/prettylog"
)

// The space switch popup lists each space's layouts: its unnamed one, then
// its named ones; a row switches this window to it. The person calls a
// layout a view: the buttons act on the view this window is on, labelled
// View. On the unnamed view, Assign name names this window's tabs and puts
// the window on the new name, and Delete forgets what is saved for it; on
// a named view, Rename renames it and Delete deletes it and switches the
// window to the unnamed view. Files and code keep saying layout. A row keeps
// the disk it was listed from, and every action checks the disk again
// before its first effect.

// viewWord is what the person calls a layout, on the button row and in
// every message about it. leogr may change it.
const viewWord = "View"

// viewNoun is viewWord inside a sentence.
func viewNoun() string { return strings.ToLower(viewWord) }

const (
	pickerAssign = " Assign name "
	pickerRename = " Rename "
	pickerDelete = " Delete "
	pickerCancel = " Cancel "
)

// pickerButtons are the buttons for the view this window is on.
func (m *model) pickerButtons() []string {
	if m.layoutName == "" {
		return []string{pickerAssign, pickerDelete}
	}
	return []string{pickerRename, pickerDelete}
}

// currentRow is the row of the view this window is on, or that view as the
// window knows it when the list does not hold it.
func (m *model) currentRow() pickerRow {
	if p := m.spacePicker; p != nil {
		for _, r := range p.rows {
			if m.isCurrentRow(r) {
				return r
			}
		}
	}
	return pickerRow{space: m.ctxSpace, name: m.layoutName, disk: m.layoutDisk}
}

// spaceLayouts is what the popup shows of one space: its disk, its unnamed
// layout's tab count and its named layouts.
type spaceLayouts struct {
	disk    string
	unnamed int
	named   []namedEntry
}

// listSpaceLayouts reads each space's layouts for the popup, off the
// screen's goroutine. A space whose disk cannot be read lists its unnamed
// row only, as before named layouts.
func listSpaceLayouts(names []string, diskOf func(string) (string, error)) map[string]spaceLayouts {
	out := make(map[string]spaceLayouts, len(names))
	for _, space := range names {
		disk, err := diskOf(space)
		if err != nil {
			continue
		}
		s := spaceLayouts{disk: disk}
		if l, err := readLayoutFile(space, disk); err == nil && l != nil {
			s.unnamed = len(l.Tabs)
		}
		s.named, _ = listNamedLayouts(space, disk)
		out[space] = s
	}
	return out
}

// pickerRows is the popup's list: each space, then its named layouts.
func (m *model) pickerRows(names []string, layouts map[string]spaceLayouts) []pickerRow {
	var rows []pickerRow
	for _, space := range names {
		s := layouts[space]
		rows = append(rows, pickerRow{space: space, disk: s.disk, tabs: s.unnamed})
		for _, e := range s.named {
			rows = append(rows, pickerRow{space: space, name: e.name, disk: s.disk, tabs: e.tabs, unreadable: e.unreadable})
		}
	}
	// The window's own named layout takes the spelling its file holds now.
	for _, r := range rows {
		if r.name != "" && r.unreadable == "" && m.isCurrentRow(r) {
			m.renameWindowLayout(r.name)
		}
	}
	return rows
}

// renameWindowLayout gives this window's layout a new name. Without unsaved
// edits the window is still what was saved, now under the new name, so
// leaving writes nothing over that file; with them, they are saved as
// before.
func (m *model) renameWindowLayout(name string) {
	if name == m.layoutName {
		return
	}
	unsaved := layoutFingerprint(m.snapshotLayout(m.ctxSpace, m.layoutDisk)) != m.layoutSaved
	m.layoutName = name
	if !unsaved {
		m.layoutSaved = layoutFingerprint(m.snapshotLayout(m.ctxSpace, m.layoutDisk))
	}
}

// layoutLabel is how a layout is named on screen: dev, or dev (review).
func layoutLabel(space, name string) string {
	if name == "" {
		return space
	}
	return space + " (" + name + ")"
}

// isCurrentRow reports the layout this window is on. A named layout is the
// same one by its name in any spelling and by its disk.
func (m *model) isCurrentRow(r pickerRow) bool {
	if r.space != m.ctxSpace || layoutKey(r.name) != layoutKey(m.layoutName) {
		return false
	}
	return r.name == "" || r.disk == m.layoutDisk
}

// pickerWhy is why a button cannot act now, or "" when it can.
func (m *model) pickerWhy(button string) string {
	p := m.spacePicker
	if p == nil || p.loading || p.err != "" {
		return "the list is not ready"
	}
	if !m.keepsLayout() || m.layoutDisk == "" {
		return "this window's space has no disk yet"
	}
	if r := m.currentRow(); button == pickerRename && r.unreadable != "" {
		return "cannot be read: " + r.unreadable
	}
	return ""
}

func (m *model) pickerEnabled(focus int) bool {
	if focus == 0 {
		return true
	}
	bs := m.pickerButtons()
	return !m.spacePicker.buttonsHidden && focus <= len(bs) && m.pickerWhy(bs[focus-1]) == ""
}

// pickerNextFocus moves focus by step among the list (when cycling) and the
// buttons that can act, skipping the others.
func (m *model) pickerNextFocus(focus, step int, cycle bool) int {
	n := len(m.pickerButtons()) + 1
	for i := 1; i < n; i++ {
		next := focus + step*i
		if !cycle && (next < 1 || next >= n) {
			return focus
		}
		next = (next%n + n) % n
		if m.pickerEnabled(next) {
			return next
		}
	}
	return focus
}

// pickerMoveFocus moves focus by step and says why each button it passed
// over cannot act, so the keyboard learns what a click on a dim one shows.
func (m *model) pickerMoveFocus(step int, cycle bool) {
	p := m.spacePicker
	next := m.pickerNextFocus(p.focus, step, cycle)
	bs := m.pickerButtons()
	n := len(bs) + 1
	var why []string
	for f := p.focus + step; ; f += step {
		if cycle {
			f = (f%n + n) % n
		} else if f < 1 || f >= n {
			break
		}
		if f == next || f == p.focus {
			break
		}
		if f > 0 {
			if reason := m.pickerWhy(bs[f-1]); reason != "" {
				why = append(why, strings.TrimSpace(bs[f-1])+": "+reason)
			}
		}
	}
	p.focus = next
	p.notice = strings.Join(why, "; ")
}

// pickerFrameButtons are the popup's buttons now: the view's two actions,
// or the Delete question's two, with the focused one selected.
func (m *model) pickerFrameButtons() (buttons []string, selected string, disabled []string) {
	p := m.spacePicker
	switch {
	case p.field != nil, p.buttonsHidden:
		return nil, "", nil
	case p.deleting:
		selected = pickerCancel
		if p.deleteYes {
			selected = pickerDelete
		}
		return []string{pickerCancel, pickerDelete}, selected, nil
	}
	bs := m.pickerButtons()
	for i, b := range bs {
		if m.pickerWhy(b) != "" {
			disabled = append(disabled, b)
		}
		if p.focus == i+1 {
			selected = b
		}
	}
	return bs, selected, disabled
}

// pickerFooter is the popup's footer rows at inner width, with a style per
// row: a notice, the buttons (or the name field, or the Delete question),
// then the hint.
func (m *model) pickerFooter(inner int, theme spaceview.Theme) ([]string, []func(string) string) {
	p := m.spacePicker
	var rows []string
	var styles []func(string) string
	add := func(text string, style func(string) string) {
		for _, line := range strings.Split(ansi.Wordwrap(text, max(inner, 1), ""), "\n") {
			rows = append(rows, ansi.Truncate(line, max(inner, 1), "…"))
			styles = append(styles, style)
		}
	}
	text := func(st spaceview.Style) func(string) string {
		return func(line string) string { return spaceview.StyleText(line, st) }
	}
	// A popup narrower than its widest button shows the list and the hint
	// only: its actions wait for a wider window.
	p.buttonsHidden = inner < pickerButtonWidth()
	if p.buttonsHidden {
		p.field, p.deleting, p.focus = nil, false, 0
		hint, hintStyles := m.spacePickerHint(inner, theme)
		return hint, hintStyles
	}
	if p.notice != "" {
		add(p.notice, m.noticeFooterLine(prettylog.KindWarn))
	}
	switch {
	case p.field != nil:
		line, cursor := p.field.Line()
		shown := "Name: " + fieldWindow(line, cursor, inner-ansi.StringWidth("Name: "))
		rows, styles = append(rows, shown), append(styles, text(spaceview.Style{FG: theme.Bright}))
		verb := "assigns it"
		if p.fieldFor == pickerRename {
			verb = "renames"
		}
		add("Enter "+verb+" · Esc cancels", text(spaceview.Style{FG: theme.Dim}))
	case p.deleting:
		add("Forget what is saved for the "+viewNoun()+" "+m.ctxSpace+"? This window's tabs stay open and are saved again at the next change.", text(spaceview.Style{FG: theme.Text}))
		m.addButtonRows(&rows, &styles, "", []string{pickerCancel, pickerDelete}, inner)
	default:
		m.addButtonRows(&rows, &styles, viewWord, m.pickerButtons(), inner)
	}
	rows, styles = append(rows, ""), append(styles, nil)
	hint, hintStyles := m.spacePickerHint(inner, theme)
	return append(rows, hint...), append(styles, hintStyles...)
}

// fieldWindow is the part of a typed line that fits width cells with the
// insertion point (█) in it, so an edit anywhere stays in view; text cut
// off on either side is marked with "…".
func fieldWindow(line string, cursor, width int) string {
	runes := []rune(line)
	text := append(append(append([]rune{}, runes[:cursor]...), '█'), runes[cursor:]...)
	cells := func(lo, hi int) int {
		w := ansi.StringWidth(string(text[lo:hi]))
		if lo > 0 {
			w++
		}
		if hi < len(text) {
			w++
		}
		return w
	}
	lo, hi := cursor, cursor+1
	for grew := true; grew; {
		grew = false
		if hi < len(text) && cells(lo, hi+1) <= width {
			hi, grew = hi+1, true
		}
		if lo > 0 && cells(lo-1, hi) <= width {
			lo, grew = lo-1, true
		}
	}
	shown := string(text[lo:hi])
	if lo > 0 {
		shown = "…" + shown
	}
	if hi < len(text) {
		shown += "…"
	}
	return shown
}

// pickerButtonWidth is the widest button's width.
func pickerButtonWidth() int {
	w := 0
	for _, b := range []string{pickerAssign, pickerRename, pickerDelete, pickerCancel} {
		w = max(w, ansi.StringWidth(b))
	}
	return w
}

// addButtonRows puts the buttons, after lead, on one row where they fit,
// else lead on its own row and one row each.
func (m *model) addButtonRows(rows *[]string, styles *[]func(string) string, lead string, buttons []string, inner int) {
	inline := strings.Join(buttons, " ")
	if lead != "" {
		inline = lead + " " + inline
	}
	if ansi.StringWidth(inline) <= inner {
		*rows, *styles = append(*rows, inline), append(*styles, nil)
		return
	}
	if lead != "" {
		*rows, *styles = append(*rows, lead), append(*styles, nil)
	}
	for _, b := range buttons {
		*rows, *styles = append(*rows, b), append(*styles, nil)
	}
}

// spacePickerHint is the popup's closing hint: this switch is for this TUI
// only, and the command that changes the default, in inline-code colour.
func (m *model) spacePickerHint(innerWidth int, theme spaceview.Theme) ([]string, []func(string) string) {
	footer := "Switches only this TUI · yoloctl space use changes the default"
	if ansi.StringWidth(footer) > innerWidth {
		footer = strings.ReplaceAll(footer, " · ", "\n")
	}
	if innerWidth >= ansi.StringWidth("yoloctl space use") {
		footer = strings.ReplaceAll(footer, "yoloctl space use", "yoloctl space use")
	}
	footer = ansi.Wordwrap(footer, innerWidth, "")
	footer = strings.ReplaceAll(footer, " ", " ")
	lines := strings.Split(footer, "\n")
	// Track the command's columns before truncating tiny-width words, so its
	// surviving fragments retain inline-code colour without colouring prose.
	hintStyle := spaceview.Style{FG: theme.Dim}
	codeStyle := spaceview.Style{FG: theme.Brand} // same as chat inline code
	styles := make([]func(string) string, len(lines))
	remaining := 0
	for i, line := range lines {
		start := strings.Index(line, "yoloctl")
		if start >= 0 {
			remaining = len("yoloctl space use")
		} else if remaining > 0 {
			start = 0
		}
		var span [2]int
		if start >= 0 && remaining > 0 {
			used := min(remaining, len(strings.TrimRight(line[start:], " ")))
			span = [2]int{ansi.StringWidth(line[:start]), ansi.StringWidth(line[:start+used])}
			remaining = max(remaining-used-1, 0) // wrapping consumes a space
		}
		lines[i] = ansi.Truncate(line, innerWidth, "…")
		styles[i] = func(line string) string {
			if span[0] == span[1] {
				return spaceview.StyleText(line, hintStyle)
			}
			return spaceview.StyleText(ansi.Cut(line, 0, span[0]), hintStyle) +
				spaceview.StyleText(ansi.Cut(line, span[0], span[1]), codeStyle) +
				spaceview.StyleText(ansi.Cut(line, span[1], ansi.StringWidth(line)), hintStyle)
		}
	}
	return lines, styles
}

// noticeFooterLine styles a footer row as a notice of kind.
func (m *model) noticeFooterLine(kind prettylog.Kind) func(string) string {
	style := m.noticeFooter(kind)
	return func(line string) string { return style(line, 0) }
}

// pickerPress acts on the focused button.
func (m *model) pickerPress(focus int) {
	bs := m.pickerButtons()
	if focus < 1 || focus > len(bs) {
		return
	}
	m.pickerClickButton(bs[focus-1])
}

// pickerClickButton acts on a button, or says why it cannot.
func (m *model) pickerClickButton(button string) {
	p := m.spacePicker
	switch button {
	case pickerCancel:
		p.deleting = false
		return
	case pickerDelete:
		if p.deleting {
			m.pickerDelete()
			return
		}
	}
	if why := m.pickerWhy(button); why != "" {
		p.notice = why
		return
	}
	p.notice = ""
	switch button {
	case pickerAssign:
		p.field, p.fieldFor = &palette.Model{}, pickerAssign
	case pickerRename:
		p.target = m.currentRow()
		p.field, p.fieldFor = &palette.Model{}, pickerRename
		p.field.Insert(p.target.name)
	case pickerDelete:
		if m.layoutName == "" {
			p.deleting, p.deleteYes = true, false // forget the unnamed view: asked here
			return
		}
		// A named view is deleted with the switch to the unnamed one, so the
		// switch dialog asks, listing what closing the tabs may end.
		r := m.currentRow()
		m.closeSpacePicker()
		m.openConfirm(&closeConfirm{space: m.ctxSpace, deleteName: r.name, deleteDisk: r.disk, all: m.switchPanes(), listed: asking(m.allPanes())})
	}
}

// pickerFieldKey edits the name being typed; Enter submits it.
func (m *model) pickerFieldKey(k tea.Key, mod tea.KeyMod) {
	p := m.spacePicker
	switch {
	case k.Code == tea.KeyEscape && mod == 0:
		p.field, p.notice = nil, ""
	case k.Code == tea.KeyEnter && mod == 0:
		m.pickerSubmit()
	case k.Code == tea.KeyBackspace:
		p.field.Backspace()
	case k.Code == tea.KeyDelete:
		p.field.Delete()
	case k.Code == tea.KeyLeft && mod == 0:
		p.field.Left()
	case k.Code == tea.KeyRight && mod == 0:
		p.field.Right()
	case k.Code == tea.KeyHome:
		p.field.Home()
	case k.Code == tea.KeyEnd:
		p.field.End()
	case k.Text != "" && mod&(tea.ModCtrl|tea.ModAlt) == 0:
		p.field.Insert(k.Text)
	}
}

// pickerSubmit runs Save as or Rename with the typed name. A refusal keeps
// the field and its text.
func (m *model) pickerSubmit() {
	p := m.spacePicker
	line, _ := p.field.Line()
	name := strings.TrimSpace(line)
	if name == "" {
		p.notice = "type a name"
		return
	}
	if validLayoutName(name) != nil {
		p.notice = "a name uses A–Z, a–z, 0–9, '.', '_' and '-', starts with A–Z, a–z or 0–9, and has at most 63 characters"
		return
	}
	if p.fieldFor == pickerAssign {
		m.saveLayoutAs(name)
		return
	}
	r := p.target // this window's view, as Rename was opened on it
	if r.name == "" {
		p.field = nil
		return
	}
	if m.pickerReplaced(r) {
		return
	}
	switch err := renameNamedLayout(r.space, r.disk, r.name, name); {
	case errors.Is(err, errLayoutExists):
		p.notice = layoutLabel(r.space, name) + " exists: pick another name"
		return
	case err != nil:
		p.notice = "not renamed: " + err.Error()
		return
	}
	if m.isCurrentRow(r) {
		m.renameWindowLayout(name) // this window goes on in the renamed layout
	}
	p.field, p.notice = nil, ""
	p.want = &pickerRow{space: r.space, name: name}
	m.requestSpaceList()
}

// saveLayoutAs saves the layout this window leaves, then publishes its tabs
// under a new name and puts the window on it. A name taken meanwhile, in
// any spelling, is refused and nothing changes.
func (m *model) saveLayoutAs(name string) {
	p := m.spacePicker
	space, disk := m.ctxSpace, m.layoutDisk
	if current, err := spaceDiskID(space); err != nil || current != disk {
		p.notice = "not saved: space " + space + " is not on the disk this window opened"
		return
	}
	m.saveLayout(space) // the layout left is saved first, as a switch does
	previous := m.layoutName
	m.layoutName = name
	l := m.snapshotLayout(space, disk)
	l.Saved = time.Now().UTC().Truncate(time.Second)
	if err := createNamedLayout(l); err != nil {
		m.layoutName = previous
		if errors.Is(err, errLayoutExists) {
			p.notice = layoutLabel(space, name) + " exists: pick another name"
		} else {
			p.notice = "not saved: " + err.Error()
		}
		return
	}
	m.layoutSaved, m.layoutSig = layoutFingerprint(l), m.layoutSignature()
	m.closeSpacePicker()
}

// pickerDelete forgets what is saved for the unnamed view this window is
// on, after its question, on the disk the window opened: a space created
// again on another disk keeps its file. The tabs stay open and become what
// is saved, so only a later change writes the view again.
func (m *model) pickerDelete() {
	p := m.spacePicker
	p.deleting = false
	if m.layoutName != "" {
		return // a named view is deleted through the switch dialog
	}
	space, disk := m.ctxSpace, m.layoutDisk
	if current, err := spaceDiskID(space); err != nil || current != disk {
		p.notice = "not forgotten: space " + space + " is not on the disk this window opened"
		return
	}
	path, err := layoutFilePath(space, disk)
	if err == nil {
		if err = os.Remove(path); errors.Is(err, os.ErrNotExist) {
			err = nil
		} else if err == nil {
			err = atomicfile.SyncDir(filepath.Dir(path))
		}
	}
	if err != nil {
		p.notice = "not forgotten: " + err.Error()
		return
	}
	m.layoutSaved, m.layoutSig = layoutFingerprint(m.snapshotLayout(space, disk)), m.layoutSignature()
	p.notice = ""
	p.want = &pickerRow{space: space}
	m.requestSpaceList()
}

// pickerReplaced checks a row's disk before an action: a space destroyed
// and created again since the list was read keeps its new disk's files,
// and the list is read again.
func (m *model) pickerReplaced(r pickerRow) bool {
	if disk, err := spaceDiskID(r.space); err == nil && disk == r.disk {
		return false
	}
	p := m.spacePicker
	p.field, p.deleting = nil, false
	p.notice = r.space + " was replaced since the list was read"
	m.requestSpaceList()
	return true
}
