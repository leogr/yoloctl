package tui

import (
	"fmt"
	"os"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/config"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/operator"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/termio"
	"github.com/leogr/yoloctl/internal/tui/palette"
	"github.com/leogr/yoloctl/internal/tui/panes"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
	"github.com/leogr/yoloctl/internal/tui/tabs"
	"github.com/leogr/yoloctl/internal/tui/term"
)

var tuiOperatorClient = operator.LoadClient
var listSwitchSpaces = spaceconfig.List

func (m *model) initSpace() error {
	if native := spaceenv.Current(); native != nil {
		m.ctxSpace, m.spaceBound = native.Space, true
		return nil
	}
	client, err := tuiOperatorClient()
	if err != nil {
		return err
	}
	if client != nil {
		m.ctxSpace, m.spaceBound = client.Space, true
		return nil
	}
	space, _, err := config.ResolveSpace("", false)
	if err != nil {
		return err
	}
	m.ctxSpace = space
	return nil
}

// childEnv is a fresh snapshot for one launch. Never change os.Environ: two
// TUIs (or an in-flight command) can have different pinned defaults.
func (m *model) childEnv() []string {
	base := os.Environ()
	env := make([]string, 0, len(base)+2)
	for _, value := range base {
		// An outer window's disk never reaches this one's children.
		if strings.HasPrefix(value, termio.WindowDiskEnv+"=") {
			continue
		}
		if m.standalone || m.ctxSpace == "" || !strings.HasPrefix(value, config.SpaceEnv+"=") {
			env = append(env, value)
		}
	}
	if m.standalone || m.ctxSpace == "" {
		return env
	}
	env = append(env, config.SpaceEnv+"="+m.ctxSpace)
	if m.keepsLayout() && m.layoutDisk != "" {
		// The disk this window entered: a chip's Run is offered only for a
		// source on it, and checked again here when the click arrives.
		env = append(env, termio.WindowDiskEnv+"="+m.layoutDisk)
	}
	return env
}

type spacePicker struct {
	names         []string    // the spaces listed
	rows          []pickerRow // each space's unnamed layout, then its named ones
	row, scroll   int
	loading       bool
	err           string
	request       uint64
	returnPalette bool
	// focus is the list (0) or a button (1 + its index in pickerButtons).
	focus int
	// field is the name being typed for Save as or Rename; nil when closed.
	field    *palette.Model
	fieldFor string // pickerSaveAs or pickerRename
	// deleting is the Delete question; deleteYes focuses its Delete.
	deleting, deleteYes bool
	notice              string // a refusal or error, above the buttons
	// target is the row a Rename or Delete was opened on: the action stays
	// on it while the list moves under the field or the question.
	target        pickerRow
	buttonsHidden bool       // the popup is too narrow for its buttons
	want          *pickerRow // the row to select when the list comes back
}

// pickerRow is one layout in the popup, with the disk it was listed from:
// an action on it checks that disk again first.
type pickerRow struct {
	space, name string // name "" is the space's unnamed layout
	disk        string // "" when the space's disk could not be read
	tabs        int    // saved tabs; 0 shows no count
	unreadable  string // why a named file cannot be read
}

type spaceListMsg struct {
	generation, request uint64
	names               []string
	layouts             map[string]spaceLayouts
	err                 error
}

const switchBusy = "Wait for the command to finish or interrupt it first"

func (m *model) spaceSwitchWhy() string {
	if m.standalone || m.spaceBound {
		return "this client is bound to its current space"
	}
	if m.console != nil && m.console.Busy() {
		return switchBusy
	}
	return ""
}

// beginPopup and restorePopupFocus are shared by the space picker and notice
// history: explicit opening replaces sibling popups; closing restores its caller.
func (m *model) beginPopup() (bool, bool) {
	if m.browserDialog != nil || m.confirm != nil {
		return false, false
	}
	m.closeSpacePicker()
	m.closeToast()
	m.disarmPrefix()
	m.picker, m.notice = nil, nil
	return m.focusPalette, true
}
func (m *model) restorePopupFocus(palette bool) { m.focusPalette = palette }

func (m *model) openSpacePicker() {
	if m.browserDialog != nil || m.confirm != nil {
		return
	}
	if why := m.spaceSwitchWhy(); why != "" {
		m.paneNotice(why)
		return
	}
	returnPalette, ok := m.beginPopup()
	if !ok {
		return
	}
	m.spacePicker = &spacePicker{returnPalette: returnPalette}
	m.requestSpaceList()
}

// requestSpaceList lists the spaces and their layouts again, off the
// screen's goroutine; a later request replaces an earlier one.
func (m *model) requestSpaceList() {
	p := m.spacePicker
	m.spaceListRequest++
	p.request, p.loading = m.spaceListRequest, true
	request, generation := p.request, m.spaceGeneration
	if m.program != nil {
		// Capture all model state and the inventory functions before the goroutine.
		program, list, diskOf := m.program, listSwitchSpaces, spaceDiskID
		go func() {
			names, err := list()
			var layouts map[string]spaceLayouts
			if err == nil {
				layouts = listSpaceLayouts(names, diskOf)
			}
			program.Send(spaceListMsg{generation: generation, request: request, names: names, layouts: layouts, err: err})
		}()
	}
}

func (m *model) receiveSpaceList(msg spaceListMsg) {
	p := m.spacePicker
	if p == nil || msg.generation != m.spaceGeneration || msg.request != p.request {
		return
	}
	p.loading = false
	if msg.err != nil {
		p.err = msg.err.Error()
		return
	}
	for _, name := range msg.names {
		if err := layout.ValidateExistingSpaceName(name); err != nil {
			p.err = err.Error()
			return
		}
	}
	p.err = ""
	p.names = slices.Clone(msg.names)
	slices.Sort(p.names)
	p.names = slices.Compact(p.names)
	p.rows = m.pickerRows(p.names, msg.layouts)
	want := p.want
	p.want = nil
	p.row = 0
	for i, r := range p.rows {
		if want != nil && r.space == want.space && layoutKey(r.name) == layoutKey(want.name) || want == nil && m.isCurrentRow(r) {
			p.row = i
			break
		}
	}
	if !m.pickerEnabled(p.focus) {
		p.focus = 0
	}
}

func (m *model) closeSpacePicker() {
	if p := m.spacePicker; p != nil {
		m.restorePopupFocus(p.returnPalette)
		m.spacePicker = nil
	}
}

// moveRow moves the list's highlight by step. A reason shown for the row
// left behind goes with it; a refusal of the name being typed belongs to
// the open field and stays. Focus is the caller's: the keys give it to the
// list, the wheel leaves it where it is.
func (p *spacePicker) moveRow(step int) {
	row := min(max(p.row+step, 0), max(len(p.rows)-1, 0))
	if row != p.row && p.field == nil {
		p.notice = ""
	}
	p.row = row
}

// selectedRow is the row under the list's highlight, if the list is shown.
func (p *spacePicker) selectedRow() (pickerRow, bool) {
	if p == nil || p.loading || p.err != "" || p.row < 0 || p.row >= len(p.rows) {
		return pickerRow{}, false
	}
	return p.rows[p.row], true
}

func (m *model) chooseSpace() {
	r, ok := m.spacePicker.selectedRow()
	if !ok {
		return
	}
	m.closeSpacePicker()
	if m.isCurrentRow(r) {
		return
	}
	if why := m.spaceSwitchWhy(); why != "" {
		m.paneNotice(why)
		return
	}
	m.openConfirm(&closeConfirm{space: r.space, layoutName: r.name, layoutDisk: r.disk, all: m.switchPanes(), listed: asking(m.allPanes())})
}

func (m *model) spacePickerKey(k tea.Key) {
	p := m.spacePicker
	mod := k.Mod &^ (tea.ModCapsLock | tea.ModNumLock)
	if p.field != nil {
		m.pickerFieldKey(k, mod)
		return
	}
	if p.deleting {
		switch {
		case k.IsRepeat:
		case k.Code == tea.KeyEscape && mod == 0:
			p.deleting = false
		case k.Code == tea.KeyLeft || k.Code == tea.KeyRight || k.Code == tea.KeyTab:
			p.deleteYes = !p.deleteYes
		case k.Code == tea.KeyEnter && mod == 0:
			if p.deleteYes {
				m.pickerDelete()
			} else {
				p.deleting = false
			}
		}
		return
	}
	switch {
	case k.Code == tea.KeyUp && mod == 0:
		p.moveRow(-1)
		p.focus = 0
	case k.Code == tea.KeyDown && mod == 0:
		p.moveRow(1)
		p.focus = 0
	case k.IsRepeat:
	case k.Code == tea.KeyEscape && mod == 0:
		m.closeSpacePicker()
	case k.Code == tea.KeyTab && mod == 0:
		m.pickerMoveFocus(1, true)
	case k.Code == tea.KeyTab && mod == tea.ModShift:
		m.pickerMoveFocus(-1, true)
	case (k.Code == tea.KeyRight || k.Code == tea.KeyLeft) && mod == 0 && p.focus > 0:
		step := 1
		if k.Code == tea.KeyLeft {
			step = -1
		}
		m.pickerMoveFocus(step, false)
	case k.Code == tea.KeyEnter && mod == 0:
		if p.focus == 0 {
			m.chooseSpace()
		} else {
			m.pickerPress(p.focus)
		}
	}
}

func (m *model) spacePickerOverlay() *overlay {
	p := m.spacePicker
	if p == nil {
		return nil
	}
	theme := spaceview.NewTheme(!m.bgDetected || m.bgIsDark, m.background, nil)
	frame := popup{Title: "Switch space"}
	labels := make([]string, len(p.rows))
	counts := make([]string, len(p.rows))
	want, countWidth := 40, 0
	for i, r := range p.rows {
		labels[i] = layoutLabel(r.space, r.name)
		switch {
		case m.isCurrentRow(r):
			labels[i] += " · current"
		case r.unreadable != "":
			labels[i] += " · cannot be read"
		}
		tabs := r.tabs
		if m.isCurrentRow(r) {
			tabs = len(m.snapshotLayout(m.ctxSpace, m.layoutDisk).Tabs) // what this window would save now
		}
		if tabs > 0 && r.unreadable == "" {
			counts[i] = counted(tabs, "tab")
		}
		countWidth = max(countWidth, ansi.StringWidth(counts[i]))
	}
	for i := range labels {
		gap := 0
		if countWidth > 0 {
			gap = 2 + countWidth
		}
		want = max(want, ansi.StringWidth(labels[i])+gap)
	}
	var placeholder string
	switch {
	case p.loading:
		placeholder = "Loading spaces…"
	case p.err != "":
		placeholder = "Cannot list spaces: " + p.err
	case len(p.rows) == 0:
		placeholder = "No spaces found"
	}
	// The dropdown is anchored just below the top-right chip, independent of
	// which pane has focus. Leave the palette/tab strip geometry unchanged.
	w := min(want+4, max(m.width, 1))
	innerWidth := w
	if w >= 5 {
		innerWidth -= 4
	}
	rows, styles := m.pickerFooter(innerWidth, theme)
	frame.Footer = strings.Join(rows, "\n")
	frame.FooterStyle = func(line string, row int) string {
		if row < len(styles) && styles[row] != nil {
			return styles[row](line)
		}
		return line
	}
	frame.Buttons, frame.Selected, frame.Disabled = m.pickerFrameButtons()
	if !p.deleting {
		frame.ButtonsLead = viewWord
	}
	body := len(labels)
	if placeholder != "" {
		body = 1
	}
	h := min(frame.rowsFor(w, body), max(m.height-1, 1))
	inner, _, shown := frame.layout(w, h)
	if placeholder != "" {
		p.scroll = 0
		frame.Lines = []string{ansi.Truncate(placeholder, inner, "…")}
	} else {
		p.scroll = max(min(p.scroll, max(len(labels)-shown, 0)), 0)
		if shown > 0 {
			p.scroll = max(min(p.scroll, p.row), p.row-shown+1)
			p.scroll = max(min(p.scroll, len(labels)-shown), 0)
			frame.Highlight = p.row - p.scroll + 1
		}
		end := min(p.scroll+shown, len(labels))
		for i := p.scroll; i < end; i++ {
			frame.Lines = append(frame.Lines, pickerLine(labels[i], counts[i], inner))
		}
		nameStyle := spaceview.Style{FG: theme.Label}
		countStyle := spaceview.Style{FG: theme.Dim}
		scroll := p.scroll
		frame.BodyStyle = func(line string, row int) string {
			i := scroll + row
			if i >= len(p.rows) {
				return line
			}
			if c := counts[i]; c != "" && strings.HasSuffix(line, c) {
				line = strings.TrimSuffix(line, c) + spaceview.StyleText(c, countStyle)
			}
			if r := p.rows[i]; r.name != "" {
				part := "(" + r.name + ")"
				if j := strings.Index(line, part); j >= 0 {
					line = line[:j] + spaceview.StyleText(part, nameStyle) + line[j+len(part):]
				}
			}
			return line
		}
	}
	x, y := m.headerPopupOrigin(w)
	return &overlay{x: x, y: y - m.tabTop(), w: w, h: h, frame: frame, scroll: p.scroll}
}

// pickerLine is a row's label with its count at the right edge; a label
// too long for both keeps its text and loses the count.
func pickerLine(label, count string, inner int) string {
	if count == "" || ansi.StringWidth(label)+2+ansi.StringWidth(count) > inner {
		return ansi.Truncate(label, inner, "…")
	}
	return label + strings.Repeat(" ", inner-ansi.StringWidth(label)-ansi.StringWidth(count)) + count
}

func (m *model) spacePickerClick(mo tea.Mouse) {
	o := m.spacePickerOverlay()
	x, y := m.overlayPoint(o, mo)
	if mo.Button != tea.MouseLeft {
		return
	}
	if x < 0 || x >= o.w || y < 0 || y >= o.h {
		m.closeSpacePicker()
		return
	}
	p := m.spacePicker
	if y == 0 && x == spaceview.DialogCloseColumn(o.w) {
		m.closeSpacePicker() // the header's ✕
		return
	}
	_, top, rows := o.frame.layout(o.w, o.h)
	if p.field == nil && !p.deleting && y >= top && y < top+rows {
		if row := p.scroll + y - top; row >= 0 && row < len(p.rows) && !p.loading && p.err == "" {
			p.row, p.focus = row, 0
			m.chooseSpace()
			return
		}
	}
	// A press on a drawn button acts. A button is where the popup put its
	// label in the footer row it was given: painting keeps every cell in
	// place (a focus mark takes the label's leading cell), so the press is
	// found by position, never by the drawn text. A sentence holding a
	// button's words is no button row, and anywhere else does nothing.
	if y < top+rows {
		return
	}
	lines := m.renderPopup(o.frame, o.w, o.h)
	footer := strings.Split(o.frame.Footer, "\n")
	inset, bottom := 0, 0
	if o.w >= 5 && o.h >= 3 { // framed, as render decides
		inset, bottom = 2, 1
	}
	shown := min(len(footer), max(len(lines)-bottom-top, 0))
	fy := y - (len(lines) - bottom - shown)
	if fy < 0 || fy >= shown || !o.frame.buttonRow(footer[fy]) {
		return
	}
	row := footer[fy]
	for _, b := range o.frame.Buttons {
		if i := strings.Index(row, b); i >= 0 {
			if bx := inset + ansi.StringWidth(row[:i]); x >= bx && x < bx+ansi.StringWidth(b) {
				m.pickerClickButton(b)
				return
			}
		}
	}
}

// A confirmation binds every pane's identity AND its session. Even safe views
// newly opened/replaced while the dialog is up must be reviewed before closure.
type switchPane struct {
	tab     *tabs.Tab
	pane    *panes.Pane
	session *term.Session
}

func (m *model) switchPanes() []switchPane {
	var out []switchPane
	for _, t := range m.tabs.Tabs {
		for _, p := range t.Layout.Panes() {
			out = append(out, switchPane{t, p, p.Session})
		}
	}
	return out
}
func (m *model) allPanes() []*panes.Pane {
	var out []*panes.Pane
	for _, t := range m.tabs.Tabs {
		out = append(out, t.Layout.Panes()...)
	}
	return out
}

func (m *model) acceptSpaceSwitch() {
	c := m.confirm
	if why := m.spaceSwitchWhy(); why != "" {
		c.close = false
		m.paneNotice(why)
		return
	}
	now := m.switchPanes()
	if !slices.Equal(now, c.all) {
		c.all, c.listed, c.close, c.scroll = now, asking(m.allPanes()), false, 0
		m.paneNotice("the tabs or panes changed: review the list again")
		return
	}
	if c.deleteName != "" {
		m.acceptDeleteAndSwitch(c)
		return
	}
	if c.layoutName != "" {
		// A named row names a file of the disk it was listed from: a space
		// replaced since then keeps these tabs and the new disk's files.
		if disk, err := spaceDiskID(c.space); err != nil || disk != c.layoutDisk {
			m.cancelConfirm()
			m.openSpacePicker()
			if p := m.spacePicker; p != nil {
				p.notice = c.space + " was replaced since the list was read"
			}
			return
		}
	}
	target, name, disk, created := c.space, c.layoutName, c.layoutDisk, c.created
	m.cancelConfirm()
	m.saveLayout(m.ctxSpace) // before the tabs close: closing them is no layout change
	for _, t := range slices.Clone(m.tabs.Tabs) {
		m.detachTab(t)
	}
	m.switchTo(target, name, disk, false)
	if created {
		m.welcome.saveDefault = target
	}
}

// acceptDeleteAndSwitch deletes this window's named layout, then switches
// the window to the space's unnamed one; the deleted layout is not saved on
// the way out. A space replaced since the dialog opened, or a delete that
// fails, keeps the tabs.
func (m *model) acceptDeleteAndSwitch(c *closeConfirm) {
	if disk, err := spaceDiskID(c.space); err != nil || disk != c.deleteDisk {
		m.cancelConfirm()
		m.paneNotice(c.space + " was replaced since the " + viewNoun() + " was opened: nothing was deleted")
		return
	}
	if err := removeNamedLayout(c.space, c.deleteDisk, c.deleteName); err != nil {
		m.cancelConfirm()
		m.paneNotice(viewNoun() + " not deleted: " + err.Error())
		return
	}
	m.cancelConfirm()
	for _, t := range slices.Clone(m.tabs.Tabs) {
		m.detachTab(t)
	}
	m.switchTo(c.space, "", "", false)
}

// switchSpace moves this TUI, its tabs already closed, to target's
// unnamed layout.
func (m *model) switchSpace(target string, follow bool) { m.switchTo(target, "", "", follow) }

// switchTo moves this TUI, its tabs already closed, to a layout of target:
// its unnamed one (name ""), or a named one read from disk. The menu's
// accepted dialog and a followed create share this one reset list. A follow
// keeps what the user is doing at the palette when the create ends: its
// draft (and a new-tab draft), an armed prefix, focus and the console view.
func (m *model) switchTo(target, name, disk string, follow bool) {
	m.spaceGeneration++
	m.cancelReopenCheck()
	m.reopenStart = nil
	m.spaceListRequest++
	m.ctxSpace = target
	m.created = nil
	m.closeSpacePicker()
	m.clearSuggestions() // completions ran in the old space
	m.picker, m.acting, m.notice = nil, nil, nil
	m.resizeTab, m.placeholderFocus = nil, nil
	m.cancelChrome()
	m.clearTabSelection()
	m.keyOwners = nil
	m.attachPrefix = nil
	m.selectionPointer = nil
	if follow {
		m.restoreLayoutAt(target, name, disk)
		return
	}
	m.prefix, m.newTab = nil, nil
	m.pal.Restore(palette.Draft{}) // history belongs to the palette, not the draft
	m.resetConsoleView()
	m.focusPalette = true
	m.restoreLayoutAt(target, name, disk)
}

func (m *model) switchSummary() []string {
	c := m.confirm
	reviewedTabs := map[*tabs.Tab]struct{}{}
	for _, item := range c.all {
		reviewedTabs[item.tab] = struct{}{}
	}
	if c.deleteName != "" {
		// Nothing is kept for the view being deleted.
		lines := []string{"The saved arrangement of " + layoutLabel(c.space, c.deleteName) + " is removed; this window then shows " + c.space + "'s " + viewNoun() + "."}
		if len(c.all) > 0 {
			lines = append(lines, "Chat drafts are lost. Established managed sessions keep running; other remote outcomes may be unknown.")
		}
		return lines
	}
	if len(c.all) == 0 {
		return nil // nothing to close: the title asks only to switch
	}
	if m.keepsLayout() {
		// What the saved layout keeps, from the same rule as the save.
		keptTabs, keptPanes := 0, 0
		var notKept []string
		for _, t := range m.tabs.Tabs {
			n := 0
			for _, p := range t.Layout.Panes() {
				if _, ok := savedOpener(p, m.ctxSpace); ok {
					n++
				} else if !p.Empty() {
					notKept = append(notKept, strings.TrimPrefix(p.Command, "yoloctl "))
				}
			}
			if n > 0 {
				keptTabs++
				keptPanes += n
			}
		}
		back := "switching back shows them closed, ready to reopen."
		if m.layoutMode() == config.LayoutReopenAll {
			back = "switching back reopens them (layout_restore: reopen_all); an attach can start a stopped box or its agent."
		}
		lines := []string{fmt.Sprintf("%s / %s are kept for %s; %s", counted(keptTabs, "tab"), counted(keptPanes, "pane"), layoutLabel(m.ctxSpace, m.layoutName), back)}
		if keptPanes == 0 {
			lines = []string{"Nothing here is kept: no pane can be reopened by its button."}
		}
		if len(notKept) > 0 {
			lines = append(lines, "Not kept: "+strings.Join(notKept, ", ")+".")
		}
		return append(lines, "Chat drafts are lost. Established managed sessions keep running; other remote outcomes may be unknown.")
	}
	return []string{fmt.Sprintf("Close %s / %s. Chat drafts and local view state are lost.", counted(len(reviewedTabs), "tab"), counted(len(c.all), "pane")), "Established managed sessions keep running; other remote outcomes may be unknown."}
}

// counted is "1 tab" or "n tabs".
func counted(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

func (m *model) applySpacePicker(lines []string) {
	if m.spacePicker == nil {
		return
	}
	o := m.spacePickerOverlay()
	for i, row := range m.renderPopup(o.frame, o.w, o.h) {
		if y := m.tabTop() + o.y + i; y >= 0 && y < len(lines) {
			lines[y] = spliceRow(lines[y], row, o.x, o.w, m.width)
		}
	}
}
