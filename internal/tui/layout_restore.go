package tui

import (
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/config"
	"github.com/leogr/yoloctl/internal/strictyaml"
	"github.com/leogr/yoloctl/internal/termio"
	"github.com/leogr/yoloctl/internal/timefmt"
	"github.com/leogr/yoloctl/internal/tui/panes"
	"github.com/leogr/yoloctl/internal/tui/tabs"
	"github.com/leogr/yoloctl/internal/tui/term"
	"github.com/leogr/yoloctl/pkg/prettylog"
)

// The host TUI keeps each space's tabs and splits (layout_restore in
// tui.yaml). A saved pane comes back closed, with the button it would offer
// once it ends, and nothing runs until that button (or Reopen all) is used;
// with reopen_all every eligible pane reopens on arrival. Saves happen
// about a second after a layout change (except with save_on_switch_or_quit),
// before the tabs close on a space switch and on quit, never on teardown.

// layoutSaveDelay groups the changes of one gesture into one save.
const layoutSaveDelay = time.Second

type layoutSaveMsg struct{ generation uint64 }

// keepsLayout reports a TUI that saves and restores layouts: the host's,
// never an in-box, operator or standalone attach view.
func (m *model) keepsLayout() bool { return !m.standalone && !m.spaceBound && m.ctxSpace != "" }

func (m *model) layoutMode() string { return m.cfg.LayoutRestoreMode() }

// snapshotLayout is the current tabs as the saved layout this window is
// on in space.
func (m *model) snapshotLayout(space, diskID string) savedLayout {
	l := savedLayout{Version: layoutFileVersion, Space: space, Name: m.layoutName, DiskID: diskID}
	for i, t := range m.tabs.Tabs {
		root := savedNodeOf(t.Layout.Shape(), t.Layout.Focus(), space)
		if root == nil {
			continue
		}
		if i == m.tabs.Active {
			l.Shown = len(l.Tabs)
		}
		l.Tabs = append(l.Tabs, savedTab{Root: root})
	}
	return l
}

// savedNodeOf keeps the panes whose button would reopen them; a split that
// loses a half closes as if that pane were closed.
func savedNodeOf(s *panes.Shape, focus *panes.Pane, space string) *savedNode {
	if s == nil {
		return nil
	}
	if s.Pane != nil {
		open, ok := savedOpener(s.Pane, space)
		if !ok {
			return nil
		}
		return &savedNode{Open: open, View: savedViewOf(openerViewKey(open)), Focus: s.Pane == focus}
	}
	a, b := savedNodeOf(s.A, focus, space), savedNodeOf(s.B, focus, space)
	switch {
	case a == nil:
		return b
	case b == nil:
		return a
	}
	split := "top-bottom"
	if s.Vertical {
		split = "left-right"
	}
	return &savedNode{Split: split, Ratio: s.Ratio, A: a, B: b}
}

// layoutFingerprint is what a save would write, without its time: the
// file's own encoding, so every ratio, focus and opener counts.
func layoutFingerprint(l savedLayout) string {
	l.Saved = time.Time{}
	raw, err := strictyaml.Marshal(l)
	if err != nil {
		return ""
	}
	return string(raw)
}

// layoutSignature changes whenever something a save keeps may have
// changed: a tab, its layout generation or its focus, or the shown tab.
// It is cheap, so output wakes compare it before anything else.
func (m *model) layoutSignature() string {
	var buf [256]byte
	b := buf[:0]
	for _, t := range m.tabs.Tabs {
		focus := uint64(0)
		if f := t.Layout.Focus(); f != nil {
			focus = f.ID
		}
		b = strconv.AppendUint(b, t.ID, 10)
		b = append(b, ':')
		b = strconv.AppendInt(b, int64(t.Layout.Generation()), 10)
		b = append(b, ':')
		b = strconv.AppendUint(b, focus, 10)
		b = append(b, ';')
		// A pane's opener can change after it starts (Follow learns its full
		// path, a box start publishes its Re-attach target): its argv and
		// published target are hashed in memory, with no parsing.
		for _, p := range t.Layout.Panes() {
			b = strconv.AppendUint(b, p.ID, 10)
			b = append(b, '=')
			b = strconv.AppendUint(b, openerHash(p), 16)
			b = append(b, ';')
		}
	}
	b = append(b, '|')
	b = strconv.AppendInt(b, int64(m.tabs.Active), 10)
	return string(b)
}

// openerHash changes when what decides a pane's opener changes: its argv,
// or the Re-attach target its session published. FNV-1a, without
// allocating.
func openerHash(p *panes.Pane) uint64 {
	h := uint64(14695981039346656037)
	add := func(s string) {
		for i := 0; i < len(s); i++ {
			h ^= uint64(s[i])
			h *= 1099511628211
		}
		h ^= 0xff
		h *= 1099511628211
	}
	for _, a := range p.Args {
		add(a)
	}
	if p.Session != nil {
		if r, ok := p.Session.ResumeTarget(); ok {
			add(r.Space)
			add(r.Box)
		}
	}
	return h
}

// saveLayout writes the window's space's layout now, unless it is the one
// already saved. It writes only for the disk this window entered: a space
// destroyed and created again meanwhile keeps its own file. A failure keeps
// the previous file and says so.
func (m *model) saveLayout(space string) {
	if !m.keepsLayout() || space == "" || space != m.ctxSpace || !m.layoutRestored {
		return
	}
	if m.layoutDisk == "" {
		// The space did not exist when the window entered it (or had no
		// bootstrap): it binds once the space exists, and only after a real
		// layout edit, so it never publishes the layout it started with
		// over another window's save.
		if layoutFingerprint(m.snapshotLayout(space, "")) == m.layoutUnbound {
			return
		}
		disk, err := spaceDiskID(space)
		if err != nil {
			return
		}
		m.layoutDisk = disk
	}
	l := m.snapshotLayout(space, m.layoutDisk)
	fp := layoutFingerprint(l)
	if fp == m.layoutSaved {
		return
	}
	if disk, err := spaceDiskID(space); err != nil || disk != m.layoutDisk {
		m.postNotice(prettylog.KindWarn, viewNoun()+" not saved: space "+space+" is not on the disk this window opened")
		return
	}
	l.Saved = time.Now().UTC().Truncate(time.Second)
	if err := writeLayoutFile(l); err != nil {
		m.postNotice(prettylog.KindWarn, viewNoun()+" not saved: "+err.Error())
		return
	}
	m.layoutSaved = fp
}

// syncLayoutSave schedules an autosave after a layout change, once the
// window's layout was restored (or found absent).
func (m *model) syncLayoutSave() tea.Cmd {
	if !m.keepsLayout() || !m.layoutRestored || m.layoutMode() == config.LayoutSaveOnSwitchOrQuit || m.layoutSaveDue {
		return nil
	}
	sig := m.layoutSignature()
	if sig == m.layoutSig {
		return nil
	}
	m.layoutSig = sig
	if layoutFingerprint(m.snapshotLayout(m.ctxSpace, m.layoutDisk)) == m.layoutSaved {
		return nil // unchanged; for an unbound window, not edited yet
	}
	m.layoutSaveDue = true
	generation := m.spaceGeneration
	return tea.Tick(layoutSaveDelay, func(time.Time) tea.Msg { return layoutSaveMsg{generation} })
}

// layoutSpaceCreated reconsiders an unbound window's layout once its own
// space was created from its palette: an edit made before the create is
// scheduled again, and an untouched window still writes nothing.
func (m *model) layoutSpaceCreated() {
	if m.layoutDisk == "" {
		m.layoutSig = ""
	}
}

// layoutSaveTick saves, unless the space changed since it was scheduled.
func (m *model) layoutSaveTick(msg layoutSaveMsg) {
	m.layoutSaveDue = false
	if msg.generation == m.spaceGeneration {
		m.saveLayout(m.ctxSpace)
	}
}

// syncLayoutRestore restores the start's space once, when the window size
// is known.
func (m *model) syncLayoutRestore() {
	if m.layoutRestored || m.width <= 0 || m.height <= 0 {
		return
	}
	m.layoutRestored = true
	m.restoreLayout(m.ctxSpace)
}

// restoreLayout brings back space's unnamed layout.
func (m *model) restoreLayout(space string) { m.restoreLayoutAt(space, "", "") }

// restoreLayoutAt brings back a saved layout into an empty strip: closed
// panes with their buttons, or, with reopen_all, reopened. Lines that
// today's button would not run are dropped with a notice. A named layout
// is read from the disk its row was listed from (disk), so a space
// replaced meanwhile never has its new disk's layout read or written by
// this window; the unnamed layout reads the space's disk now ("").
func (m *model) restoreLayoutAt(space, name, disk string) {
	m.layoutSaved, m.layoutDisk, m.layoutSig = "", "", ""
	m.layoutName = name
	if !m.keepsLayout() || len(m.tabs.Tabs) > 0 {
		return
	}
	if disk == "" {
		d, err := spaceDiskID(space)
		if err != nil {
			// No host bootstrap yet: the window binds at its first real
			// edit. Until then nothing is scheduled.
			m.layoutUnbound = layoutFingerprint(m.snapshotLayout(space, ""))
			m.layoutSaved, m.layoutSig = m.layoutUnbound, m.layoutSignature()
			return
		}
		disk = d
	}
	// The window is bound to the disk it entered. The empty strip is what
	// is saved until a real edit, so an unreadable file stays as it is.
	m.layoutDisk = disk
	m.layoutSaved = layoutFingerprint(m.snapshotLayout(space, disk))
	m.layoutSig = m.layoutSignature()
	var l *savedLayout
	var err error
	if name == "" {
		l, err = readLayoutFile(space, disk)
	} else {
		l, err = readNamedLayout(space, disk, name)
	}
	if err != nil {
		m.postNotice(prettylog.KindWarn, "saved "+viewNoun()+" not read (kept as it is until you change the "+viewNoun()+"): "+err.Error())
		return
	}
	if l == nil {
		return
	}
	dropped, shown := 0, 0
	for i, st := range l.Tabs {
		var focus *panes.Pane
		shape := m.keptShape(st.Root, space, l.Saved, &dropped, &focus)
		if shape == nil {
			continue
		}
		lay, ok := panes.FromShape(shape, focus)
		if !ok {
			continue
		}
		t := &tabs.Tab{Layout: lay}
		m.tabs.Add(t)
		m.layoutTab(t)
		if i == l.Shown {
			shown = len(m.tabs.Tabs) - 1
		}
	}
	if len(m.tabs.Tabs) > 0 {
		m.tabs.Select(shown)
		m.focusPalette = false
	}
	if dropped > 0 {
		m.postNotice(prettylog.KindWarn, counted(dropped, "saved pane")+" not restored: its command is not one a button reopens here")
	}
	m.layoutSaved = layoutFingerprint(m.snapshotLayout(space, disk))
	m.layoutSig = m.layoutSignature()
	if m.layoutMode() == config.LayoutReopenAll {
		m.reopenAll(true)
	}
}

func (m *model) keptShape(n *savedNode, space string, saved time.Time, dropped *int, focus **panes.Pane) *panes.Shape {
	if n == nil {
		return nil
	}
	if n.Open != nil || n.View != nil {
		if n.A != nil || n.B != nil || checkOpener(n.Open, n.View, space) != nil {
			*dropped++
			return nil
		}
		p := m.keptPane(n.Open, saved)
		if p == nil {
			return nil
		}
		if n.Focus {
			*focus = p
		}
		return &panes.Shape{Pane: p}
	}
	a, b := m.keptShape(n.A, space, saved, dropped, focus), m.keptShape(n.B, space, saved, dropped, focus)
	switch {
	case a == nil:
		return b
	case b == nil:
		return a
	}
	return &panes.Shape{Vertical: n.Split == "left-right", Ratio: n.Ratio, A: a, B: b}
}

// keptPane is a closed pane for a saved opener: today's ended pane, with
// its button, running nothing.
func (m *model) keptPane(open []string, saved time.Time) *panes.Pane {
	lines := []string{"\x1b[1myoloctl " + strings.Join(open, " ") + "\x1b[0m", "closed (kept from " + timefmt.Clock(saved.Local(), clock(), "15:04") + ")"}
	if box := openerBox(open); box != "" {
		lines = append(lines, "reopens box "+box+" by name")
	}
	s, err := term.Kept(term.KeptOptions{Rows: max(m.viewRows(), 1), Cols: max(m.width, 20), ScrollbackLines: m.cfg.ScrollbackLines,
		Lines: lines, Status: "\x1b[38;5;243mnothing runs until you reopen it\x1b[0m", Hint: m.reattachHint(open)})
	if err != nil {
		return nil
	}
	m.lastPaneID++
	return &panes.Pane{ID: m.lastPaneID, Session: s, Command: "yoloctl " + strings.Join(open, " "), Args: slices.Clone(open), Exited: true}
}

// openerBox is the box a saved attach, followed box logs or box exec
// reopens, by name.
func openerBox(open []string) string {
	if _, box, ok := reattachArgs(open); ok {
		return box
	}
	if len(open) >= 3 && open[0] == "box" && (open[1] == "logs" || open[1] == "exec") {
		for i := 2; i < len(open); i++ {
			switch a := open[i]; {
			case a == "--":
				return ""
			case a == "--space":
				i++
			case !strings.HasPrefix(a, "-"):
				return a
			}
		}
	}
	return ""
}

// keptPanes are the closed panes a restore left, with their tabs.
func (m *model) keptPanes() (out []struct {
	tab  *tabs.Tab
	pane *panes.Pane
}) {
	for _, t := range m.tabs.Tabs {
		for _, p := range t.Layout.Panes() {
			if p.Exited && p.Session != nil && p.Session.Kept() {
				out = append(out, struct {
					tab  *tabs.Tab
					pane *panes.Pane
				}{t, p})
			}
		}
	}
	return out
}

// reopenAllButton ends the tab strip while a restore left closed panes:
// it reopens them all, each in its place.
const reopenAllButton = " Reopen all "

func (m *model) reopenAllShown() bool { return m.keepsLayout() && len(m.keptPanes()) > 0 }

// reopenAllLabel is the strip's Reopen all button at this width, shorter in
// a narrow window so it stays reachable at every size; "" when hidden.
func (m *model) reopenAllLabel() string {
	switch {
	case !m.reopenAllShown():
		return ""
	case m.width >= 12:
		return reopenAllButton
	}
	return "↻"
}

// reopenAll reopens every closed pane a restore left, each in its place,
// keeping the shown tab and each split's focus.
func (m *model) reopenAll(fromLayout bool) {
	shown := uint64(0)
	if t := m.tabs.Current(); t != nil {
		shown = t.ID
	}
	focus := map[*tabs.Tab]uint64{}
	for _, t := range m.tabs.Tabs {
		if f := t.Layout.Focus(); f != nil {
			focus[t] = f.ID
		}
	}
	for _, k := range m.keptPanes() {
		if m.reattachable(k.tab, k.pane) {
			action, _ := viewActionForPane(k.pane)
			var launchFlags []string
			if fromLayout && len(action.args) > 0 && action.args[0] == "chat" {
				launchFlags = []string{"--" + termio.PassiveChatRestoreFlag}
			}
			m.openView(action.args, k.tab, k.pane, launchFlags...)
		}
	}
	for i, t := range m.tabs.Tabs {
		for _, p := range t.Layout.Panes() {
			if p.ID == focus[t] && p.ID != 0 {
				t.Layout.SetFocus(p)
			}
		}
		if t.ID == shown {
			m.tabs.Select(i)
		}
	}
}
