package chatui

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/chatimage"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// PeekRequest asks for the read-only screen of one terminal wait: the box
// account and the exact launch the wait was observed on. Key correlates its
// frames.
type PeekRequest struct {
	Key     string
	Account string
	Launch  LaunchIdentity
}

// PeekHandle is a running peek: Stop ends it; Send passes one input to
// the session, used only while the person chose Act here.
type PeekHandle interface {
	Stop()
	// Send reports whether the session admitted the input.
	Send(PeekInput) bool
	// Activate is a deliberate Act here: after a refusal the handle takes
	// no input until then.
	Activate()
}

// PeekInput is one input for the live screen: a key press, encoded by
// the host in the session terminal's modes, or a paste.
type PeekInput struct {
	Key     tea.Key
	Release bool // the release of a key whose press the session got
	Paste   string
}

// PeekFrameMsg is the latest screen of a peek, or why it is unavailable.
// Lines are the screen's text rows from StartRow; the cursor is in screen
// coordinates. A frame for a key the view no longer shows is dropped.
type PeekFrameMsg struct {
	Key string
	// Styled: Lines carry the terminal's SGR styling (the live view).
	Styled               bool
	Lines                []string
	Rows, Cols, StartRow int
	CursorRow, CursorCol int
	CursorVisible        bool
	Err                  string
	// InputErr refuses one input: it was not sent; the screen stays.
	InputErr string
}

// syncPeek keeps exactly one peek running: for the selected terminal row
// while the view is open, none otherwise. A new selection or launch stops
// the old one first.
func (m *Model) syncPeek() {
	want := ""
	var req PeekRequest
	m.yourCallSettle()
	if o := m.yourCall; o != nil && m.opts.Peek != nil {
		if m.yourCallKept != nil {
			// Only inert events since the last View: its scan still holds.
			m.yourCallFrame = m.yourCallKept
			defer func() { m.yourCallFrame = nil }()
		}
		rows, _ := m.yourCallDisplayRows()
		// No preview for a wait whose launch is no longer proven, nor while
		// the list is shown alone (the screen is read once the request is
		// open).
		if i, ok := m.yourCallSelected(rows); ok && m.yourCallDetailShown() && rows[i].wait != nil && !rows[i].wait.unavailable {
			w := rows[i].wait
			want = rows[i].key.extra()
			req = PeekRequest{Account: w.account, Launch: w.launch}
		}
	}
	// A screen that ended while acting may be a restart: once the box lists
	// another launch, the hold says the session was replaced.
	if m.actHoldScreen {
		if rt, ok := m.peekRuntime(m.actHoldReq); ok && rt.Launch != (LaunchIdentity{}) && rt.Launch != m.actHoldReq.Launch {
			m.actHold, m.actHoldWarn, m.actHoldScreen = "session replaced", true, false
		}
	}
	if m.peekRow == want {
		return
	}
	if m.peekHandle != nil {
		m.peekHandle.Stop()
	}
	if m.acting {
		// Answered (the same launch goes on), unknown, or replaced: say which.
		if m.waitUnavailable(m.peekReq) {
			m.endActing("status unavailable", true)
		} else if m.leftTheRoom(m.peekReq) {
			// The member left (the roster said so, or the latest read lists
			// its session outside the room): the action ends; its
			// not-in-chat row is the person's to choose.
			m.endActing("left the chat; pick its not-in-chat row", true)
		} else if rt, ok := m.peekRuntime(m.peekReq); ok && rt.Launch == m.peekReq.Launch {
			m.endActing(m.peekName(m.peekReq)+" went on", false)
		} else {
			m.endActing("session replaced", true)
		}
	}
	m.peekReq = req
	m.peekRow, m.peekKey, m.peekHandle, m.peek = want, "", nil, nil
	m.peekPanX, m.peekPanY = 0, 0
	if want != "" {
		// Each run has its own key: a reopened wait never takes a late
		// frame of an earlier run, even for the same launch.
		m.peekRuns++
		req.Key = want + "\x00" + strconv.FormatUint(m.peekRuns, 10)
		m.peekKey = req.Key
		m.peekHandle = m.opts.Peek(req)
	}
}

// peekRuntime is the latest evidence of the box a peek shows: a member's by
// account, a box outside the room by name.
func (m *Model) peekRuntime(req PeekRequest) (AgentRuntime, bool) {
	if req.Launch.Box != "" {
		rt, ok := m.outside[req.Launch.Box]
		return rt, ok
	}
	rt, ok := m.runtime[req.Account]
	return rt, ok
}

// peekName is the name of the box a peek shows.
func (m *Model) peekName(req PeekRequest) string {
	if req.Launch.Box != "" {
		return oneLine(req.Launch.Box)
	}
	return m.identify(m.opts.Identities[req.Account].Nick, req.Account).name
}

// leftTheRoom reports a member that left the room: the roster no longer
// lists it as a trusted box, or the latest read lists its session (the same
// launch and holder) outside the room. Either may come first.
func (m *Model) leftTheRoom(req PeekRequest) bool {
	if req.Launch.Box != "" {
		return false
	}
	id, ok := m.opts.Identities[req.Account]
	if w := m.identify(id.Nick, req.Account); !ok || !id.Box || id.Human || !w.trusted || !w.box {
		return true
	}
	for _, rt := range m.outside {
		if rt.Launch.Holder != "" && rt.Launch.Generation == req.Launch.Generation && rt.Launch.Holder == req.Launch.Holder {
			return true
		}
	}
	return false
}

// livePeek reports whether Act here may be offered: live mode and a
// screen that is showing now.
func (m *Model) livePeek() bool {
	return m.opts.TerminalPeek == "live" && m.peekHandle != nil && m.peek != nil && m.peek.Err == ""
}

// peekBackKey leaves the live screen; every other key goes to the session.
const peekBackKey = "ctrl+]"

// actingKey sends one key press to the live screen, or leaves it. The key
// that chose Act here is consumed through its repeats; Shift+arrows pan
// the shown window locally and never reach the session.
func (m *Model) actingKey(k tea.KeyPressMsg, key string) {
	// The Enter that chose Act here stays consumed through its repeats,
	// whatever else is pressed meanwhile, until it is released or pressed
	// afresh.
	if m.actSkip && k.Code == tea.KeyEnter {
		if k.IsRepeat {
			return
		}
		m.actSkip = false
	}
	switch key {
	case peekBackKey:
		m.acting = false
		m.say(levelInfo, "Back to "+yourCallTitle+"; the session keeps running")
		return
	case "shift+left", "shift+right", "shift+up", "shift+down":
		m.panPeek(key)
		return
	}
	if !m.peekHandle.Send(PeekInput{Key: tea.Key(k)}) {
		return // not admitted: its release must not follow either
	}
	if m.livePressed == nil {
		m.livePressed = map[string]PeekHandle{}
	}
	m.livePressed[keyID(tea.Key(k))] = m.peekHandle
}

// keyID names a physical key across its press and release.
func keyID(k tea.Key) string {
	code := k.Code
	if k.BaseCode != 0 {
		code = k.BaseCode
	}
	return strconv.Itoa(int(code))
}

// liveRelease sends the release of a key whose press the live session
// got, to that same session while it runs, also after Act here ended; the
// activating key's release, never pressed there, stays here.
func (m *Model) liveRelease(msg tea.KeyReleaseMsg) {
	if msg.Code == tea.KeyEnter {
		m.actSkip = false // the activating Enter is released
	}
	id := keyID(tea.Key(msg))
	h, ok := m.livePressed[id]
	if !ok {
		return
	}
	delete(m.livePressed, id)
	if h == m.peekHandle && h != nil {
		h.Send(PeekInput{Key: tea.Key(msg), Release: true})
	}
}

// panPeek moves the shown window of the screen without touching the
// session.
func (m *Model) panPeek(key string) {
	switch key {
	case "shift+left":
		m.peekPanX -= 8
	case "shift+right":
		m.peekPanX += 8
	case "shift+up":
		m.peekPanY -= 1
	case "shift+down":
		m.peekPanY += 1
	}
}

// endActing ends Act here without the person asking: keys stop here, and
// nothing is focused until an arrow key or a click makes a new choice.
// endActing ends Act here without the person asking. The view then holds:
// it says why in one line, takes every key and does nothing, until Ctrl+]
// or a click. Keys typed for that session reach it or nothing.
func (m *Model) endActing(why string, warn bool) {
	if !m.acting {
		return
	}
	m.acting = false
	m.actHold, m.actHoldWarn, m.actHoldReq, m.actHoldScreen = why, warn, m.peekReq, false
	m.clearNotice() // "Keys go to …" no longer holds
}

// waitUnavailable reports whether req's wait is still listed but no longer
// proven (a failed or stale read).
func (m *Model) waitUnavailable(req PeekRequest) bool {
	for _, r := range m.terminalRows(time.Now()) {
		if r.wait.account == req.Account && r.wait.launch == req.Launch {
			return r.wait.unavailable
		}
	}
	return m.runtimeErr != ""
}

// releaseHold leaves the held state, back to the list.
func (m *Model) releaseHold() {
	m.actHold, m.actHoldWarn, m.actHoldScreen = "", false, false
	if m.yourCall != nil {
		m.yourCall.action = 0
	}
}

// peekFrame keeps the newest frame of the running peek; a late frame of
// one that stopped, or of another row, is dropped.
func (m *Model) peekFrame(msg PeekFrameMsg) {
	if msg.Key == "" || msg.Key != m.peekKey {
		return
	}
	if msg.InputErr != "" {
		// One input was refused and not sent: the screen stays.
		m.endActing("input refused: "+cleanReason(msg.InputErr), true)
		return
	}
	m.peek = &msg
	if msg.Err != "" {
		if m.acting {
			m.endActing("the live screen ended", true)
			m.actHoldScreen = true
		}
	}
}

func (m *Model) peekKeyDestination() string {
	if !m.acting || m.peekHandle == nil {
		return ""
	}
	return "Keys → " + m.peekName(m.peekReq)
}

// peekView draws the screen of the selected terminal row in the available
// space, including the frame and live input reminder.
func (m *Model) peekView(width, height int, indent string) []transcriptRow {
	t := m.theme
	in := m.widthMethod.StringWidth(indent)
	plain := func(text string, st spaceview.Style) transcriptRow {
		return transcriptRow{kind: rowDecor, runs: []run{deco(indent, spaceview.Style{}), deco(truncate(m.widthMethod, text, max(width-in-1, 1), "…"), st)}}
	}
	p := m.peek
	switch {
	case m.opts.Peek == nil:
		return nil
	case p == nil:
		return []transcriptRow{plain("Preview · loading…", spaceview.Style{FG: t.Dim})}
	case p.Err != "":
		return []transcriptRow{plain("Preview unavailable: "+cleanReason(p.Err), spaceview.Style{FG: t.Dim})}
	}
	if len(p.Lines) == 0 {
		if keys := m.peekKeyDestination(); keys != "" {
			return []transcriptRow{plain(keys+" · empty", spaceview.Style{FG: t.Brand, Bold: true})}
		}
		return []transcriptRow{plain("Preview · empty", spaceview.Style{FG: t.Dim})}
	}
	// The window around the cursor, at the session's own size: the view
	// never resizes the session. Only as many rows as the pane leaves room
	// for and as many columns as fit. The wheel and Shift+arrows move it
	// locally.
	// The frame: four cells of indent, a border and one cell of padding on
	// each side.
	avail := max(width-in-5, 1)
	height -= 2 // top and bottom borders
	if m.acting {
		height-- // live input reminder
	}
	rows := max(height, 1)
	end := len(p.Lines)
	if p.CursorVisible {
		end = min(max(p.CursorRow-p.StartRow+1+rows/4, rows), len(p.Lines))
	}
	autoEnd := end
	end = min(max(end+m.peekPanY, min(rows, len(p.Lines))), len(p.Lines))
	m.peekPanY = end - autoEnd
	start := max(end-rows, 0)
	cols := p.Cols
	if cols <= 0 { // a reader that names no width: the widest line
		for _, line := range p.Lines {
			cols = max(cols, ansi.StringWidth(cleanScreenLine(line)))
		}
	}
	cols = max(cols, 1)
	left := 0
	if p.CursorVisible && p.CursorCol >= avail {
		left = p.CursorCol - avail*2/3
	}
	auto := left
	want := m.peekPanX
	left = min(max(auto+want, 0), max(cols-avail, 0))
	applied := left - auto
	right := min(left+avail, cols)
	// The anchor is the cell a line keeps when it is fitted to the host's
	// display width: the cursor's, else the window's first. A pan the window
	// cannot take moves it while some line is fitted, so the trimmed side
	// can still be shown; panning stops at the edges.
	anchor := left
	if p.CursorVisible && p.CursorCol >= left && p.CursorCol < right {
		anchor = p.CursorCol
	}
	shift := 0
	for _, l := range p.Lines[start:end] {
		if m.widthMethod.StringWidth(cleanScreenLine(ansi.Strip(ansi.Cut(l, left, right)))) > right-left {
			shift = min(max(want-applied, left-anchor), right-1-anchor)
			break
		}
	}
	m.peekPanX = applied + shift
	cursorLine := -1
	if p.CursorVisible {
		cursorLine = p.CursorRow - p.StartRow - start
	}
	rowsShown := fmt.Sprintf("rows %d–%d/%d", p.StartRow+start+1, p.StartRow+end, p.Rows)
	out := m.framedScreen(p.Lines[start:end], screenWindow{left: left, right: right, cols: cols, anchor: anchor + shift, shift: shift, cursorLine: cursorLine}, avail, rowsShown, indent)
	if m.acting {
		out = append(out, plain("Another viewer can also type · Ctrl+] back", spaceview.Style{FG: t.Dim}))
	}
	return out
}

// screenWindow is the part of the session's screen the frame shows, in the
// session's own columns: the anchor is the cell a fitted line keeps, and
// shift the pan beyond the window that moved it.
type screenWindow struct {
	left, right, cols int
	anchor, shift     int
	cursorLine        int // index in the shown lines, or -1
}

// framedScreen draws the screen window in a rounded frame, as the space view
// draws its boxes: the title in the top border (Preview or the keyboard
// destination), the window's position
// on the right of it, and the pan hint in the bottom border. Every line is
// filled to the frame's width with the chat's own background.
func (m *Model) framedScreen(lines []string, w screenWindow, avail int, rowsShown, indentText string) []transcriptRow {
	t, wm := m.theme, m.widthMethod
	left, right := w.left, w.right
	// Fit each line to the host's display width: a grapheme the host draws
	// wider than the session counted it would otherwise push the border
	// out. Cells go around the anchor, never past it, so the cursor's option
	// stays: from the side with more cells, or, after a pan beyond the
	// window, from the side opposite the pan.
	cut := make([]string, len(lines))
	shownL, shownR := left, right
	for i, l := range lines {
		a, b := left, right
		for b > a+1 && wm.StringWidth(cleanScreenLine(ansi.Strip(ansi.Cut(l, a, b)))) > right-left {
			before, after := w.anchor-a, b-1-w.anchor
			switch {
			case after > 0 && (w.shift < 0 || w.shift == 0 && after > before):
				b--
			case before > 0:
				a++
			default:
				b--
			}
		}
		cut[i] = ansi.Cut(l, a, b)
		if i == w.cursorLine || w.cursorLine < 0 && (a > shownL || b < shownR) {
			shownL, shownR = a, b
		}
	}
	pans := left > 0 || right < w.cols
	pos := rowsShown
	if pans || shownL > left || shownR < right {
		pos += fmt.Sprintf(" · cols %d–%d/%d", shownL+1, shownR, w.cols)
	}
	name := m.peekName(m.peekReq)
	border := spaceview.Style{FG: t.Frame}
	title := []run{deco("Preview · "+name+"'s screen", spaceview.Style{FG: t.Label, Bold: true})}
	if keys := m.peekKeyDestination(); keys != "" {
		border = spaceview.Style{FG: t.Brand}
		title = []run{deco(keys, spaceview.Style{FG: t.Brand, Bold: true})}
	}
	// As wide as the window shows, and at least as wide as its title where
	// the pane allows.
	inner := max(right-left, min(avail, runsWidth(wm, title)+2))
	frameW := inner + 4
	indent := deco(indentText, spaceview.Style{})
	row := func(runs ...run) transcriptRow {
		return transcriptRow{kind: rowPeek, runs: append([]run{indent}, runs...)}
	}
	line := func(n int) string { return strings.Repeat("─", max(n, 0)) }
	// Top: "╭─ title ──── position ─╮"; a narrow frame keeps its title.
	// The position goes in the top border when it fits beside the title,
	// else in the bottom one, so a narrow pane still says which part it
	// shows.
	tail := []run{deco(" ", border), deco(pos, spaceview.Style{FG: t.Dim}), deco(" ─╮", border)}
	foot := ""
	if runsWidth(wm, title)+wm.StringWidth(pos)+9 > frameW {
		tail, foot = []run{deco("─╮", border)}, pos
	}
	title = fitRuns(wm, title, max(frameW-4-runsWidth(wm, tail), 1))
	top := append([]run{deco("╭─ ", border)}, title...)
	top = append(top, deco(" ", border))
	top = append(top, deco(line(frameW-runsWidth(wm, top)-runsWidth(wm, tail)), border))
	out := []transcriptRow{row(append(top, tail...)...)}
	for _, l := range cut {
		var runs []run
		if m.peek.Styled {
			// Grapheme cutting (above): x/ansi's wcwidth Cut drops text after
			// a left offset in styled lines.
			runs = styledRuns(l, t)
		} else {
			runs = []run{deco(strings.TrimRight(cleanScreenLine(l), " "), spaceview.Style{FG: t.Text})}
		}
		if n := inner - runsWidth(wm, runs); n > 0 {
			runs = append(runs, deco(strings.Repeat(" ", n), spaceview.Style{}))
		}
		body := append([]run{deco("│", border), deco(" ", spaceview.Style{})}, runs...)
		out = append(out, row(append(body, deco(" ", spaceview.Style{}), deco("│", border))...))
	}
	// Bottom: "╰──── Shift+←→ pans ─╯" while the window can pan, after the
	// position when it moved here. The first form that fits wins; the
	// position before the hint, in a short form ("2–11/12 · 1–27/120")
	// when the long one does not fit.
	hint := ""
	if pans {
		hint = "Shift+←→ pans"
	}
	short := strings.NewReplacer("rows ", "", "cols ", "").Replace(foot)
	var forms []string
	for _, f := range []string{foot, short} {
		if f != "" && hint != "" {
			forms = append(forms, f+" · "+hint)
		}
		forms = append(forms, f)
	}
	if foot == "" {
		forms = []string{hint}
	}
	chosen := ""
	for _, f := range forms {
		if f != "" && wm.StringWidth(f)+6 <= frameW {
			chosen = f
			break
		}
	}
	if chosen == "" && len(forms) > 0 && forms[len(forms)-1] != "" {
		chosen = truncate(wm, forms[len(forms)-1], max(frameW-6, 1), "…")
	}
	foot = chosen
	if foot != "" && wm.StringWidth(foot)+6 <= frameW {
		out = append(out, row(deco("╰"+line(frameW-5-wm.StringWidth(foot))+" ", border), deco(foot, spaceview.Style{FG: t.Dim}), deco(" ─╯", border)))
	} else {
		out = append(out, row(deco("╰"+line(frameW-2)+"╯", border)))
	}
	return out
}

// cleanScreenLine cleans a box's screen text as message text is: tabs
// become spaces, other controls (CR, C1) are dropped, and image placeholder
// cells become spaces, since the host terminal would draw its own picture
// there.
func cleanScreenLine(line string) string {
	line = strings.Map(func(r rune) rune {
		switch {
		case r == '\t':
			return ' '
		case unicode.IsControl(r):
			return -1
		}
		return r
	}, strings.ToValidUTF8(line, "�"))
	return chatimage.NeutralizeText(line)
}

// cleanReason is a failure's reason as one line of display text, cleaned
// as screen text is.
func cleanReason(reason string) string {
	return strings.Join(strings.Fields(cleanScreenLine(strings.NewReplacer("\r", " ", "\n", " ").Replace(reason))), " ")
}
