package chatui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// At 40×12, under both width modes, a line with wide graphemes before the
// selected option keeps every framed row one width, the option visible and
// the live title shown.
func TestFrameFitsTheHostWidth(t *testing.T) {
	for _, method := range []ansi.Method{ansi.WcWidth, ansi.GraphemeWidth} {
		for _, styled := range []bool{false, true} {
			for _, live := range []bool{false, true} {
				t.Run(fmt.Sprintf("method%d_styled%t_acting%t", method, styled, live), func(t *testing.T) {
					m, rec := livePeekModel(t)
					m.Update(tea.WindowSizeMsg{Width: 40, Height: 12})
					m.setWidthMethod(method)
					lines := make([]string, 24)
					label := "Deny"
					if styled {
						label = "\x1b[7mDeny\x1b[27m"
					}
					lines[23] = "Review deployments: 👩‍💻👩‍💻   " + label
					m.Update(PeekFrameMsg{Key: rec.started[0].Key, Styled: styled, Lines: lines, Cols: 80, Rows: 24, CursorRow: 23, CursorCol: 30, CursorVisible: true})
					if live {
						m.onYou.action = 0
						press(m, tea.KeyEnter, 0)
						if !m.acting {
							t.Fatal("did not activate")
						}
					}
					view(m)
					out := view(m)
					w := -1
					for _, r := range m.peekView(m.transcriptWidth()) {
						var label strings.Builder
						for _, x := range r.runs {
							label.WriteString(x.Text)
						}
						txt := strings.TrimSpace(label.String())
						if !strings.HasPrefix(txt, "╭") && !strings.HasPrefix(txt, "│") && !strings.HasPrefix(txt, "╰") {
							continue
						}
						n := method.StringWidth(label.String())
						if w < 0 {
							w = n
						} else if n != w {
							t.Errorf("row width %d, top %d", n, w)
						}
					}
					if !strings.Contains(out, "Deny") {
						t.Error("selected terminal option hidden")
					}
					if w >= 0 && live && strings.Count(out, "◉ LIVE") < 2 {
						t.Error("live title hidden")
					}
				})
			}
		}
	}
}

// At 32 columns the window's position stays readable in a short form.
func TestNarrowFrameShowsAShortPosition(t *testing.T) {
	m, rec := livePeekModel(t)
	m.Update(tea.WindowSizeMsg{Width: 32, Height: 12})
	m.Update(PeekFrameMsg{Key: rec.started[0].Key, Lines: []string{"Allow?", "> Yes   No"}, Cols: 120, Rows: 24, StartRow: 0, CursorRow: 1, CursorVisible: true})
	view(m)
	if out := view(m); !strings.Contains(out, "/24 · 1–") || !strings.Contains(out, "/120") {
		t.Fatalf("short position:\n%s", out)
	}
}

// The cursor's cell stays when wide cells after the selected word are
// trimmed, in either width mode.
func TestFittedLineKeepsTheCursorsOption(t *testing.T) {
	for _, wm := range []ansi.Method{ansi.WcWidth, ansi.GraphemeWidth} {
		m, rec := livePeekModel(t)
		m.Update(tea.WindowSizeMsg{Width: 40, Height: 12})
		m.setWidthMethod(wm)
		family := "👨‍👩‍👧‍👦"
		m.Update(PeekFrameMsg{Key: rec.started[0].Key, Styled: true, Lines: []string{"Confirm action: \x1b[7mDeny\x1b[27m" + strings.Repeat(family, 3) + " note"}, Cols: 80, Rows: 1, CursorRow: 0, CursorCol: 16, CursorVisible: true})
		m.onYou.action = 0
		press(m, tea.KeyEnter, 0)
		view(m)
		s := view(m)
		if !strings.Contains(s, "Deny") {
			t.Errorf("cursor at D in Deny is outside rendered crop (width method %v)", wm)
		}
	}
}

// A fitted line can still be panned: Shift+Left reveals column 1 of a
// session narrower than the pane, without input.
func TestPanRevealsATrimmedSide(t *testing.T) {
	m, rec := livePeekModel(t)
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 12})
	m.setWidthMethod(ansi.WcWidth)
	m.Update(PeekFrameMsg{Key: rec.started[0].Key, Styled: true, Lines: []string{"Review deployments: 👩‍💻👩‍💻   \x1b[7mDeny\x1b[27m"}, Cols: 31, Rows: 1, CursorCol: 30, CursorVisible: true})
	view(m)
	_ = view(m)
	for range 3 {
		press(m, tea.KeyLeft, tea.ModShift)
		view(m)
	}
	after := view(m)
	if !strings.Contains(after, "Review deployments:") {
		t.Errorf("Shift+Left cannot reveal column 1")
	}
	if len(rec.inputs) != 0 {
		t.Errorf("pan sent input: %v", rec.inputs)
	}
}
