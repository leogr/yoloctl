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

// peekRows is how many screen rows the view shows: those around the
// cursor, so a prompt at the bottom of a tall screen is visible.
const peekRows = 10

// syncPeek keeps exactly one peek running: for the selected terminal row
// while the view is open, none otherwise. A new selection or launch stops
// the old one first.
func (m *Model) syncPeek() {
	want := ""
	var req PeekRequest
	if o := m.onYou; o != nil && m.opts.Peek != nil {
		rows, _ := m.onYouRows()
		// No preview for a wait whose launch is no longer proven.
		if i, ok := m.onYouSelected(rows); ok && rows[i].wait != nil && !rows[i].wait.unavailable {
			w := rows[i].wait
			want = rows[i].key.extra()
			req = PeekRequest{Account: w.account, Launch: w.launch}
		}
	}
	// A screen that ended while acting may be a restart: once the box lists
	// another launch, the hold says the session was replaced.
	if m.actHoldScreen {
		if rt, ok := m.runtime[m.actHoldReq.Account]; ok && rt.Launch != (LaunchIdentity{}) && rt.Launch != m.actHoldReq.Launch {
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
		} else if rt, ok := m.runtime[m.peekReq.Account]; ok && rt.Launch == m.peekReq.Launch {
			m.endActing(m.identify(m.opts.Identities[m.peekReq.Account].Nick, m.peekReq.Account).name+" went on", false)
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
		m.say(levelInfo, "Back to "+onYouTitle+"; the session keeps running")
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
	if m.onYou != nil {
		m.onYou.action = 0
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

// peekView draws the read-only screen of the selected terminal row.
func (m *Model) peekView(width int) []transcriptRow {
	t := m.theme
	plain := func(text string, st spaceview.Style) transcriptRow {
		return transcriptRow{kind: rowDecor, runs: []run{deco("    ", spaceview.Style{}), deco(truncate(m.widthMethod, text, max(width-5, 1), "…"), st)}}
	}
	p := m.peek
	switch {
	case m.opts.Peek == nil:
		return nil
	case p == nil:
		return []transcriptRow{plain("Read-only screen · loading…", spaceview.Style{FG: t.Dim})}
	case p.Err != "":
		return []transcriptRow{plain("Preview unavailable: "+cleanReason(p.Err), spaceview.Style{FG: t.Dim})}
	}
	if len(p.Lines) == 0 {
		return []transcriptRow{plain("Read-only screen · empty", spaceview.Style{FG: t.Dim})}
	}
	// The window around the cursor, at the session's own size: the view
	// never resizes the session. Only as many rows as the pane leaves room
	// for and as many columns as fit; Shift+arrows move it locally.
	avail := max(width-5, 1)
	rows := max(min(peekRows, m.lastBodyHeight-8), 1)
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
	left = min(max(left+m.peekPanX, 0), max(cols-avail, 0))
	m.peekPanX = left - auto // panning stops at the edges
	right := min(left+avail, cols)
	title := "Read-only screen · current session"
	if m.acting {
		title = "Live terminal · keys go to the session"
	}
	// The window first, so a narrow pane still says which part it shows.
	label := fmt.Sprintf("rows %d–%d/%d", p.StartRow+start+1, p.StartRow+end, p.Rows)
	if left > 0 || right < cols {
		label += fmt.Sprintf(", cols %d–%d/%d", left+1, right, cols)
	}
	label += " · " + title
	if left > 0 || right < cols {
		label += " · Shift+←→ pans"
	}
	out := []transcriptRow{plain(label, spaceview.Style{FG: t.Label})}
	for _, line := range p.Lines[start:end] {
		var runs []run
		if p.Styled {
			// Grapheme cutting: x/ansi's wcwidth Cut drops text after a
			// left offset in styled lines.
			runs = styledRuns(ansi.Cut(line, left, right), t)
		} else {
			text := strings.TrimRight(cleanScreenLine(line), " ")
			runs = []run{deco(truncate(m.widthMethod, ansi.Cut(text, left, right), avail, "…"), spaceview.Style{FG: t.Text, BG: t.Surface})}
		}
		out = append(out, transcriptRow{kind: rowDecor, runs: append([]run{deco("    ", spaceview.Style{})}, runs...)})
	}
	if m.acting {
		out = append(out, plain("Another viewer can also type · Ctrl+] back", spaceview.Style{FG: t.Dim}))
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
