package chatui

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"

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

// PeekFrameMsg is the latest screen of a peek, or why it is unavailable.
// Lines are the screen's text rows from StartRow; the cursor is in screen
// coordinates. A frame for a key the view no longer shows is dropped.
type PeekFrameMsg struct {
	Key                  string
	Lines                []string
	Rows, Cols, StartRow int
	CursorRow, CursorCol int
	CursorVisible        bool
	Err                  string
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
	if m.peekRow == want {
		return
	}
	if m.peekStop != nil {
		m.peekStop()
	}
	m.peekRow, m.peekKey, m.peekStop, m.peek = want, "", nil, nil
	if want != "" {
		// Each run has its own key: a reopened wait never takes a late
		// frame of an earlier run, even for the same launch.
		m.peekRuns++
		req.Key = want + "\x00" + strconv.FormatUint(m.peekRuns, 10)
		m.peekKey = req.Key
		m.peekStop = m.opts.Peek(req)
	}
}

// peekFrame keeps the newest frame of the running peek; a late frame of
// one that stopped, or of another row, is dropped.
func (m *Model) peekFrame(msg PeekFrameMsg) {
	if msg.Key == "" || msg.Key != m.peekKey {
		return
	}
	m.peek = &msg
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
	// The rows around the cursor (or the last rows), at the session's own
	// width: the view never resizes the session. Only as many as the pane
	// leaves room for, so the cursor's row stays on screen.
	rows := max(min(peekRows, m.lastBodyHeight-8), 1)
	end := len(p.Lines)
	if p.CursorVisible {
		end = min(max(p.CursorRow-p.StartRow+1+rows/4, rows), len(p.Lines))
	}
	start := max(end-rows, 0)
	out := []transcriptRow{plain(fmt.Sprintf("Read-only screen · current session · rows %d–%d of %d", p.StartRow+start+1, p.StartRow+end, p.Rows), spaceview.Style{FG: t.Label})}
	for _, line := range p.Lines[start:end] {
		line = strings.TrimRight(cleanScreenLine(line), " ")
		out = append(out, transcriptRow{kind: rowDecor, runs: []run{deco("    ", spaceview.Style{}),
			deco(truncate(m.widthMethod, line, max(width-5, 1), "…"), spaceview.Style{FG: t.Text, BG: t.Surface})}})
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
