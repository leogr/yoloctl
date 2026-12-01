package chatui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestYourCallTerminalFrameUsesHeightAndWheel(t *testing.T) {
	for _, live := range []bool{false, true} {
		for _, width := range []int{40, 120} {
			for _, height := range []int{18, 40} {
				t.Run(fmt.Sprintf("live=%t/%dx%d", live, width, height), func(t *testing.T) {
					m, log := livePeekModelAt(t, width, height)
					lines := make([]string, 21)
					for i := range lines {
						lines[i] = fmt.Sprintf("terminal line %02d", i+1)
					}
					const first, last = "Allow this command?", "> Deny"
					lines[0], lines[len(lines)-1] = first, last
					m.Update(PeekFrameMsg{
						Key: lastPeekKey(t, log), Lines: lines, Rows: len(lines), Cols: 30,
						CursorRow: len(lines) - 1, CursorVisible: true,
					})
					if live {
						press(m, tea.KeyEnter, 0) // Act here
					}
					out := view(m)
					if m.acting != live || strings.Contains(out, "╭─ Keys →") != live {
						t.Fatalf("wrong frame mode:\n%s", out)
					}
					if !strings.Contains(out, last) {
						t.Fatalf("initial frame doesn't show the cursor row:\n%s", out)
					}
					x, y, ok := findCell(m, last)
					if !ok {
						t.Fatal("cursor row has no painted cell")
					}
					if height == 40 {
						if !strings.Contains(out, first) || !strings.Contains(out, "1–21/21") {
							t.Fatalf("whole screen fits but the question is clipped:\n%s", out)
						}
					} else {
						if strings.Contains(out, first) {
							t.Fatalf("fixture needs a cropped screen:\n%s", out)
						}
						m.Update(tea.MouseWheelMsg{X: width - 1, Y: y, Button: tea.MouseWheelUp})
						if out = view(m); !strings.Contains(out, last) {
							t.Fatalf("wheel outside the frame panned the screen:\n%s", out)
						}
						scroll := func(button tea.MouseButton) string {
							m.Update(tea.MouseWheelMsg{X: x, Y: y, Button: button})
							return view(m)
						}
						if out = scroll(tea.MouseWheelUp); strings.Contains(out, last) || !strings.Contains(out, "terminal line 20") {
							t.Fatalf("wheel up did not move the screen by one row:\n%s", out)
						}
						for range lines {
							out = scroll(tea.MouseWheelUp)
						}
						if !strings.Contains(out, first) || strings.Contains(out, last) {
							t.Fatalf("wheel up could not reach the question:\n%s", out)
						}
						for range lines {
							out = scroll(tea.MouseWheelDown)
						}
						if !strings.Contains(out, last) || strings.Contains(out, first) {
							t.Fatalf("wheel down could not return to the cursor row:\n%s", out)
						}
					}
					if len(log.inputs) != 0 || m.acting != live {
						t.Fatalf("wheel changed keyboard ownership: acting=%t, inputs=%+v", m.acting, log.inputs)
					}
					press(m, 'x', 0)
					if live {
						if len(log.inputs) != 1 || log.inputs[0].Key.Code != 'x' {
							t.Fatalf("LIVE key did not reach the box: %+v", log.inputs)
						}
					} else if len(log.inputs) != 0 {
						t.Fatalf("preview sent input: %+v", log.inputs)
					}
				})
			}
		}
	}
}

// At 40×12, under both width modes, a line with wide graphemes before the
// selected option keeps every framed row one width, the option visible and
// the live title shown.
func TestFrameFitsTheHostWidth(t *testing.T) {
	for _, method := range []ansi.Method{ansi.WcWidth, ansi.GraphemeWidth} {
		for _, styled := range []bool{false, true} {
			for _, live := range []bool{false, true} {
				t.Run(fmt.Sprintf("method%d_styled%t_acting%t", method, styled, live), func(t *testing.T) {
					m, rec := livePeekModelAt(t, 40, 12)
					m.setWidthMethod(method)
					lines := make([]string, 24)
					label := "Deny"
					if styled {
						label = "\x1b[7mDeny\x1b[27m"
					}
					lines[23] = "Review deployments: 👩‍💻👩‍💻   " + label
					m.Update(PeekFrameMsg{Key: lastPeekKey(t, rec), Styled: styled, Lines: lines, Cols: 80, Rows: 24, CursorRow: 23, CursorCol: 30, CursorVisible: true})
					if live {
						m.yourCall.action = 0
						press(m, tea.KeyEnter, 0)
						if !m.acting {
							t.Fatal("did not activate")
						}
					}
					view(m)
					out := view(m)
					w := -1
					for _, r := range m.peekView(m.width, m.yourCall.height-8, " ") {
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
					if w >= 0 && live && (!strings.Contains(out, "◉ Connected") || !strings.Contains(out, "Keys → sol5")) {
						t.Error("live title hidden")
					}
				})
			}
		}
	}
}

// At 32 columns the window's position stays readable in a short form.
func TestNarrowFrameShowsAShortPosition(t *testing.T) {
	m, rec := livePeekModelAt(t, 32, 12)
	m.Update(PeekFrameMsg{Key: lastPeekKey(t, rec), Lines: []string{"Allow?", "> Yes   No"}, Cols: 120, Rows: 24, StartRow: 0, CursorRow: 1, CursorVisible: true})
	view(m)
	if out := view(m); !strings.Contains(out, "/24 · 1–") || !strings.Contains(out, "/120") {
		t.Fatalf("short position:\n%s", out)
	}
}

// The cursor's cell stays when wide cells after the selected word are
// trimmed, in either width mode.
func TestFittedLineKeepsTheCursorsOption(t *testing.T) {
	for _, wm := range []ansi.Method{ansi.WcWidth, ansi.GraphemeWidth} {
		m, rec := livePeekModelAt(t, 40, 12)
		m.setWidthMethod(wm)
		family := "👨‍👩‍👧‍👦"
		m.Update(PeekFrameMsg{Key: lastPeekKey(t, rec), Styled: true, Lines: []string{"Confirm action: \x1b[7mDeny\x1b[27m" + strings.Repeat(family, 3) + " note"}, Cols: 80, Rows: 1, CursorRow: 0, CursorCol: 16, CursorVisible: true})
		m.yourCall.action = 0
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
	m, rec := livePeekModelAt(t, 40, 12)
	m.setWidthMethod(ansi.WcWidth)
	m.Update(PeekFrameMsg{Key: lastPeekKey(t, rec), Styled: true, Lines: []string{"Review deployments: 👩‍💻👩‍💻   \x1b[7mDeny\x1b[27m"}, Cols: 31, Rows: 1, CursorCol: 30, CursorVisible: true})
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
