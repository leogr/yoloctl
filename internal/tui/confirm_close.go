package tui

import (
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/tui/panes"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
	"github.com/leogr/yoloctl/internal/tui/tabs"
	"github.com/leogr/yoloctl/pkg/prettylog"
)

// Closing a pane or tab ends its local client. Ask only when closing may end
// something the person could lose: an established holder-backed view (box
// attach, root attach, or a lifecycle command once its managed-view handshake
// is established) keeps its session running, read-only views (`space view`,
// `follow`, followed logs, `audit`) lose nothing, and `chat` keeps its
// existing instant-close behavior (its composer can still hold an unsent
// draft). Every other live command's view may end work or unsaved input, so
// closing it asks first.

// closeEffect is what closing a running pane may end, or "" when closing it
// is instant. It reads the pane's launch argv and its managed-view
// provenance, never its title; a live route not named here asks by default.
func closeEffect(p *panes.Pane) string {
	if p.Session == nil || p.Exited || p.Session.HolderView() {
		return ""
	}
	args := strings.Fields(strings.TrimPrefix(p.Command, "yoloctl "))
	if len(args) == 0 {
		return unknownOutcome
	}
	switch {
	case isSpaceView(args),
		isChatView(args),
		args[0] == "follow" && !hasHelp(args[1:]),
		followedLog(args),
		args[0] == "audit" && auditOpensLiveSurface(args[1:]):
		return ""
	case len(args) > 1 && (args[0] == "box" && args[1] == "edit" || args[0] == "account" && args[1] == "edit"),
		len(args) > 1 && (args[0] == "space" || args[0] == "sp") && args[1] == "edit",
		(args[0] == "agent" || args[0] == "feature" || args[0] == "capability") && catalogOpensLiveSurface(args[1:]):
		return "unsaved changes are lost"
	case len(args) > 1 && args[0] == "box" && args[1] == "use",
		len(args) > 1 && args[0] == "account" && args[1] == "secret":
		return "the input ends"
	}
	return unknownOutcome
}

const unknownOutcome = "its client ends; the remote side's outcome is unknown"

// asking lists the running panes whose close asks, in tree order.
func asking(ps []*panes.Pane) []*panes.Pane {
	var out []*panes.Pane
	for _, p := range ps {
		if closeEffect(p) != "" {
			out = append(out, p)
		}
	}
	return out
}

// closeConfirm is the open popup for closing panes, switching spaces, or
// starting a stopped space to reopen its saved panes.
type closeConfirm struct {
	reopen        *reopenAllTarget // starting the current space before reopening its saved panes
	space         string           // nonempty: close all tabs and change this TUI default
	layoutName    string           // the switch's named layout of space; "" is its unnamed one
	layoutDisk    string           // the disk the named layout's row was listed from
	deleteName    string           // nonempty: delete this window's named layout, then switch to the unnamed one
	deleteDisk    string           // the disk of the layout to delete
	created       bool             // the switch follows this TUI's own create of space
	all           []switchPane
	tab           *tabs.Tab
	pane          *panes.Pane // nil when the whole tab closes
	current       *tabs.Tab   // the tab shown when it opened
	listed        []*panes.Pane
	exited        map[*panes.Pane]bool
	close         bool // Close is highlighted (Keep is the default)
	scroll        int
	notice        string    // a refusal, shown above the buttons
	noticeUntil   time.Time // at least noticeTime
	x, y          int       // where it was last placed: its notice stays there
	returnPalette bool
	clearPalette  bool // a pane close from the palette: clear it if it stays closed
}

// requestDetachPane closes a pane at once, or asks first when it runs a
// command that closing may end.
func (m *model) requestDetachPane(t *tabs.Tab, p *panes.Pane) {
	if closeEffect(p) == "" {
		m.detachPane(t, p)
		return
	}
	m.openConfirm(&closeConfirm{tab: t, pane: p, listed: []*panes.Pane{p}})
}

// requestDetachTab closes a whole tab at once, or asks first, in one popup
// listing every running command that closing may end.
func (m *model) requestDetachTab(t *tabs.Tab) {
	listed := asking(t.Layout.Panes())
	if len(listed) == 0 {
		m.detachTab(t)
		return
	}
	m.openConfirm(&closeConfirm{tab: t, listed: listed})
}

func (m *model) openConfirm(c *closeConfirm) {
	if m.browserDialog != nil {
		return // a browser prompt is modal; the close is not taken
	}
	c.current, c.returnPalette, c.exited = m.tabs.Current(), m.focusPalette, map[*panes.Pane]bool{}
	m.confirm = c // drawn in the pane overlay; focus stays where it was
}

// cancelConfirm closes the popup keeping everything (Keep).
func (m *model) cancelConfirm() {
	if c := m.confirm; c != nil {
		m.focusPalette = c.returnPalette
		m.confirm = nil
		if c.clearPalette && !m.focusPalette {
			m.paletteClosed()
		}
	}
}

// acceptConfirm closes what the popup was opened for, after revalidating
// it: a running command added, moved in or replaced since it opened
// refreshes the list instead of closing anything unlisted.
func (m *model) acceptConfirm() tea.Cmd {
	c := m.confirm
	if c.reopen != nil {
		return m.startSpaceAndReopen(*c.reopen)
	}
	if c.space != "" {
		m.acceptSpaceSwitch()
		return nil
	}
	var now []*panes.Pane
	if c.pane != nil {
		now = asking([]*panes.Pane{c.pane})
	} else {
		now = asking(c.tab.Layout.Panes())
	}
	for _, p := range now {
		if !slices.Contains(c.listed, p) {
			c.listed, c.close, c.scroll = now, false, 0
			m.paneNotice("the running commands changed: review the list again")
			return nil
		}
	}
	clearPalette := c.clearPalette
	c.clearPalette = false // decided after the close: the last tab reopens the palette
	m.cancelConfirm()
	if c.pane != nil {
		m.detachPane(c.tab, c.pane)
	} else {
		m.detachTab(c.tab)
	}
	if clearPalette && !m.focusPalette {
		m.paletteClosed()
	}
	return nil
}

// checkConfirm cancels the popup when its object is gone or the tab
// switched, and keeps Keep highlighted when a listed command exits.
func (m *model) checkConfirm() {
	c := m.confirm
	if c == nil {
		return
	}
	if c.reopen != nil {
		if !m.reopenAllCurrent(*c.reopen) || !m.reopenAllShown() {
			m.cancelConfirm()
		}
		return
	}
	if c.space == "" && (m.tabs.Index(c.tab) < 0 || m.tabs.Current() != c.current || c.pane != nil && !hasPane(c.tab, c.pane)) {
		m.cancelConfirm()
		m.ownerClosed(c.notice, c.noticeUntil, c.x, c.y) // a live notice outlives it, inert
		return
	}
	for _, p := range c.listed {
		if p.Exited && !c.exited[p] {
			c.exited[p], c.close = true, false
		}
	}
}

// confirmKey handles every key while the popup is open; none reaches a
// child, the palette or a tab shortcut.
func (m *model) confirmKey(k tea.Key) tea.Cmd {
	c := m.confirm
	if k.IsRepeat && k.Code != tea.KeyUp && k.Code != tea.KeyDown {
		return nil
	}
	switch mod := k.Mod & ^(tea.ModCapsLock | tea.ModNumLock); {
	case k.Code == tea.KeyEnter && mod == 0:
		if c.close {
			return m.acceptConfirm()
		} else {
			m.cancelConfirm()
		}
	case k.Code == tea.KeyLeft || k.Code == tea.KeyRight || k.Code == tea.KeyTab:
		c.close = !c.close
	case k.Code == tea.KeyUp:
		c.scroll = max(c.scroll-1, 0)
	case k.Code == tea.KeyDown:
		o := m.confirmOverlay()
		_, _, visible := o.frame.layout(o.w, o.h)
		c.scroll = min(c.scroll+1, max(len(m.confirmBody(o.inner()))-visible, 0))
	case k.Text == "y":
		return m.acceptConfirm()
	case k.Text == "n", k.Code == tea.KeyEscape && mod == 0:
		m.cancelConfirm()
	}
	return nil
}

const (
	confirmKeep  = " Keep "
	confirmClose = " Close "
)

// confirmEntries are the popup's list: one entry per listed command, its
// immutable launch command (never a title the child sets) and what closing
// ends.
func (m *model) confirmEntries() []string {
	var entries []string
	if m.confirm.reopen != nil {
		return []string{"The space is stopped. Its saved panes reopen after it starts."}
	}
	if m.confirm.space != "" {
		entries = m.switchSummary()
	}
	for _, p := range m.confirm.listed {
		effect := closeEffect(p)
		if p.Exited {
			effect = "exited"
		}
		command := strings.Join(strings.Fields(ansi.Strip(strings.TrimPrefix(p.Command, "yoloctl "))), " ")
		entries = append(entries, command+" · "+effect)
	}
	return entries
}

// confirmBody is the list as display rows wrapped to width, so scrolling
// reaches every row of a long entry.
func (m *model) confirmBody(width int) []string {
	var rows []string
	for _, e := range m.confirmEntries() {
		rows = append(rows, strings.Split(ansi.Hardwrap(e, max(width, 1), true), "\n")...)
	}
	return rows
}

// confirmOverlay is the open popup in the pane overlay, at the pane being
// closed (the focused pane for a whole tab): the list, scrolled by row,
// then any refusal and the buttons. The selected button uses the primary
// pill face.
func (m *model) confirmOverlay() *overlay {
	c := m.confirm
	if c == nil {
		return nil
	}
	title := "Close pane?"
	if c.pane == nil {
		title = "Close tab?"
	}
	if c.reopen != nil {
		title = "Start space " + c.reopen.space + "?"
	} else if c.space != "" {
		from, to := layoutLabel(m.ctxSpace, m.layoutName), layoutLabel(c.space, c.layoutName)
		title = "Switch from " + from + " to " + to + " and close all tabs?"
		if m.keepsLayout() {
			title = "Switch from " + from + " to " + to + "?"
		}
		if len(c.all) == 0 {
			title = "Switch this TUI from " + from + " to " + to + "?"
		}
		if c.deleteName != "" {
			title = "Delete " + viewNoun() + " " + layoutLabel(c.space, c.deleteName) + " and switch to " + to + "?"
		}
	}
	cancel := m.confirmCancelLabel()
	selected := cancel
	if c.close {
		selected = m.confirmCloseLabel()
	}
	footer, buttons := m.confirmButtons()
	if n := liveNotice(c.notice, c.noticeUntil); n != "" {
		footer = m.noticeLine(prettylog.KindWarn, n) + "\n" + footer
	}
	frame := popup{Title: title, Footer: footer, Buttons: []string{cancel, m.confirmCloseLabel()}, Selected: selected}
	if liveNotice(c.notice, c.noticeUntil) != "" {
		frame.FooterStyle = m.noticeFooter(prettylog.KindWarn)
	}
	entries := m.confirmEntries()
	want := max(buttons, ansi.StringWidth(title)+5)
	for _, e := range entries {
		want = max(want, ansi.StringWidth(e))
	}
	// The buttons never wrap where the pane has room for them; a narrower
	// pane centers the popup over the tab area. The height follows the list
	// and the notice wrapped at the granted width.
	x, y, w, h := m.fitOverlay(c.pane, want+4, buttons+4, func(w int) int {
		return frame.rowsFor(w, len(m.confirmBody(max(w-4, 1))))
	})
	c.x, c.y = x, y
	o := &overlay{x: x, y: y, w: w, h: h, frame: frame, scroll: c.scroll}
	body := m.confirmBody(o.inner())
	o.frame.Lines = body[min(c.scroll, len(body)):]
	return o
}

// inner is the overlay's body width.
func (o *overlay) inner() int {
	inner, _, _ := o.frame.layout(o.w, o.h)
	return inner
}

// modalPopup is the open modal's rows in the palette area: only a browser
// prompt now; the close popup and the picker draw in the pane overlay.
func (m *model) modalPopup(rows int) []string {
	return m.browserPopup(rows)
}

// confirmClick takes a press while the popup is open: a press on a button
// activates it; any other press keeps. Either way it is chrome-owned
// through its release.
func (m *model) confirmClick(mo tea.Mouse) tea.Cmd {
	if mo.Button != tea.MouseLeft {
		return nil
	}
	// Only the buttons' own row is a hitbox: the list above it shows
	// commands, whose text never acts.
	o := m.confirmOverlay()
	rows := m.renderPopup(o.frame, o.w, o.h)
	mx, my := m.overlayPoint(o, mo)
	buttons, _ := m.confirmButtons()
	_, top, _ := o.frame.layout(o.w, o.h)
	if last := len(rows) - 1 - top; my >= top && my <= last && my >= last-strings.Count(buttons, "\n") {
		line := ansi.Strip(rows[my])
		for _, b := range o.frame.Buttons {
			painted := b
			if b == o.frame.Selected {
				painted = spaceview.DialogFocus + b[1:]
			}
			if i := strings.Index(line, painted); i >= 0 {
				x := ansi.StringWidth(line[:i])
				if mx >= x && mx < x+ansi.StringWidth(painted) {
					if b == m.confirmCloseLabel() {
						return m.acceptConfirm()
					} else {
						m.cancelConfirm()
					}
					return nil
				}
			}
		}
	}
	m.cancelConfirm()
	return nil
}

// confirmButtons stacks the confirmation actions when the full frame
// cannot fit them next to each other. The click handler uses the same rows.
func (m *model) confirmButtons() (string, int) {
	cancel, accept := m.confirmCancelLabel(), m.confirmCloseLabel()
	inline := cancel + " " + accept
	width := ansi.StringWidth(inline)
	if m.width < width+4 {
		return cancel + "\n" + accept, max(ansi.StringWidth(cancel), ansi.StringWidth(accept))
	}
	return inline, width
}

func (m *model) confirmCancelLabel() string {
	if m.confirm.reopen != nil {
		return " Cancel "
	}
	return confirmKeep
}

func (m *model) confirmCloseLabel() string {
	if m.confirm.reopen != nil {
		return " Start "
	}
	if m.confirm.space != "" {
		if m.confirm.deleteName != "" {
			return " Delete & switch "
		}
		if len(m.confirm.all) == 0 {
			return " Switch " // nothing to close
		}
		if m.keepsLayout() {
			for _, p := range m.allPanes() {
				if _, ok := savedOpener(p, m.ctxSpace); ok {
					return " Switch " // the tabs are kept for this space
				}
			}
		}
		return " Close tabs & switch "
	}
	return confirmClose
}
