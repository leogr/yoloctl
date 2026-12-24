package tui

import (
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/chatimage"
	"github.com/leogr/yoloctl/internal/termio"
	"github.com/leogr/yoloctl/internal/tui/panes"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
	"github.com/leogr/yoloctl/internal/tui/term"
	"github.com/leogr/yoloctl/pkg/prettylog"
)

// PresentRun is how a host TUI decides a ```yoloctl chip's ▶ Run: it parses
// line again with the fence parser's refusals and checks it against the
// fixed one-click list for space, then returns the argv to run and the value
// that binds the run to the disk and box the chip showed. cmd/yoloctl sets
// it; without it no chip runs.
var PresentRun func(line, space, disk, boxID, class string, warning []string) (PresentDecision, error)

// PresentDecision is what PresentRun decided: the argv the tab runs, the
// value binding it, the box it names ("" for a space-wide line) and whether
// the command will ask its own question in the tab (an unforced recreate).
type PresentDecision struct {
	Argv      []string
	Env, Box  string
	AsksAgain bool
	// Detail are extra lines the popup shows under the losses (box cp's
	// resolved host destination).
	Detail []string
	// Space is the space the line acts on ("" for a host-wide read): the
	// chip's disk must be that space's.
	Space string
	// Live: the line opens a live view (box attach, space view). The TUI
	// opens it exactly as the palette would: an existing view of it comes
	// forward, else a new one opens, carrying the chip's Env.
	Live bool
}

// presentNotice is shown in the source tab when a Run cannot start here.
func (m *model) refusePresent(home *panes.Pane, why string) {
	t, _ := m.tabs.Owner(func(p *panes.Pane) bool { return p == home })
	m.postTabNotice(t, prettylog.KindWarn, "This command can't run from a chip here ("+why+"); copy it to run it yourself.")
}

// handlePresentRequest is one ▶ Run activation from a native chat or Follow
// view. Every check is the TUI's own: the view only asks. The run opens in
// a new tab that a saved layout never keeps or reopens.
func (m *model) handlePresentRequest(r termio.TabRequest, from *term.Session) tea.Cmd {
	if from == nil {
		return nil
	}
	_, p := m.tabs.Owner(func(p *panes.Pane) bool { return p.Session == from })
	if p == nil || p.Exited {
		return nil // a closed or replaced view: its queued request opens nothing
	}
	select {
	case <-from.Done():
		return nil
	default:
	}
	if v, ok := parseReopenView(p.Args); !isChatView(p.Args) && (!ok || v.kind != viewFollow) {
		return nil // only chat and Follow draw fences
	}
	var err error
	if err = r.ValidatePresent(); err != nil {
		m.refusePresent(p, "an invalid request")
		return nil
	}
	if m.standalone || m.spaceBound || PresentRun == nil {
		m.refusePresent(p, "chips run only in a host TUI")
		return nil
	}
	// One run per activation of that view session; a repeat opens nothing.
	if r.PresentGesture <= m.presentGestures[from] {
		return nil
	}
	if m.presentGestures == nil {
		m.presentGestures = map[*term.Session]uint64{}
	}
	m.presentGestures[from] = r.PresentGesture
	space := m.presentSourceSpace(p)
	if space == "" {
		m.refusePresent(p, "its pane names no space")
		return nil
	}
	class := r.PresentClass
	if class == "" {
		class = termio.PresentRun
	}
	d, err := PresentRun(r.PresentLine, space, r.PresentDisk, r.PresentBoxID, class, r.Warning())
	argv, env := d.Argv, d.Env
	if err != nil {
		m.refusePresent(p, err.Error())
		return nil
	}
	// The disk of the space the line acts on (the pane's, or another one
	// it names): the one this window entered for its own space, that
	// space's host record for any other.
	target := space
	if d.Space != "" {
		target = d.Space
	}
	disk := m.layoutDisk
	if target != m.ctxSpace {
		if disk, err = spaceDiskID(target); err != nil {
			disk = ""
		}
	}
	if disk == "" || r.PresentDisk != disk {
		m.refusePresent(p, "space "+target+" is not on the disk the chip showed")
		return nil
	}
	if target != space {
		// The view's own space too: the file it shows is still on its disk.
		own := m.layoutDisk
		if space != m.ctxSpace {
			if own, err = spaceDiskID(space); err != nil {
				own = ""
			}
		}
		if own == "" || r.PresentSourceDisk != own {
			m.refusePresent(p, "space "+space+" is not on the disk the chip showed")
			return nil
		}
	}
	if class == termio.PresentConfirm {
		if m.browserDialog != nil {
			m.refusePresent(p, "another prompt is open")
			return nil
		}
		m.openPresentConfirm(from, r, d, target)
		return nil
	}
	return m.runPresented(argv, env, d.Live)
}

// runPresented opens the tab a chip's line runs in, once: it offers no
// Reopen and a saved layout never keeps it. A live view's line opens as
// the palette opens it (reopenable, its existing view reused), with the
// chip's binding on the process it starts.
func (m *model) runPresented(argv []string, env string, live bool) tea.Cmd {
	if live {
		return m.openTypedLive(argv, []string{env})
	}
	pane := m.startPaneWith(argv, m.viewRows(), max(m.width, 20), []string{env}, true)
	if pane == nil {
		return nil
	}
	m.addTab(pane)
	return nil
}

// presentSourceSpace is the space a chat or Follow pane shows: the space
// its own command names, or for a host file the window's.
func (m *model) presentSourceSpace(p *panes.Pane) string {
	v, ok := parseReopenView(p.Args)
	if !ok {
		return ""
	}
	if v.host || !v.spaceExplicit {
		return m.ctxSpace
	}
	return v.space
}

// presentConfirm is a ⚠ Confirm chip's popup: the command it runs, the
// target it is bound to and what it loses. Cancel has focus; only Run as
// me opens the tab, once.
type presentConfirm struct {
	gesture uint64
	argv    []string
	env     string
	live    bool     // opens a live view, as the palette would
	lines   []string // the body: command, target, losses
	scroll  int
	run     bool // Run as me has focus
	// ready: the last drawn popup showed the body (scrollable) and both
	// buttons whole, so the person can read it and see which one is
	// selected. Until then Run as me cannot be chosen.
	ready bool
	// opened: the second press of a double click on the chip may land on a
	// button painted there, and must not decide.
	opened time.Time
	// press is the clicked cell in the pane that asked, nil for a chip
	// chosen with the keyboard.
	press *panePress
}

// panePress is the last left press a pane's program got, in the pane's own
// cells: where the chip is that a Confirm request answers.
type panePress struct {
	session *term.Session
	x, y    int
}

const presentDoubleClick = 500 * time.Millisecond

// presentLosses are the popup's words for the tokens a Confirm names.
var presentLosses = map[string]string{
	"container":             "Removes the box's container and its VM-local runtime.",
	"declaration":           "Removes its declaration and its chat membership.",
	"cache":                 "Empties its separate cache directory.",
	"box-data":              "Erases its persistent data folders.",
	"ephemeral-workdir":     "Wipes its VM-local /workdir: there is no host copy.",
	"container-files":       "Stops its running sessions; conversations stay. Loses files written inside the container outside its binds (notably /tmp and /home/sandbox).",
	"privileged":            "This command runs in a privileged box with access to root in the space VM.",
	"chat-server":           "This command runs inside the space's chat server.",
	"privileged-start":      spaceview.PrivilegedStartWarning,
	"host-wide-read":        "Reads every space on this host, not only this one.",
	"host-file":             "Writes files on this host, as you:",
	"other-space":           "Acts on another space than the one this view shows.",
	"host-stdout":           "Prints the box's files as a tar stream in the new tab; nothing is written on this host.",
	"space-stop":            "Stops the whole space: every box and session in it ends; boxes need an explicit start afterwards.",
	"chat-server-lifecycle": "Starts or restarts the box at the chat room's reserved server name, and this tab may then attach to its session.",
}

func (m *model) openPresentConfirm(from *term.Session, r termio.TabRequest, d PresentDecision, space string) {
	argv, env := d.Argv, d.Env
	target := space
	if d.Box != "" {
		target = space + "/" + d.Box
	}
	if r.PresentBoxID != "" {
		target += " · " + r.PresentBoxID[:min(8, len(r.PresentBoxID))]
	}
	lines := []string{"yoloctl " + strings.Join(argv, " "), "", "On " + target + ":"}
	for _, w := range r.Warning() {
		lines = append(lines, "• "+presentLosses[w])
	}
	for _, l := range d.Detail {
		lines = append(lines, "• "+l)
	}
	if d.AsksAgain {
		lines = append(lines, "", "Without --force the command asks again in its tab.")
	}
	m.cancelConfirm()
	m.closeSpacePicker()
	m.closePicker()
	m.disarmPrefix()
	c := &presentConfirm{gesture: r.PresentGesture, argv: argv, env: env, live: d.Live, lines: lines, opened: clock()}
	if m.lastPress != nil && m.lastPress.session == from {
		c.press = m.lastPress
	}
	m.browserDialog = &browserDialog{surface: from, present: c} // drawn in the pane overlay; focus stays where it was
}

// closePresent closes the Confirm popup and shows a waiting browser prompt.
func (m *model) closePresent() {
	if d := m.browserDialog; d != nil && d.present != nil {
		m.focusPalette = m.focusPalette || d.returnPalette // an empty pane took the focus meanwhile
		m.browserDialog = nil
		m.showBrowserDialog()
	}
}

// closePresentFrom closes the popup a view session asked for: the session
// ended, so the card it was for is gone.
func (m *model) closePresentFrom(s *term.Session) {
	if d := m.browserDialog; d != nil && d.present != nil && d.surface == s {
		m.closePresent()
	}
}

// withdrawPresent closes the popup of one activation whose card changed
// (edited, removed or its target now different): the same view session and
// the same count only, so a late withdrawal or another pane's leaves the
// current popup alone.
func (m *model) withdrawPresent(r termio.TabRequest, from *term.Session) {
	d := m.browserDialog
	if r.ValidateWithdraw() != nil || from == nil || d == nil || d.present == nil || d.surface != from || d.present.gesture != r.PresentGesture {
		return
	}
	home, _ := m.tabs.Owner(func(p *panes.Pane) bool { return p.Session == from })
	m.closePresent()
	m.postTabNotice(home, prettylog.KindNotice, "The command's card changed; nothing was run. Click it again to decide.")
}

// presentKey answers keys while the popup is open: Tab and the arrows move
// between Cancel and Run as me, Enter takes the focused one, Esc cancels,
// ↑/↓ and PgUp/PgDn scroll the body. Nothing else reaches the panes, and
// a held key does nothing.
func (m *model) presentKey(k tea.Key) tea.Cmd {
	c := m.browserDialog.present
	if k.IsRepeat {
		return nil
	}
	mods := k.Mod & ^(tea.ModCapsLock | tea.ModNumLock)
	switch {
	case k.Code == tea.KeyEscape && mods == 0:
		m.closePresent()
	case (k.Code == tea.KeyTab || k.Code == tea.KeyLeft || k.Code == tea.KeyRight) && mods&^tea.ModShift == 0:
		c.run = c.ready && !c.run
	case k.Code == tea.KeyEnter && mods == 0:
		return m.decidePresent(c.run)
	case k.Code == tea.KeyUp:
		c.scroll = max(c.scroll-1, 0)
	case k.Code == tea.KeyDown:
		c.scroll++
	case k.Code == tea.KeyPgUp:
		c.scroll = max(c.scroll-5, 0)
	case k.Code == tea.KeyPgDown:
		c.scroll += 5
	}
	return nil
}

// decidePresent closes the popup and, for Run as me, runs its command once.
func (m *model) decidePresent(run bool) tea.Cmd {
	c, source := m.browserDialog.present, m.browserDialog.surface
	run = run && c.ready
	argv, env := c.argv, c.env
	m.closePresent()
	if !run {
		return nil
	}
	// The view that asked must still be there: its exit may be
	// queued behind this key.
	home, p := m.tabs.Owner(func(p *panes.Pane) bool { return p.Session == source })
	select {
	case <-source.Done():
		p = nil
	default:
	}
	if p == nil || p.Exited {
		m.postTabNotice(home, prettylog.KindNotice, "The view that asked has closed; nothing was run.")
		return nil
	}
	return m.runPresented(argv, env, c.live)
}

// presentClick takes a left press on a painted button of the popup, as Enter
// does with that button focused. A press anywhere else does nothing, and
// neither does one within a double click of the popup's opening.
func (m *model) presentClick(mo tea.Mouse) tea.Cmd {
	d := m.browserDialog
	if d.present == nil || mo.Button != tea.MouseLeft || clock().Sub(d.present.opened) < presentDoubleClick {
		return nil
	}
	o := m.presentOverlay()
	rows := m.renderPopup(o.frame, o.w, o.h)
	px, py := m.overlayPoint(o, mo)
	for _, run := range []bool{false, true} {
		row, x, w := d.present.button(rows, run)
		if w > 0 && py == row && px >= x && px < x+w {
			return m.decidePresent(run)
		}
	}
	return nil
}

// button finds a painted button in the popup's last rows, where only the
// footer is; the command above may hold the same words.
func (c *presentConfirm) button(rows []string, run bool) (row, x, w int) {
	if !c.ready {
		return 0, 0, 0
	}
	label := "Cancel"
	if run {
		label = "Run as me"
	}
	for y := len(rows) - 2; y >= max(len(rows)-3, 1); y-- {
		line := ansi.Strip(rows[y])
		if !strings.Contains(line, "Cancel") && !strings.Contains(line, "Run as me") {
			break
		}
		if i := strings.Index(line, label); i > 0 {
			return y, ansi.StringWidth(line[:i]) - 1, ansi.StringWidth(label) + 2
		}
	}
	return 0, 0, 0
}

// presentScroll moves the popup's body by delta rows (the wheel).
func (m *model) presentScroll(delta int) {
	if d := m.browserDialog; d != nil && d.present != nil {
		d.present.scroll = max(d.present.scroll+delta, 0)
	}
}

const presentCancel, presentRun = " Cancel ", " Run as me "

// presentOverlay is the open question in the pane overlay, beside the chip
// that was clicked: on the rows under it, or above it when only they have
// room for all of it. A chip chosen with the keyboard, or one with too
// little room on both sides, opens it at its pane's top left. Where that
// pane cannot show all of it, or is not on screen, it is centered over the
// tab area.
func (m *model) presentOverlay() *overlay {
	d := m.browserDialog
	if d == nil || d.present == nil {
		return nil
	}
	c := d.present
	want := max(ansi.StringWidth(presentTitle)+5, ansi.StringWidth(presentCancel+" "+presentRun))
	for _, l := range c.lines {
		want = max(want, ansi.StringWidth(chatimage.NeutralizeText(l)))
	}
	want += 4
	aw, ah := m.tabArea()
	rows := func(w int) int {
		inner := w - 4
		if inner < ansi.StringWidth(presentRun) {
			return ah // the buttons don't fit: only the notice is drawn, and the command isn't wrapped
		}
		return popup{Footer: presentFooter(inner)}.rowsFor(w, len(c.body(inner)))
	}
	o := &overlay{w: min(want, aw)}
	o.h = min(rows(o.w), ah)
	o.x, o.y = max((aw-o.w)/2, 0), max((ah-o.h)/2, 0)
	if t := m.tabs.Current(); t != nil {
		_, p := m.tabs.Owner(func(p *panes.Pane) bool { return p.Session == d.surface })
		if p != nil && slices.Contains(m.laidOut(t).Visible(), p) {
			r := p.Rect()
			visW, visH := min(r.W, aw-r.X), min(r.H, ah-r.Y)
			w := min(want, visW-2)
			if h := rows(w); w >= overlayMinW && h <= visH-2 {
				o.x, o.y, o.w, o.h = r.X+1, r.Y+1, w, h
				if at := c.press; at != nil && at.y < visH {
					switch {
					case at.y+1+h <= visH:
						o.x, o.y = r.X+min(max(at.x, 1), visW-1-w), r.Y+at.y+1
					case h <= at.y:
						o.x, o.y = r.X+min(max(at.x, 1), visW-1-w), r.Y+at.y-h
					}
				}
			}
		}
	}
	o.frame = c.popup(o.w, o.h)
	return o
}

const presentTitle = "Run this command?"

// presentFooter is the two buttons at a body width: on one row when they
// fit, else one per row; each always whole, so the selected one is visibly
// selected.
func presentFooter(inner int) string {
	footer := presentCancel + " " + presentRun
	if hint := footer + " · ↑↓ scroll"; ansi.StringWidth(hint) <= inner {
		return hint
	}
	if ansi.StringWidth(footer) > inner {
		return presentCancel + "\n" + presentRun
	}
	return footer
}

// body is the command, the target and the losses wrapped at inner cells.
// Whole words where they fit, so an argument reads as one; a word longer
// than the line still breaks.
func (c *presentConfirm) body(inner int) []string {
	var body []string
	for _, l := range c.lines {
		body = append(body, wrapWords(chatimage.NeutralizeText(l), max(inner, 1))...)
	}
	return body
}

// popup draws the question in width×rows: the body from the scrolled row,
// "↓ more" while rows are below, and the two buttons.
func (c *presentConfirm) popup(width, rows int) popup {
	inner, top, _ := popup{}.layout(width, rows)
	p := popup{Title: presentTitle, Footer: presentFooter(inner), Buttons: []string{presentCancel, presentRun}}
	if c.run {
		p.Selected = presentRun
	} else {
		p.Selected = presentCancel
	}
	_, _, capacity := p.layout(width, rows)
	room := capacity - 1 // the blank row above the footer
	c.ready = room >= 2 && ansi.StringWidth(presentRun) <= inner
	if !c.ready {
		c.run = false
		p.Footer = ""
		if top == 0 {
			p.Footer = "Esc cancel"
		}
		p.Lines = wrapWords("Make the window larger to decide. Nothing was run.", max(inner, 1))
		return p
	}
	body := c.body(inner)
	c.scroll = min(c.scroll, max(len(body)-room, 0))
	end := min(c.scroll+room, len(body))
	shown := slices.Clone(body[c.scroll:end])
	if end < len(body) {
		// The last visible row says more is below: the body moves one
		// row per ↓ and the mark never hides the only row shown.
		c.scroll = min(c.scroll, max(len(body)-room+1, 0))
		end = min(c.scroll+room-1, len(body))
		shown = append(slices.Clone(body[c.scroll:end]), "↓ more")
	}
	p.Lines = shown
	return p
}

// wrapWords wraps s at spaces only, so a flag like --keep-manifest reads as
// one word; a word wider than width breaks.
func wrapWords(s string, width int) []string {
	if s == "" {
		return []string{""}
	}
	var out []string
	line := ""
	for _, word := range strings.Fields(s) {
		for ansi.StringWidth(word) > width {
			if line != "" {
				out, line = append(out, line), ""
			}
			cut := ansi.Truncate(word, width, "")
			out, word = append(out, cut), word[len(cut):]
		}
		switch {
		case line == "":
			line = word
		case ansi.StringWidth(line)+1+ansi.StringWidth(word) <= width:
			line += " " + word
		default:
			out, line = append(out, line), word
		}
	}
	if line != "" {
		out = append(out, line)
	}
	return out
}
