package chatui

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

var launchSol7 = LaunchIdentity{BoxID: "box-sol7", Generation: 1, Holder: "88@2026-11-28T10:00:00Z"}

// yourCallScenario is the view in a width×height pane with two questions
// (agy in #build 25 minutes ago, opus3 in #space 7 minutes ago) and two
// waiting boxes (sol5 needs permission, 6 minutes; sol7 needs input, 2
// minutes), with live screens.
func yourCallScenario(t *testing.T, width, height int) (*Model, *peekLog) {
	t.Helper()
	m, _, _ := terminalModel(t)
	log := &peekLog{}
	m.opts.Peek = func(req PeekRequest) PeekHandle {
		log.started = append(log.started, req)
		return fakePeek{log}
	}
	m.opts.TerminalPeek = "live"
	m.opts.Identities = map[string]Identity{
		"msol5": {Name: "sol5", Nick: "sol5", Box: true, Agent: "codex"},
		"msol7": {Name: "sol7", Nick: "sol7", Box: true, Agent: "codex"},
		"magy":  {Name: "agy", Nick: "agy", Box: true, Agent: "agy"},
		"mop":   {Name: "opus3", Nick: "opus3", Box: true, Agent: "claude"},
	}
	m.Update(tea.WindowSizeMsg{Width: width, Height: height})
	now := time.Now()
	arriveIn(m, "#build", "q1", "magy", "agy", "@human The arm64 nightly failed twice.\n```choices\nWhich build should I test?\n- Signed build\n- Nightly\n```", now.Add(-25*time.Minute))
	arriveIn(m, "#space", "q2", "mop", "opus3", "@human The notes are ready.\n```choices\nTag v0.6.0 now?\n- Yes, tag it\n- Not yet\n```", now.Add(-7*time.Minute))
	m.Update(AgentsMsg{Runtime: map[string]AgentRuntime{
		"msol5": waiting(launchA, StateWaitingPermission, now.Add(-6*time.Minute)),
		"msol7": waiting(launchSol7, StateWaitingInput, now.Add(-2*time.Minute)),
	}, At: now})
	m.openYourCall()
	// Boxes come first: start on agy's question, the first question.
	for range 2 {
		press(m, tea.KeyDown, 0)
	}
	view(m)
	return m, log
}

// selectSol5 selects sol5's wait, the first box, from any request.
func selectSol5(m *Model) {
	rows, _ := m.yourCallRows()
	for range rows {
		press(m, tea.KeyUp, 0)
	}
}

// screen is the drawn view's lines, without styling.
func screen(m *Model) []string { return strings.Split(view(m), "\n") }

// listPart is the list column of each body line side by side, with the
// selection's mark removed.
func listPart(m *Model) []string {
	var out []string
	for _, line := range screen(m)[m.yourCall.top : m.yourCall.top+m.yourCall.height] {
		out = append(out, strings.ReplaceAll(ansi.Cut(line, 0, yourCallListWidth), "▌", " "))
	}
	return out
}

func selectedID(m *Model) string { return m.yourCall.sel.id }

func TestYourCallSplitsFrom100Columns(t *testing.T) {
	for _, w := range []int{100, 120, 200} {
		m, log := yourCallScenario(t, w, 30)
		selectSol5(m)
		m.Update(PeekFrameMsg{Key: lastPeekKey(t, log), Lines: []string{"Allow command?", "> 1. Yes"}, Rows: 12, Cols: 72, CursorRow: 1, CursorVisible: true})
		lines := screen(m)
		body := lines[m.yourCall.top]
		if c := strings.Index(body, "│"); ansi.StringWidth(body[:c]) != yourCallListWidth {
			t.Fatalf("%d columns: the list is %d wide:\n%s", w, ansi.StringWidth(body[:c]), view(m))
		}
		if w-yourCallListWidth-1 < 63 {
			t.Fatalf("%d columns: the detail is narrower than 63", w)
		}
		out := view(m)
		if !strings.Contains(out, " Act here ") || !strings.Contains(out, " Attach to this session ") {
			t.Fatalf("%d columns: both terminal buttons whole:\n%s", w, out)
		}
	}
	for _, w := range []int{99, 80, 40, 20} {
		m, log := yourCallScenario(t, w, 30)
		out := view(m)
		if strings.Contains(out, "│") || strings.Contains(out, " Signed build ") || !strings.Contains(out, "Which build") {
			t.Fatalf("%d columns: the list alone:\n%s", w, out)
		}
		selectSol5(m)
		if len(log.started) != 0 {
			t.Fatalf("%d columns: no screen is read while the list is alone: %v", w, log.started)
		}
		press(m, tea.KeyEnter, 0)
		if len(log.started) != 1 || log.started[0].Account != "msol5" {
			t.Fatalf("%d columns: the screen is read once the request is open: %v", w, log.started)
		}
	}
}

func TestYourCallSelectionNeverMovesTheList(t *testing.T) {
	m, log := yourCallScenario(t, 120, 30)
	before := listPart(m)
	for _, k := range []rune{tea.KeyUp, tea.KeyUp, tea.KeyDown, tea.KeyDown, tea.KeyDown} {
		press(m, k, 0)
		if len(log.started) > 0 {
			m.Update(PeekFrameMsg{Key: lastPeekKey(t, log), Lines: []string{"Allow command?", "> 1. Yes"}, Rows: 12, Cols: 72, CursorRow: 1, CursorVisible: true})
		}
		if after := listPart(m); !slices.Equal(before, after) {
			t.Fatalf("the list moved:\n%s\n---\n%s", strings.Join(before, "\n"), strings.Join(after, "\n"))
		}
	}
}

func TestYourCallLeavesTheChannelAsItWas(t *testing.T) {
	m, _ := yourCallModel(t)
	for i := range 60 {
		arriveIn(m, "#space", fmt.Sprintf("m%d", i), "sol", "sol", fmt.Sprintf("message %d", i), t0.Add(time.Duration(i)*time.Second))
	}
	arriveIn(m, "#space", "q", "sol", "sol", question("human", "Go?"), t0.Add(time.Minute))
	view(m)
	press(m, tea.KeyPgUp, 0)
	paste(m, "my draft")
	view(m)
	scroll, follow, draft, height := m.scroll, m.follow, m.Draft(), m.lastBodyHeight
	m.openYourCall()
	for _, w := range []int{120, 80, 120} {
		m.Update(tea.WindowSizeMsg{Width: w, Height: 30})
		view(m)
	}
	press(m, tea.KeyEscape, 0)
	view(m)
	if m.yourCall != nil || m.scroll != scroll || m.follow != follow || m.Draft() != draft || m.lastBodyHeight != height {
		t.Fatalf("channel changed: scroll %d→%d follow %v→%v draft %q→%q height %d→%d", scroll, m.scroll, follow, m.follow, draft, m.Draft(), height, m.lastBodyHeight)
	}
}

func TestYourCallDrawsNoComposer(t *testing.T) {
	for _, w := range []int{120, 80, 40} {
		m, _ := yourCallScenario(t, w, 30)
		if m.yourCall.top+m.yourCall.height != 30-1 {
			t.Fatalf("%d columns: the body ends at row %d, not above the footer", w, m.yourCall.top+m.yourCall.height)
		}
		paste(m, "typed text")
		v := m.View()
		if v.Cursor != nil || strings.Contains(view(m), "typed text") {
			t.Fatalf("%d columns: no cursor and no draft", w)
		}
		for y := range 30 {
			if h, ok := m.hitAt(2, y); ok && h.area == hitComposer {
				t.Fatalf("%d columns: a composer target at row %d", w, y)
			}
		}
	}
}

// One case per cell of the key table (plan §3).
func TestYourCallKeyTable(t *testing.T) {
	type mode struct {
		name  string
		setup func(t *testing.T) (*Model, *peekLog)
	}
	listAlone := func(t *testing.T) (*Model, *peekLog) { return yourCallScenario(t, 80, 30) }
	opened := func(t *testing.T) (*Model, *peekLog) {
		m, log := yourCallScenario(t, 80, 30)
		press(m, tea.KeyEnter, 0)
		return m, log
	}
	side := func(t *testing.T) (*Model, *peekLog) { return yourCallScenario(t, 120, 30) }
	prepared := func(t *testing.T) (*Model, *peekLog) {
		m, log := yourCallScenario(t, 120, 30)
		press(m, tea.KeyEnter, 0) // Signed build, prepared in #build
		if m.yourCall.prepared == nil {
			t.Fatal("not prepared")
		}
		return m, log
	}
	acting := func(t *testing.T) (*Model, *peekLog) {
		m, log := yourCallScenario(t, 120, 30)
		selectSol5(m)
		m.Update(PeekFrameMsg{Key: lastPeekKey(t, log), Lines: []string{"Allow command?", "> 1. Yes"}, Rows: 12, Cols: 72, CursorRow: 1, CursorVisible: true})
		m.yourCall.action = 0
		press(m, tea.KeyEnter, 0) // Act here
		m.Update(tea.KeyReleaseMsg(tea.Key{Code: tea.KeyEnter}))
		if !m.acting {
			t.Fatal("not acting")
		}
		return m, log
	}
	draftOf := func(m *Model, channel string) string { return m.views[channel].editor.text }
	key := func(m *Model, code rune) { press(m, code, 0) }
	cases := []struct {
		mode  mode
		press func(m *Model)
		check func(t *testing.T, m *Model, log *peekLog)
	}{
		{mode{"list alone: Enter opens only", listAlone}, func(m *Model) { key(m, tea.KeyEnter) }, func(t *testing.T, m *Model, _ *peekLog) {
			if !m.yourCall.open || m.yourCall.prepared != nil || draftOf(m, "#build") != "" {
				t.Fatalf("open %v prepared %v", m.yourCall.open, m.yourCall.prepared)
			}
		}},
		{mode{"list alone: Esc closes", listAlone}, func(m *Model) { key(m, tea.KeyEscape) }, func(t *testing.T, m *Model, _ *peekLog) {
			if m.yourCall != nil {
				t.Fatal("still open")
			}
		}},
		{mode{"list alone: down moves", listAlone}, func(m *Model) { key(m, tea.KeyDown) }, func(t *testing.T, m *Model, _ *peekLog) {
			if selectedID(m) != "q2" || m.yourCall.open {
				t.Fatalf("sel %q open %v", selectedID(m), m.yourCall.open)
			}
		}},
		{mode{"list alone: right does nothing", listAlone}, func(m *Model) { key(m, tea.KeyRight); key(m, tea.KeyTab) }, func(t *testing.T, m *Model, _ *peekLog) {
			if m.yourCall.action != 0 || m.yourCall.open {
				t.Fatalf("action %d open %v", m.yourCall.action, m.yourCall.open)
			}
		}},
		{mode{"list alone: typing and paste do nothing", listAlone}, func(m *Model) { typeText(m, "x"); paste(m, "y") }, func(t *testing.T, m *Model, _ *peekLog) {
			if m.yourCall == nil || draftOf(m, "#build") != "" || draftOf(m, "#space") != "" {
				t.Fatal("a draft changed")
			}
		}},
		{mode{"list alone: Ctrl+] does nothing", listAlone}, func(m *Model) { press(m, ']', tea.ModCtrl) }, func(t *testing.T, m *Model, _ *peekLog) {
			if m.yourCall == nil || m.yourCall.open {
				t.Fatal("changed")
			}
		}},
		{mode{"open: Enter runs the focused button", opened}, func(m *Model) { key(m, tea.KeyEnter) }, func(t *testing.T, m *Model, _ *peekLog) {
			if m.yourCall.prepared == nil || draftOf(m, "#build") != "Signed build" {
				t.Fatalf("draft %q", draftOf(m, "#build"))
			}
		}},
		{mode{"open: Esc goes back to the list on the same row", opened}, func(m *Model) { key(m, tea.KeyEscape) }, func(t *testing.T, m *Model, _ *peekLog) {
			if m.yourCall == nil || m.yourCall.open || selectedID(m) != "q1" {
				t.Fatal("not back on the list")
			}
		}},
		{mode{"open: down is the next request", opened}, func(m *Model) { key(m, tea.KeyDown) }, func(t *testing.T, m *Model, _ *peekLog) {
			if selectedID(m) != "q2" || !m.yourCall.open {
				t.Fatalf("sel %q open %v", selectedID(m), m.yourCall.open)
			}
		}},
		{mode{"open: right moves the focus", opened}, func(m *Model) { key(m, tea.KeyRight) }, func(t *testing.T, m *Model, _ *peekLog) {
			if m.yourCall.action != 1 {
				t.Fatalf("action %d", m.yourCall.action)
			}
		}},
		{mode{"open: typing does nothing", opened}, func(m *Model) { typeText(m, "x"); paste(m, "y") }, func(t *testing.T, m *Model, _ *peekLog) {
			if draftOf(m, "#build") != "" {
				t.Fatal("a draft changed")
			}
		}},
		{mode{"side by side: Enter runs the focused button", side}, func(m *Model) { key(m, tea.KeyEnter) }, func(t *testing.T, m *Model, _ *peekLog) {
			if draftOf(m, "#build") != "Signed build" {
				t.Fatalf("draft %q", draftOf(m, "#build"))
			}
		}},
		{mode{"side by side: Esc closes", side}, func(m *Model) { key(m, tea.KeyEscape) }, func(t *testing.T, m *Model, _ *peekLog) {
			if m.yourCall != nil {
				t.Fatal("still open")
			}
		}},
		{mode{"side by side: down is the next request", side}, func(m *Model) { key(m, tea.KeyDown) }, func(t *testing.T, m *Model, _ *peekLog) {
			if selectedID(m) != "q2" {
				t.Fatalf("sel %q", selectedID(m))
			}
		}},
		{mode{"side by side: Tab moves the focus", side}, func(m *Model) { key(m, tea.KeyTab) }, func(t *testing.T, m *Model, _ *peekLog) {
			if m.yourCall.action != 1 {
				t.Fatalf("action %d", m.yourCall.action)
			}
		}},
		{mode{"acting: keys go to the agent", acting}, func(m *Model) {
			for _, k := range []rune{tea.KeyEnter, tea.KeyEscape, tea.KeyDown, tea.KeyRight, tea.KeyTab} {
				press(m, k, 0)
			}
			typeText(m, "x")
			paste(m, "pasted")
		}, func(t *testing.T, m *Model, log *peekLog) {
			if !m.acting || len(log.inputs) != 7 || m.yourCall == nil {
				t.Fatalf("acting %v inputs %d", m.acting, len(log.inputs))
			}
		}},
		{mode{"acting: Ctrl+] gives the keys back, the screen stays", acting}, func(m *Model) { press(m, ']', tea.ModCtrl) }, func(t *testing.T, m *Model, log *peekLog) {
			if m.acting || m.peekHandle == nil || len(log.inputs) != 0 {
				t.Fatalf("acting %v handle %v inputs %d", m.acting, m.peekHandle != nil, len(log.inputs))
			}
		}},
		{mode{"prepared: Enter does nothing", prepared}, func(m *Model) { key(m, tea.KeyEnter) }, func(t *testing.T, m *Model, _ *peekLog) {
			if m.yourCall == nil || m.yourCall.prepared == nil || draftOf(m, "#build") != "Signed build" {
				t.Fatal("changed")
			}
		}},
		{mode{"prepared: Esc discards", prepared}, func(m *Model) { key(m, tea.KeyEscape) }, func(t *testing.T, m *Model, _ *peekLog) {
			if m.yourCall == nil || m.yourCall.prepared != nil || draftOf(m, "#build") != "" {
				t.Fatalf("draft %q", draftOf(m, "#build"))
			}
		}},
		{mode{"prepared: typing edits it in its channel", prepared}, func(m *Model) { typeText(m, "!") }, func(t *testing.T, m *Model, _ *peekLog) {
			if m.yourCall != nil || m.name != "#build" || m.Draft() != "Signed build!" {
				t.Fatalf("name %s draft %q", m.name, m.Draft())
			}
		}},
		{mode{"prepared: Tab edits it in its channel", prepared}, func(m *Model) { key(m, tea.KeyTab) }, func(t *testing.T, m *Model, _ *peekLog) {
			if m.yourCall != nil || m.name != "#build" || m.Draft() != "Signed build" {
				t.Fatalf("name %s draft %q", m.name, m.Draft())
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.mode.name, func(t *testing.T) {
			m, log := c.mode.setup(t)
			inputs := len(log.inputs)
			log.inputs = nil
			_ = inputs
			c.press(m)
			if m.yourCall != nil {
				view(m)
			}
			c.check(t, m, log)
		})
	}
}

// The mouse table (plan §3), with real events at cells found on the drawn
// screen, at every size of the edge matrix.
func TestYourCallMouseTable(t *testing.T) {
	for _, w := range edgeWidths {
		for _, h := range edgeHeights {
			t.Run(fmt.Sprintf("%dx%d", w, h), func(t *testing.T) {
				m, _ := yourCallScenario(t, w, h)
				if h < 7 || w < 20 {
					return // the compact view: no Your call body
				}
				x, y, ok := findCell(m, "opus3")
				if !ok {
					return // too small to show the second request
				}
				// Motion and a press alone change nothing.
				m.Update(tea.MouseMotionMsg{X: x, Y: y})
				m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
				if selectedID(m) != "q1" {
					t.Fatal("a press alone selected")
				}
				m.Update(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
				if selectedID(m) != "q2" || m.yourCall.open == m.yourCallSplit() {
					t.Fatalf("click on a row: sel %q open %v", selectedID(m), m.yourCall.open)
				}
				if !m.yourCallSplit() {
					// The way back is the first row of the open request; a
					// short pane keeps the focused answer in view first.
					if bx, by, ok := findCell(m, "All requests"); ok {
						click(m, bx, by)
						if m.yourCall.open {
							t.Fatal("‹ All requests goes back")
						}
						click(m, x, y)
					}
				}
				// A button runs on release over it, not elsewhere.
				bx, by, ok := findCell(m, " Yes, tag it ")
				if !ok {
					return // the button is below the pane's edge
				}
				m.Update(tea.MouseClickMsg{X: bx + 1, Y: by, Button: tea.MouseLeft})
				m.Update(tea.MouseReleaseMsg{X: 0, Y: 0, Button: tea.MouseLeft})
				if m.yourCall.prepared != nil {
					t.Fatal("a release elsewhere ran the button")
				}
				click(m, bx+1, by)
				if m.yourCall.prepared == nil || m.views["#space"].editor.text != "Yes, tag it" {
					t.Fatalf("click on the button: %q", m.views["#space"].editor.text)
				}
			})
		}
	}
}

func TestYourCallWheelScrollsThePaneUnderThePointer(t *testing.T) {
	m := twelveRequests(t, 120, 12)
	press(m, tea.KeyDown, 0)
	view(m)
	m.Update(tea.MouseWheelMsg{X: 5, Y: m.yourCall.top + 1, Button: tea.MouseWheelDown})
	view(m)
	if m.yourCall.listScroll != 1 || m.yourCall.detailScroll != 0 {
		t.Fatalf("over the list: list %d detail %d", m.yourCall.listScroll, m.yourCall.detailScroll)
	}
	m.Update(tea.MouseWheelMsg{X: 60, Y: m.yourCall.top + 1, Button: tea.MouseWheelDown})
	view(m)
	if m.yourCall.listScroll != 1 || m.yourCall.detailScroll != 1 {
		t.Fatalf("over the detail: list %d detail %d", m.yourCall.listScroll, m.yourCall.detailScroll)
	}
	// A drag selects nothing.
	m.Update(tea.MouseClickMsg{X: 40, Y: m.yourCall.top, Button: tea.MouseLeft})
	m.Update(tea.MouseMotionMsg{X: 70, Y: m.yourCall.top + 2, Button: tea.MouseLeft})
	m.Update(tea.MouseReleaseMsg{X: 70, Y: m.yourCall.top + 2, Button: tea.MouseLeft})
	if m.sel != nil {
		t.Fatal("a drag selected text")
	}
}

// twelveRequests is a view with twelve questions, each with a long text.
func twelveRequests(t *testing.T, width, height int) *Model {
	t.Helper()
	m, _ := yourCallModel(t)
	m.Update(tea.WindowSizeMsg{Width: width, Height: height})
	for i := range 12 {
		arriveIn(m, "#space", fmt.Sprintf("q%02d", i), "sol", "sol", "@human line one\nline two\nline three\nline four\nline five\n```choices\nQuestion "+fmt.Sprint(i)+"?\n- Yes\n- No\n```", t0.Add(time.Duration(i)*time.Minute))
	}
	m.openYourCall()
	view(m)
	return m
}

// findCell is the cell where text first appears on the drawn screen.
func findCell(m *Model, text string) (int, int, bool) {
	for y, line := range screen(m) {
		if c := strings.Index(line, text); c >= 0 {
			return m.widthMethod.StringWidth(line[:c]), y, true
		}
	}
	return -1, -1, false
}

// A selected request that leaves the list is replaced by the one at its
// place, with no action focused: the next Enter prepares nothing, a press
// before the change releases into nothing, and below the split the list is
// shown again (archyAstra's run: today Enter answered another question).
func TestYourCallSelectedRequestLeaving(t *testing.T) {
	for _, w := range []int{120, 80} {
		for _, gone := range []int{0, 1, 2} {
			t.Run(fmt.Sprintf("%d columns, request %d of 3", w, gone+1), func(t *testing.T) {
				m, _ := yourCallModel(t)
				m.Update(tea.WindowSizeMsg{Width: w, Height: 30})
				for i, ch := range []string{"#space", "#build", "#space"} {
					arriveIn(m, ch, fmt.Sprintf("q%d", i), "sol", "sol", question("human", fmt.Sprintf("Q%d?", i)), t0.Add(time.Duration(i)*time.Minute))
				}
				m.openYourCall()
				view(m)
				for range gone {
					press(m, tea.KeyDown, 0)
				}
				if !m.yourCallSplit() {
					press(m, tea.KeyEnter, 0) // open it
				}
				// A press on its first answer, then its answer arrives from
				// another window.
				x, y, ok := findCell(m, " Yes ")
				if !ok {
					t.Fatalf("no answer on screen:\n%s", view(m))
				}
				m.Update(tea.MouseClickMsg{X: x + 1, Y: y, Button: tea.MouseLeft})
				ch := []string{"#space", "#build", "#space"}[gone]
				m.Update(IncomingMsg{Message: Message{ID: "a", Channel: ch, Account: "mh", Nick: "human", ReplyTo: fmt.Sprintf("q%d", gone), Text: "Yes"}})
				view(m)
				m.Update(tea.MouseReleaseMsg{X: x + 1, Y: y, Button: tea.MouseLeft})
				if !m.yourCallSplit() && (m.yourCall.open || !strings.Contains(view(m), "Enter open")) {
					t.Fatalf("below the split the list is shown:\n%s", view(m))
				}
				press(m, tea.KeyEnter, 0)
				for _, name := range []string{"#space", "#build"} {
					if v := m.views[name]; v.prepared || v.editor.text != "" {
						t.Fatalf("%s got %q", name, v.editor.text)
					}
				}
				want := fmt.Sprintf("q%d", min(gone+1, 2))
				if gone == 2 {
					want = "q1"
				}
				if selectedID(m) != want {
					t.Fatalf("successor %q, want %q", selectedID(m), want)
				}
			})
		}
	}
}

// typeText is typed text, as a terminal reports it.
func typeText(m *Model, s string) {
	for _, r := range s {
		m.Update(tea.KeyPressMsg(tea.Key{Code: r, Text: string(r)}))
	}
}

func TestYourCallStaysOpenWhenNarrowedWhileBusy(t *testing.T) {
	m, log := yourCallScenario(t, 120, 30)
	selectSol5(m)
	m.Update(PeekFrameMsg{Key: lastPeekKey(t, log), Lines: []string{"Allow command?", "> 1. Yes"}, Rows: 12, Cols: 72, CursorRow: 1, CursorVisible: true})
	m.yourCall.action = 0
	press(m, tea.KeyEnter, 0) // Act here
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 30})
	if !m.acting || !m.yourCall.open || !strings.Contains(view(m), "◉ LIVE") {
		t.Fatalf("narrowing while acting: acting %v open %v\n%s", m.acting, m.yourCall.open, view(m))
	}
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	if !m.acting || !strings.Contains(view(m), "│") {
		t.Fatal("widening shows it side by side")
	}

	m, _ = yourCallScenario(t, 120, 30)
	press(m, tea.KeyEnter, 0) // prepared
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 30})
	if !m.yourCall.open || !strings.Contains(view(m), "Tab edits, then Enter") {
		t.Fatalf("narrowing with a prepared answer keeps it open:\n%s", view(m))
	}
}

func TestYourCallDetailShowsTheWholeCleanText(t *testing.T) {
	m, _ := yourCallModel(t)
	text := "@human first line\nsecond \x1b[31mred\x1b[0m line\nthird\nfourth\nfifth line\nsixth and last\n```choices\nGo?\n- Yes\n- No\n```"
	arriveIn(m, "#space", "q", "sol", "sol", text, t0)
	m.openYourCall()
	out := view(m)
	for _, want := range []string{"first line", "fourth", "sixth and last", "Go?"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "@human first") {
		t.Fatalf("the mention of you is not repeated:\n%s", out)
	}
	for _, r := range m.yourCall.detailRows {
		for _, x := range r.runs {
			if strings.ContainsAny(x.Text, "\x1b\x07") {
				t.Fatalf("a control character reached the detail: %q", x.Text)
			}
			if x.Act.Kind != actNone && x.Act.Kind != actYourCall {
				t.Fatalf("a live action in the detail: %+v", x.Act)
			}
		}
	}
}

func TestYourCallAgesAndReportedAt(t *testing.T) {
	now := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		ago  time.Duration
		want string
	}{{-time.Minute, "now"}, {30 * time.Second, "now"}, {7 * time.Minute, "7m"}, {59 * time.Minute, "59m"}, {3 * time.Hour, "3h"}, {50 * time.Hour, "2d"}} {
		if got := requestAge(now, now.Add(-c.ago)); got != c.want {
			t.Errorf("%v ago: %q, want %q", c.ago, got, c.want)
		}
	}
	if requestAge(now, time.Time{}) != "" {
		t.Error("an unknown time has no age")
	}
	m, log := yourCallScenario(t, 120, 30)
	selectSol5(m)
	m.Update(PeekFrameMsg{Key: lastPeekKey(t, log), Lines: []string{"Allow?"}, Rows: 1, Cols: 20})
	out := view(m)
	if !strings.Contains(out, "sol5 needs permission · reported at ") || !strings.Contains(out, "(6m)") || strings.Contains(out, "since") {
		t.Fatalf("reported at:\n%s", out)
	}
	if !strings.Contains(out, "25m") || !strings.Contains(out, "7m") || !strings.Contains(out, "2m") {
		t.Fatalf("an age on every row:\n%s", out)
	}
}

func TestYourCallLongNamesStayApart(t *testing.T) {
	m, _ := yourCallModel(t)
	m.opts.Identities = map[string]Identity{
		"mfe": {Name: "review-frontend", Nick: "review-frontend", Box: true, Agent: "codex"},
		"mbe": {Name: "review-backend", Nick: "review-backend", Box: true, Agent: "codex"},
	}
	now := time.Now()
	m.Update(AgentsMsg{Runtime: map[string]AgentRuntime{
		"mfe": waiting(LaunchIdentity{BoxID: "box-fe", Generation: 1, Holder: "1@2026-11-28T10:00:00Z"}, StateWaitingPermission, now.Add(-3*time.Minute)),
		"mbe": waiting(LaunchIdentity{BoxID: "box-be", Generation: 1, Holder: "2@2026-11-28T10:00:00Z"}, StateWaitingPermission, now.Add(-2*time.Minute)),
	}, At: now})
	m.openYourCall()
	list := strings.Join(listPart(m), "\n")
	fe, be := middleCut(m.widthMethod, "review-frontend", yourCallNameWidth), middleCut(m.widthMethod, "review-backend", yourCallNameWidth)
	if fe == be || !strings.Contains(list, fe) || !strings.Contains(list, be) || !strings.HasSuffix(fe, "end") {
		t.Fatalf("two long names stay apart (%q, %q):\n%s", fe, be, list)
	}
}

func TestYourCallCtrlPSaysWhereThePanelGoes(t *testing.T) {
	m, _ := yourCallScenario(t, 120, 30)
	open := m.rosterOpen
	press(m, 'p', tea.ModCtrl)
	if m.yourCall == nil || m.rosterOpen == open || strings.Contains(screen(m)[m.yourCall.top], "│ ◇") {
		t.Fatal("Ctrl+P toggles the setting and draws no panel")
	}
	want := "stays hidden"
	if m.rosterOpen {
		want = "shows when"
	}
	if !strings.Contains(view(m), want) {
		t.Fatalf("the notice says %q:\n%s", want, view(m))
	}
}

var edgeWidths = []int{20, 39, 40, 59, 60, 79, 80, 99, 100, 120, 200}
var edgeHeights = []int{7, 15, 16, 30, 60}

// Every size of the edge matrix, with a question, a box's screen and Act
// here: the view fills the pane exactly, no line is wider than it, and the
// focused button is on screen when the detail is.
func TestYourCallEdgeMatrix(t *testing.T) {
	for _, w := range edgeWidths {
		for _, h := range edgeHeights {
			t.Run(fmt.Sprintf("%dx%d", w, h), func(t *testing.T) {
				m, log := yourCallScenario(t, w, h)
				check := func(state string, focused string) {
					t.Helper()
					lines := screen(m)
					if len(lines) != h {
						t.Fatalf("%s: %d lines in %d rows", state, len(lines), h)
					}
					for i, l := range strings.Split(m.View().Content, "\n") {
						if n := ansi.StringWidth(l); n > w {
							t.Fatalf("%s: line %d is %d wide:\n%s", state, i, n, view(m))
						}
					}
					if focused != "" && m.yourCallDetailShown() && m.yourCall.height >= 12 && !strings.Contains(view(m), focused) {
						t.Fatalf("%s: focused %q not on screen:\n%s", state, focused, view(m))
					}
				}
				check("question", "")
				if !m.yourCallSplit() {
					press(m, tea.KeyEnter, 0)
				}
				check("question open", " Signed build ")
				selectSol5(m)
				if len(log.started) > 0 {
					m.Update(PeekFrameMsg{Key: lastPeekKey(t, log), Styled: true, Lines: []string{"\x1b[1;33mAllow command?\x1b[0m", "", "  $ git tag -s v0.6.0", "\x1b[7m> 1. Yes\x1b[0m", "  2. No"}, Rows: 12, Cols: 72, CursorRow: 3, CursorVisible: true})
				}
				m.yourCall.action = 0
				check("box", " Act here ")
				press(m, tea.KeyEnter, 0)
				check("acting", "")
				press(m, ']', tea.ModCtrl)
				for range 3 {
					press(m, tea.KeyRight, 0)
				}
				check("after acting", "")
			})
		}
	}
}

// The controls of the S1 review: a successor opened by Enter stays
// unfocused; keyboard focus scrolls into view; explicit back navigation
// returns to the list and gives up live input; a row click leaves Act here
// only when it completes; a narrow detail keeps the whole wait.
func TestYourCallSuccessorStaysUnfocusedWhenOpened(t *testing.T) {
	m, _ := yourCallScenario(t, 80, 30)
	press(m, tea.KeyEnter, 0)
	m.Update(IncomingMsg{Message: Message{ID: "done", Channel: "#build", Account: "mh", Nick: "human", ReplyTo: "q1", Text: "Signed build"}})
	view(m)
	if selectedID(m) != "q2" || m.yourCall.open || m.yourCall.action != -1 {
		t.Fatalf("setup: successor=%s open=%v action=%d", selectedID(m), m.yourCall.open, m.yourCall.action)
	}
	press(m, tea.KeyEnter, 0)
	view(m)
	press(m, tea.KeyEnter, 0)
	if v := m.views["#space"]; v.prepared {
		t.Fatalf("Enter twice after replacement prepared %q for %s; no choice made", v.editor.text, v.replyTo)
	}
}

func TestYourCallKeyboardFocusComesIntoView(t *testing.T) {
	m, _ := yourCallModel(t)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 12})
	arriveIn(m, "#space", "q", "sol", "sol", "@human "+strings.Repeat("Context line\n", 28)+"\n```choices\nAct?\n- First choice\n- Second choice\n```", t0)
	m.openYourCall()
	if _, _, found := findCell(m, " First choice "); !found {
		t.Fatalf("setup: first button missing: %s", view(m))
	}
	for range 36 {
		m.Update(tea.MouseWheelMsg{X: 80, Y: m.yourCall.top + 1, Button: tea.MouseWheelUp})
	}
	if _, _, found := findCell(m, " Second choice "); found {
		t.Fatal("setup: scroll did not leave the answers")
	}
	press(m, tea.KeyTab, 0)
	if _, _, found := findCell(m, " Second choice "); !found {
		o := m.yourCall
		press(m, tea.KeyEnter, 0)
		t.Fatalf("Tab focus row %d, first visible row %d, height %d; Enter prepared %q", o.focusRow, o.detailScroll, o.height, m.views["#space"].editor.text)
	}
}

func TestYourCallEscFromADraftConflictReturnsToTheList(t *testing.T) {
	m, _ := yourCallScenario(t, 80, 30)
	m.within("#build", func() { m.edit(m.editor.insert("keep my draft")) })
	press(m, tea.KeyEnter, 0)
	press(m, tea.KeyEnter, 0)
	if m.yourCall.conflict == nil {
		t.Fatal("setup: expected existing-draft choice")
	}
	press(m, tea.KeyEsc, 0)
	view(m)
	if m.yourCall == nil || m.yourCall.open || m.yourCall.conflict != nil || m.views["#build"].editor.text != "keep my draft" {
		t.Fatalf("Esc: detail open=%v, conflict=%v; existing draft=%q", m.yourCall != nil && m.yourCall.open, m.yourCall != nil && m.yourCall.conflict != nil, m.views["#build"].editor.text)
	}
}

func TestYourCallAllRequestsEndsActHere(t *testing.T) {
	m, log := yourCallScenario(t, 80, 30)
	selectSol5(m)
	press(m, tea.KeyEnter, 0)
	m.Update(PeekFrameMsg{Key: lastPeekKey(t, log), Lines: []string{"Allow command?"}, Rows: 12, Cols: 72, CursorVisible: true})
	press(m, tea.KeyEnter, 0)
	if !m.acting {
		t.Fatal("setup: expected Act here")
	}
	x, y, ok := findCell(m, "All requests")
	if !ok {
		t.Fatalf("setup: back link missing: %s", view(m))
	}
	click(m, x, y)
	view(m)
	typeText(m, "x")
	if m.yourCall.open || m.acting || m.actHold != "" || len(log.inputs) > 0 {
		t.Fatalf("after clicking All requests: detail=%v, acting=%v, hold=%q, forwarded inputs=%d", m.yourCall.open, m.acting, m.actHold, len(log.inputs))
	}
}

func TestYourCallCancelledRowClickKeepsActing(t *testing.T) {
	m, log := yourCallScenario(t, 120, 30)
	selectSol5(m)
	m.Update(PeekFrameMsg{Key: lastPeekKey(t, log), Lines: []string{"Allow command?"}, Rows: 12, Cols: 72, CursorVisible: true})
	press(m, tea.KeyEnter, 0)
	if !m.acting {
		t.Fatal("setup: expected Act here")
	}
	x, y, found := findCell(m, "Which build should I test?")
	if !found {
		t.Fatal("setup: other row missing")
	}
	m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	m.Update(tea.MouseMotionMsg{X: 38, Y: y, Button: tea.MouseLeft})
	m.Update(tea.MouseReleaseMsg{X: 38, Y: y, Button: tea.MouseLeft})
	typeText(m, "x")
	if !m.acting || len(log.inputs) != 1 {
		t.Fatalf("drag away from other row: acting=%v, forwarded inputs=%d, same selected box=%v", m.acting, len(log.inputs), m.yourCall.sel == terminalKey("msol5", launchA))
	}
}

func TestYourCallNarrowDetailKeepsTheWholeWait(t *testing.T) {
	m, _ := yourCallScenario(t, 40, 30)
	id := m.opts.Identities["msol5"]
	id.Name = "release-engineering-windows-qa"
	id.Nick = id.Name
	m.opts.Identities["msol5"] = id
	selectSol5(m)
	press(m, tea.KeyEnter, 0)
	drawn := view(m)
	if !strings.Contains(drawn, id.Name) {
		t.Fatalf("setup: expected the full box name:\n%s", drawn)
	}
	if !strings.Contains(strings.Join(strings.Fields(drawn), " "), "needs permission") {
		t.Errorf("40-column detail loses the wait description:\n%s", drawn)
	}
}

// A button is exactly its drawn cells: its first and last cell run it, the
// cell before and the cell after do not. Side by side and opened below 100.
func TestYourCallButtonIsExactlyItsCells(t *testing.T) {
	for _, w := range []int{120, 80} {
		for _, c := range []struct {
			name string
			dx   func(width int) int
			runs bool
		}{
			{"the cell before", func(int) int { return -1 }, false},
			{"its first cell", func(int) int { return 0 }, true},
			{"its last cell", func(n int) int { return n - 1 }, true},
			{"the cell after", func(n int) int { return n }, false},
		} {
			m, _ := yourCallScenario(t, w, 30)
			if !m.yourCallSplit() {
				press(m, tea.KeyEnter, 0)
			}
			const label = " Nightly "
			x, y, ok := findCell(m, label)
			if !ok {
				t.Fatalf("%d: no button", w)
			}
			at := x + c.dx(m.widthMethod.StringWidth(label))
			m.Update(tea.MouseClickMsg{X: at, Y: y, Button: tea.MouseLeft})
			m.Update(tea.MouseReleaseMsg{X: at, Y: y, Button: tea.MouseLeft})
			if got := m.yourCall.prepared != nil; got != c.runs {
				t.Errorf("%d columns, click on %s of %q: ran %v, want %v", w, c.name, label, got, c.runs)
			}
		}
	}
}

// A held Enter (key repeat) never opens a request and never runs a button:
// the Enter that opened the view may still be down.
func TestYourCallHeldEnterDoesNothing(t *testing.T) {
	held := tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter, IsRepeat: true})
	// Side by side: the first answer is focused; repeats prepare nothing.
	m, _ := yourCallScenario(t, 120, 30)
	m.Update(held)
	m.Update(held)
	if m.yourCall.prepared != nil || m.views["#build"].editor.text != "" {
		t.Fatalf("side by side: a held Enter prepared %q", m.views["#build"].editor.text)
	}
	// The list alone: repeats do not open; after one real Enter opened the
	// request, repeats do not run its first button.
	m, _ = yourCallScenario(t, 80, 30)
	m.Update(held)
	if m.yourCall.open {
		t.Fatal("list alone: a held Enter opened the request")
	}
	press(m, tea.KeyEnter, 0)
	m.Update(held)
	m.Update(held)
	if !m.yourCall.open || m.yourCall.prepared != nil {
		t.Fatalf("opened: open %v, a held Enter prepared %v", m.yourCall.open, m.yourCall.prepared != nil)
	}
}

// Selecting another request shows its detail from the top, whatever the
// wheel did to the detail before.
func TestYourCallDetailStartsAtTheTop(t *testing.T) {
	m := twelveRequests(t, 120, 11) // the detail is taller than the pane, its top shows
	x, y, ok := findCell(m, "line one")
	if !ok {
		t.Fatalf("no detail text:\n%s", view(m))
	}
	for range 4 {
		m.Update(tea.MouseWheelMsg{X: x, Y: y, Button: tea.MouseWheelDown})
	}
	if strings.Contains(view(m), "line one") {
		t.Fatalf("the wheel did not scroll the detail:\n%s", view(m))
	}
	press(m, tea.KeyDown, 0)
	if out := view(m); !strings.Contains(out, "line one") {
		t.Fatalf("the next request's detail does not start at its top:\n%s", out)
	}
}

// The wheel over the list can take the selected request out of view: the
// list follows the selection again only after the next key selects.
func TestYourCallWheelLeavesTheSelection(t *testing.T) {
	m := twelveRequests(t, 120, 12)
	if !strings.Contains(strings.Join(listPart(m), "\n"), "Question 0?") {
		t.Fatalf("the selected request is not in the list:\n%s", view(m))
	}
	for range 10 {
		m.Update(tea.MouseWheelMsg{X: 5, Y: m.yourCall.top + 1, Button: tea.MouseWheelDown})
	}
	if list := strings.Join(listPart(m), "\n"); strings.Contains(list, "Question 0?") {
		t.Fatalf("ten wheel steps down left the selected request in view:\n%s", list)
	}
	press(m, tea.KeyDown, 0)
	if list := strings.Join(listPart(m), "\n"); !strings.Contains(list, "Question 1?") {
		t.Fatalf("after a key the list does not follow the selection:\n%s", list)
	}
}

// Every cell of "‹ All requests" is the link: during Act here a click on the
// arrow or the words returns to the list and keeps typed keys here.
func TestYourCallBackLinkIsArrowAndWords(t *testing.T) {
	for _, width := range []int{40, 80} {
		for _, target := range []string{"‹", "All requests"} {
			t.Run(fmt.Sprintf("%d/%s", width, target), func(t *testing.T) {
				m, log := yourCallScenario(t, width, 30)
				selectSol5(m)
				press(m, tea.KeyEnter, 0)
				m.Update(PeekFrameMsg{Key: lastPeekKey(t, log), Lines: []string{"Allow command?"}, Rows: 12, Cols: 72, CursorVisible: true})
				press(m, tea.KeyEnter, 0)
				if !m.acting {
					t.Fatal("setup: Act here is not active")
				}
				x, y, ok := findCell(m, target)
				if !ok {
					t.Fatalf("missing %q in the rendered view", target)
				}
				click(m, x, y)
				view(m)
				typeText(m, "x")
				if m.yourCall.open || m.acting || len(log.inputs) > 0 {
					t.Fatalf("clicked %q at (%d,%d): detail=%v acting=%v session received %d keystrokes", target, x, y, m.yourCall.open, m.acting, len(log.inputs))
				}
			})
		}
	}
}

// After the wheel moved the detail away from the buttons, each key that moves
// the focus (→, ←, Shift+Tab, Tab) brings the focused button back into view.
func TestYourCallEveryFocusKeyComesIntoView(t *testing.T) {
	for _, k := range []struct {
		name string
		code rune
		mod  tea.KeyMod
	}{{"Right", tea.KeyRight, 0}, {"Left", tea.KeyLeft, 0}, {"Shift+Tab", tea.KeyTab, tea.ModShift}, {"Tab", tea.KeyTab, 0}} {
		m := twelveRequests(t, 120, 11)
		x, y, ok := findCell(m, "line two")
		if !ok {
			t.Fatalf("no detail text:\n%s", view(m))
		}
		for range 6 {
			m.Update(tea.MouseWheelMsg{X: x, Y: y, Button: tea.MouseWheelUp})
		}
		if out := view(m); strings.Contains(out, " Yes ") {
			t.Fatalf("fixture: the wheel did not move the buttons out of view:\n%s", out)
		}
		press(m, k.code, k.mod)
		if out := view(m); !strings.Contains(out, " Yes ") && !strings.Contains(out, " No ") {
			t.Errorf("%s: the focused button is not on screen after the key:\n%s", k.name, out)
		}
	}
}

// Rule 4.1: a question is a message from someone else, with answers, that
// mentions you anywhere; @all and @here mention no one (plan r2 §4).
func TestYourCallMentionAnywhere(t *testing.T) {
	ask := func(text string) string { return text + "\n```choices\nWhich build?\n- Signed\n- Nightly\n```" }
	for _, c := range []struct {
		text   string
		listed bool
	}{
		{ask("@human Which build?"), true},
		{ask("thanks! @human Which build?"), true},
		{ask("Which build, @human?"), true},
		{ask("@agy @human Which build?"), true},
		{ask("@agy and @human Which build?"), true},
		{ask("@human\t@agy Which build?"), true},
		{ask("@all @human Freeze tonight?"), true},
		{ask("the logs are in `@human`'s folder"), true},
		{ask("> @human said so\nWhich build?"), true},
		{ask("@agy Which build?"), false},
		{ask("@all Freeze tonight?"), false},
		{ask("@here Freeze tonight?"), false},
		{ask("mail human@example.com, which build?"), false},
		{"@human FYI, the notes are ready.", false},
	} {
		m, _ := yourCallModel(t)
		arriveIn(m, "#space", "q", "sol", "sol", c.text, t0)
		if got := len(rowIDs(m)) == 1; got != c.listed {
			t.Errorf("%q: listed %v, want %v", c.text, got, c.listed)
		}
	}
	// @all and @here mention no one, even where a saved name would bind
	// "all" to this account.
	n, _ := yourCallModel(t)
	n.opts.Identities = map[string]Identity{"mh": {Name: "all", Nick: "human"}}
	arriveIn(n, "#space", "q", "sol", "sol", ask("@all Freeze tonight?"), t0)
	if got := rowIDs(n); len(got) != 0 {
		t.Fatalf("@all named this account: %v", got)
	}
	// Your own message and one from an unknown account are never listed.
	m, _ := yourCallModel(t)
	m.Update(IncomingMsg{Message: Message{ID: "own", Channel: "#space", Account: "mh", Nick: "human", Text: ask("note to @human"), Time: t0}})
	m.Update(IncomingMsg{Message: Message{ID: "anon", Channel: "#space", Nick: "sol", Text: ask("@human Which?"), Time: t0}})
	if got := rowIDs(m); len(got) != 0 {
		t.Fatalf("listed: %v", got)
	}
}

// Rule 4.6: Dismiss is remembered. A restart (a new model with the host's
// list) keeps it; Dismiss hands one more to the host; another window's
// Dismiss in a write's answer hides here too; a failed write says so and the
// request stays hidden for this run; a reconnect to another room replaces
// the list; a list that could not be read is said once.
func TestYourCallRemembersDismiss(t *testing.T) {
	m, _ := yourCallModel(t)
	var saved []string
	m.opts.YourCall = YourCallOptions{
		Dismissed: []DismissedMessage{{"#space", "q1"}},
		Dismiss: func(channel, id string) tea.Cmd {
			saved = append(saved, channel+"/"+id)
			return nil
		},
		Unavailable: "",
	}
	arriveIn(m, "#space", "q1", "sol", "sol", question("human", "Dismissed before?"), t0)
	arriveIn(m, "#space", "q2", "sol", "sol", question("human", "Still open?"), t0.Add(time.Minute))
	arriveIn(m, "#build", "q3", "sol", "sol", question("human", "Third?"), t0.Add(2*time.Minute))
	if got := rowIDs(m); !slices.Equal(got, []string{"#space/q2", "#build/q3"}) {
		t.Fatalf("after a restart: %v", got)
	}
	m.openYourCall()
	view(m)
	for range 4 {
		press(m, tea.KeyRight, 0) // Yes, No, Write a reply, Open message, Dismiss
	}
	press(m, tea.KeyEnter, 0)
	if !slices.Equal(saved, []string{"#space/q2"}) || slices.Contains(rowIDs(m), "#space/q2") {
		t.Fatalf("Dismiss is handed to the host: %v, rows %v", saved, rowIDs(m))
	}
	m.Update(DismissSavedMsg{Dismissed: []DismissedMessage{{"#space", "q1"}, {"#space", "q2"}, {"#build", "q3"}}})
	if got := rowIDs(m); len(got) != 0 {
		t.Fatalf("another window's Dismiss hides here too: %v", got)
	}
	m.Update(DismissSavedMsg{Err: errors.New("read-only file system")})
	if !strings.Contains(view(m), "Dismissed here; not remembered: read-only file system") {
		t.Fatalf("a failed write says so:\n%s", view(m))
	}
	// A new session for the same room and person keeps this run's list and
	// takes in what another window dismissed meanwhile.
	k, _ := yourCallModel(t)
	k.opts.YourCall = YourCallOptions{Scope: "r\x00mh"}
	arriveIn(k, "#space", "k1", "sol", "sol", question("human", "Kept?"), t0)
	arriveIn(k, "#space", "k2", "sol", "sol", question("human", "Elsewhere?"), t0.Add(time.Minute))
	k.openYourCall()
	view(k)
	for range 4 {
		press(k, tea.KeyRight, 0)
	}
	press(k, tea.KeyEnter, 0) // dismiss k1 here
	k.Update(SessionMsg{Nick: "human", YourCall: &YourCallOptions{Scope: "r\x00mh", Dismissed: []DismissedMessage{{"#space", "k2"}}}})
	if got := rowIDs(k); len(got) != 0 {
		t.Fatalf("the same scope after a reconnect: %v", got)
	}
	// A new session for another room or person replaces the list, and a
	// late write's answer for the old one is not applied.
	m.Update(SessionMsg{Nick: "human", YourCall: &YourCallOptions{Scope: "room2\x00mh", Dismissed: []DismissedMessage{{"#space", "q1"}}}})
	if got := rowIDs(m); !slices.Equal(got, []string{"#space/q2", "#build/q3"}) {
		t.Fatalf("another room's list replaces this one: %v", got)
	}
	m.Update(DismissSavedMsg{Scope: "", Dismissed: []DismissedMessage{{"#space", "q2"}, {"#build", "q3"}}})
	if got := rowIDs(m); !slices.Equal(got, []string{"#space/q2", "#build/q3"}) {
		t.Fatalf("a late answer for the old room was applied: %v", got)
	}
	// One that cannot be read starts empty and says why.
	m.Update(SessionMsg{Nick: "human", YourCall: &YourCallOptions{Scope: "room3\x00mh", Unavailable: "unexpected end of JSON input"}})
	if got := rowIDs(m); len(got) != 3 || !strings.Contains(view(m), "Earlier dismissals are not remembered: unexpected end of JSON input") {
		t.Fatalf("an unreadable list keeps nothing of the old one: %v\n%s", got, view(m))
	}

	u, _ := yourCallModel(t)
	u.opts.YourCall = YourCallOptions{Unavailable: "permission denied"}
	u.openYourCall()
	if !strings.Contains(view(u), "Earlier dismissals are not remembered: permission denied") {
		t.Fatalf("said on opening:\n%s", view(u))
	}
	press(u, tea.KeyEscape, 0)
	u.openYourCall()
	if strings.Contains(view(u), "not remembered") {
		t.Fatal("said once")
	}
}

// Rule 4.7: boxes first, then questions, each oldest first, under BOXES and
// QUESTIONS headings shown only for a group that has rows. A heading cannot
// be selected; ↑↓ cross from one group to the other; a box arriving keeps
// the selected question.
func TestYourCallBoxesFirst(t *testing.T) {
	for _, w := range []int{120, 80} {
		m, _ := yourCallScenario(t, w, 30)
		var order []string
		rows, _ := m.yourCallRows()
		for _, r := range rows {
			if r.wait != nil {
				order = append(order, r.wait.account)
			} else {
				order = append(order, r.key.id)
			}
		}
		if !slices.Equal(order, []string{"msol5", "msol7", "q1", "q2"}) {
			t.Fatalf("%d columns: order %v", w, order)
		}
		list := strings.Join(listPart(m), "\n")
		boxes, questions := strings.Index(list, "BOXES 2"), strings.Index(list, "QUESTIONS 2")
		if boxes < 0 || questions < boxes || strings.Index(list, "sol7") > questions || strings.Index(list, "agy") < questions {
			t.Fatalf("%d columns: headings:\n%s", w, list)
		}
		// A click on a heading selects nothing.
		x, y, _ := findCell(m, "BOXES")
		click(m, x, y)
		if selectedID(m) != "q1" || m.yourCall.open {
			t.Fatalf("%d columns: a heading was selectable", w)
		}
		press(m, tea.KeyUp, 0) // q1 → sol7, across the groups
		if sel := m.yourCall.sel; sel != terminalKey("msol7", launchSol7) {
			t.Fatalf("%d columns: ↑ from the first question: %v", w, sel)
		}
		press(m, tea.KeyDown, 0)
		if selectedID(m) != "q1" {
			t.Fatalf("%d columns: ↓ from the last box: %q", w, selectedID(m))
		}
		// A new box arriving keeps the selected question.
		now := time.Now()
		m.opts.Identities["msol9"] = Identity{Name: "sol9", Nick: "sol9", Box: true, Agent: "codex"}
		m.Update(AgentsMsg{Runtime: map[string]AgentRuntime{
			"msol5": waiting(launchA, StateWaitingPermission, now.Add(-6*time.Minute)),
			"msol7": waiting(launchSol7, StateWaitingInput, now.Add(-2*time.Minute)),
			"msol9": waiting(LaunchIdentity{BoxID: "box-sol9", Generation: 1, Holder: "9@2026-11-28T10:00:00Z"}, StateWaitingDialog, now),
		}, At: now})
		if selectedID(m) != "q1" || !strings.Contains(strings.Join(listPart(m), "\n"), "BOXES 3") {
			t.Fatalf("%d columns: a new box moved the selection to %q", w, selectedID(m))
		}
	}
	// One group alone has its heading only.
	q, _ := yourCallModel(t)
	arriveIn(q, "#space", "q", "sol", "sol", question("human", "Go?"), t0)
	q.openYourCall()
	if list := strings.Join(listPart(q), "\n"); !strings.Contains(list, "QUESTIONS 1") || strings.Contains(list, "BOXES") {
		t.Fatalf("questions only:\n%s", list)
	}
	b, _ := peekModel(t)
	b.openYourCall()
	if list := strings.Join(listPart(b), "\n"); !strings.Contains(list, "BOXES 1") || strings.Contains(list, "QUESTIONS") {
		t.Fatalf("boxes only:\n%s", list)
	}
}

// A new session's account replaces the old one for mentions too: after a
// reconnect as another person, a question to that person is listed and one
// to the earlier person no longer is.
func TestYourCallSessionSwitchesTheAccount(t *testing.T) {
	m, _ := yourCallModel(t)
	m.Update(SessionMsg{Nick: "bob", Identities: map[string]Identity{"mb": {Name: "bob", Nick: "bob"}}, Account: "mb", YourCall: &YourCallOptions{Scope: "r\x00mb"}})
	arriveIn(m, "#space", "b", "sol", "sol", question("bob", "For Bob?"), t0)
	arriveIn(m, "#space", "h", "sol", "sol", question("human", "For the earlier person?"), t0)
	if got := rowIDs(m); !slices.Equal(got, []string{"#space/b"}) {
		t.Fatalf("rows after the switch: %v", got)
	}
}

// After a change of room, questions loaded under the earlier room are no
// request: they stay in their channel but leave Your call; the new room's
// questions are listed. The same room under another account keeps them.
func TestYourCallEarlierRoomQuestionsLeave(t *testing.T) {
	m, _ := yourCallModel(t)
	m.opts.YourCall = YourCallOptions{Scope: "A\x00mh", Room: "A"}
	arriveIn(m, "#space", "old", "sol", "sol", question("human", "From room A?"), t0)
	m.Update(SessionMsg{Nick: "human", YourCall: &YourCallOptions{Scope: "A\x00mo", Room: "A"}})
	if got := rowIDs(m); !slices.Equal(got, []string{"#space/old"}) {
		t.Fatalf("the same room keeps its questions: %v", got)
	}
	m.Update(SessionMsg{Nick: "human", YourCall: &YourCallOptions{Scope: "B\x00mh", Room: "B"}})
	arriveIn(m, "#space", "new", "sol", "sol", question("human", "From room B?"), t0.Add(time.Minute))
	if got := rowIDs(m); !slices.Equal(got, []string{"#space/new"}) {
		t.Fatalf("after the change of room: %v", got)
	}
}

var outsideLaunchA = LaunchIdentity{Generation: 3, Holder: "5@2026-11-29T10:00:00Z", Box: "builder", Disk: strings.Repeat("d", 32)}

// outsideModel has sol5 in the room and builder outside it, both waiting.
func outsideModel(t *testing.T) (*Model, *peekLog, *[]AttachTarget, *[]string) {
	t.Helper()
	m, log := peekModel(t)
	var attached []AttachTarget
	var resolved []string
	m.opts.Attach = func(t AttachTarget) tea.Cmd { attached = append(attached, t); return nil }
	m.opts.ResolveBox = func(box, _ string) tea.Cmd {
		resolved = append(resolved, box)
		return func() tea.Msg {
			return AttachTargetMsg{Target: AttachTarget{Box: box, State: "running", Running: outsideLaunchA}}
		}
	}
	now := time.Now()
	m.Update(AgentsMsg{Runtime: map[string]AgentRuntime{"msol5": waiting(launchA, StateWaitingPermission, now)},
		Outside: map[string]AgentRuntime{"builder": waiting(outsideLaunchA, StateWaitingInput, now.Add(-time.Minute))}, At: now})
	m.openYourCall()
	m.Update(tea.KeyPressMsg(tea.Key{})) // any update syncs the screen
	view(m)
	return m, log, &attached, &resolved
}

// Rule 4.4: a box outside the room is listed "not in chat", by its exact
// session, and its screen, Act here and Full session name that session.
func TestYourCallListsBoxesOutsideTheRoom(t *testing.T) {
	m, log, attached, resolved := outsideModel(t)
	rows, _ := m.yourCallRows()
	if len(rows) != 2 || rows[0].wait == nil || !rows[0].wait.outside() || rows[0].wait.launch != outsideLaunchA {
		t.Fatalf("rows: %+v", rows)
	}
	if list := strings.Join(listPart(m), "\n"); !strings.Contains(list, "builder") || !strings.Contains(list, "not in chat") {
		t.Fatalf("the list row says not in chat:\n%s", list)
	}
	if out := view(m); !strings.Contains(out, "· not in chat") {
		t.Fatalf("the detail header says not in chat:\n%s", out)
	}
	// Its screen names the exact session, not a member.
	if len(log.started) == 0 || log.started[len(log.started)-1].Launch != outsideLaunchA || log.started[len(log.started)-1].Account != "" {
		t.Fatalf("peek: %+v", log.started)
	}
	m.Update(PeekFrameMsg{Key: lastPeekKey(t, log), Lines: []string{"Name the build?"}, Rows: 1, Cols: 20})
	if !strings.Contains(view(m), "builder's screen") {
		t.Fatalf("the screen is builder's:\n%s", view(m))
	}
	// Full session: the box is read again, then the exact form opens.
	m.yourCall.action = len(m.yourCall.actions(rows[0])) - 1
	_, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	for cmd != nil {
		_, cmd = m.Update(cmd())
	}
	if !slices.Equal(*resolved, []string{"builder"}) || len(*attached) != 1 || (*attached)[0].Disk != outsideLaunchA.Disk ||
		(*attached)[0].Holder != outsideLaunchA.Holder || (*attached)[0].Box != "builder" {
		t.Fatalf("resolved %v attached %+v", *resolved, *attached)
	}
}

// The host's lookup names the session running now: another launch under
// the same name opens nothing.
func TestYourCallOutsideReplacementOpensNothing(t *testing.T) {
	m, _, attached, _ := outsideModel(t)
	other := outsideLaunchA
	other.Holder = "6@2026-11-29T11:00:00Z"
	m.opts.ResolveBox = func(box, _ string) tea.Cmd {
		return func() tea.Msg {
			return AttachTargetMsg{Target: AttachTarget{Box: box, State: "running", Running: other}}
		}
	}
	rows, _ := m.yourCallRows()
	cmd := m.runYourCall(rows[0], "attach")
	for cmd != nil {
		_, cmd = m.Update(cmd())
	}
	if len(*attached) != 0 || !strings.Contains(view(m), "This session changed") {
		t.Fatalf("a replacement opened: %+v", *attached)
	}
	// The same launch answered from another disk opens nothing either.
	moved := outsideLaunchA
	moved.Disk = strings.Repeat("e", 32)
	m.opts.ResolveBox = func(box, _ string) tea.Cmd {
		return func() tea.Msg {
			return AttachTargetMsg{Target: AttachTarget{Box: box, State: "running", Running: moved}}
		}
	}
	cmd = m.runYourCall(rows[0], "attach")
	for cmd != nil {
		_, cmd = m.Update(cmd())
	}
	if len(*attached) != 0 {
		t.Fatalf("another disk opened: %+v", *attached)
	}
	// A replacement in the next read is another row; the old one is gone.
	now := time.Now()
	m.Update(AgentsMsg{Runtime: map[string]AgentRuntime{}, Outside: map[string]AgentRuntime{"builder": waiting(other, StateWaitingInput, now)}, At: now})
	rows, _ = m.yourCallRows()
	if len(rows) != 1 || rows[0].wait.launch != other || rows[0].key == terminalKey("", outsideLaunchA) {
		t.Fatalf("after the replacement: %+v", rows)
	}
}

// The evidence ages as a member's does: a missed report on the same launch
// keeps the wait and its read time; a working report clears it; a failed
// read greys it at once.
func TestYourCallOutsideEvidence(t *testing.T) {
	m, _, _, _ := outsideModel(t)
	now := time.Now()
	missed := AgentRuntime{Launch: outsideLaunchA, Unread: true}
	m.Update(AgentsMsg{Runtime: map[string]AgentRuntime{}, Outside: map[string]AgentRuntime{"builder": missed}, At: now.Add(time.Minute)})
	if rows, _ := m.yourCallRows(); len(rows) != 1 || rows[0].wait.state.Kind != StateWaitingInput || rows[0].wait.unavailable {
		t.Fatalf("a missed report keeps the wait: %+v", rows)
	}
	m.Update(AgentsMsg{Err: errors.New("inventory unavailable")})
	if rows, _ := m.yourCallRows(); len(rows) != 1 || !rows[0].wait.unavailable {
		t.Fatalf("a failed read greys it at once: %+v", rows)
	}
	if out := view(m); !strings.Contains(out, "status unavailable · not in chat") {
		t.Fatalf("a greyed box still says it is not in the chat:\n%s", out)
	}
	m.Update(AgentsMsg{Runtime: map[string]AgentRuntime{}, Outside: map[string]AgentRuntime{"builder": waiting(outsideLaunchA, StateWorking, now)}, At: now})
	if rows, _ := m.yourCallRows(); len(rows) != 0 {
		t.Fatalf("a working report clears it: %+v", rows)
	}
}

// A member that leaves the room while acting ends Act here, and the hold
// says where its row went; nothing switches to that row by itself.
func TestYourCallLeavingTheRoomWhileActing(t *testing.T) {
	m, log := livePeekModelAt(t, 120, 30)
	m.yourCall.action = 0
	press(m, tea.KeyEnter, 0) // Act here on sol5
	if !m.acting {
		t.Fatal("setup: not acting")
	}
	now := time.Now()
	left := LaunchIdentity{BoxID: launchA.BoxID, Generation: launchA.Generation, Holder: launchA.Holder, Box: "sol5", Disk: strings.Repeat("d", 32)}
	m.Update(AgentsMsg{Runtime: map[string]AgentRuntime{}, Outside: map[string]AgentRuntime{"sol5": waiting(left, StateWaitingPermission, now)}, At: now})
	if m.acting || !strings.Contains(m.actHold, "left the chat") || len(log.inputs) != 0 {
		t.Fatalf("acting %v hold %q", m.acting, m.actHold)
	}
}

// Equal times keep a stable order: members by account, then the boxes
// outside the room by name (two boxes on one account included).
func TestYourCallOutsideTiesByName(t *testing.T) {
	m, _ := peekModel(t)
	at := time.Now().Add(-time.Minute)
	zeta, alpha := outsideLaunchA, outsideLaunchA
	zeta.Box, alpha.Box = "zeta", "alpha"
	m.Update(AgentsMsg{Runtime: map[string]AgentRuntime{"msol5": waiting(launchA, StateWaitingPermission, at)},
		Outside: map[string]AgentRuntime{"zeta": waiting(zeta, StateWaitingInput, at), "alpha": waiting(alpha, StateWaitingInput, at)}, At: time.Now()})
	for range 3 {
		rows, _ := m.yourCallRows()
		var got []string
		for _, r := range rows {
			got = append(got, r.wait.name)
		}
		if !slices.Equal(got, []string{"sol5", "alpha", "zeta"}) {
			t.Fatalf("order: %v", got)
		}
	}
}

// The roster may say a member left before the next box read: Act here
// ends with no key sent, and the hold says it left, in both orders
// (archyAstra's S3 control).
func TestYourCallRosterSaysTheMemberLeft(t *testing.T) {
	m, log := livePeekModelAt(t, 120, 30)
	m.yourCall.action = 0
	press(m, tea.KeyEnter, 0)
	if !m.acting {
		t.Fatal("setup")
	}
	ids := maps.Clone(m.opts.Identities)
	delete(ids, "msol5")
	m.Update(CatalogMsg{Generation: m.catalogGeneration + 1, Applied: true, Identities: ids})
	hold := m.actHold
	at := time.Now()
	launch := launchA
	launch.Box, launch.Disk = "sol5", strings.Repeat("d", 32)
	m.Update(AgentsMsg{Runtime: map[string]AgentRuntime{}, Outside: map[string]AgentRuntime{"sol5": waiting(launch, StateWaitingPermission, at)}, At: at})
	if m.acting || len(log.inputs) != 0 || !strings.Contains(hold, "left the chat") || !strings.Contains(m.actHold, "left the chat") {
		t.Fatalf("after the roster %q; after the read %q; acting=%t, inputs=%d", hold, m.actHold, m.acting, len(log.inputs))
	}
}

// A Full session lookup that could not check the box says why; nothing
// opens (archyAstra's S3 control). Its lookup names the row's disk.
func TestYourCallOutsideLookupFailureIsSaid(t *testing.T) {
	m, _, opened, _ := outsideModel(t)
	var disks []string
	m.opts.ResolveBox = func(_, disk string) tea.Cmd {
		disks = append(disks, disk)
		return func() tea.Msg { return AttachTargetMsg{Err: errors.New("box inventory unavailable")} }
	}
	rows, _ := m.yourCallRows()
	cmd := m.runYourCall(rows[0], "attach")
	for cmd != nil {
		_, cmd = m.Update(cmd())
	}
	if len(*opened) != 0 || !strings.Contains(m.notice, "Could not check builder: box inventory unavailable") || strings.Contains(m.notice, "changed") {
		t.Fatalf("opened=%d notice=%q", len(*opened), m.notice)
	}
	if !slices.Equal(disks, []string{outsideLaunchA.Disk}) {
		t.Fatalf("the lookup's disk: %v", disks)
	}
}

// Offered with the S3 review (archyFable): rules for boxes outside the
// room that were right in the code and held by no test.

// A box outside the room is listed only from its own report and only with a
// proven running session, as a member is.
func TestYourCallOutsideListingNeedsAReportAndASession(t *testing.T) {
	now := time.Now()
	fromActivity := waiting(outsideLaunchA, StateWaitingInput, now)
	fromActivity.State.Source = SourceActivity
	noSession := waiting(LaunchIdentity{Box: "builder", Disk: outsideLaunchA.Disk}, StateWaitingInput, now)
	for name, rt := range map[string]AgentRuntime{"a wait seen from activity alone": fromActivity, "a wait with no proven session": noSession} {
		m, _, _, _ := outsideModel(t)
		m.Update(AgentsMsg{Runtime: map[string]AgentRuntime{}, Outside: map[string]AgentRuntime{"builder": rt}, At: now})
		if rows, _ := m.yourCallRows(); len(rows) != 0 {
			t.Errorf("%s is listed: %+v", name, rows[0].wait)
		}
	}
}

// The host's check must answer for the box the person chose: an answer that
// names another box, with the same disk, launch and holder, opens nothing.
func TestYourCallOutsideAnswerForAnotherBoxOpensNothing(t *testing.T) {
	m, _, attached, _ := outsideModel(t)
	other := outsideLaunchA
	other.Box = "builder2"
	m.opts.ResolveBox = func(string, string) tea.Cmd {
		return func() tea.Msg {
			return AttachTargetMsg{Target: AttachTarget{Box: "builder2", State: "running", Running: other}}
		}
	}
	rows, _ := m.yourCallRows()
	cmd := m.runYourCall(rows[0], "attach")
	for cmd != nil {
		_, cmd = m.Update(cmd())
	}
	if len(*attached) != 0 {
		t.Fatalf("an answer for another box opened: %+v", *attached)
	}
}

// A new chat session forgets the boxes read under the earlier one, in and
// outside the room.
func TestYourCallNewSessionForgetsTheBoxesOutside(t *testing.T) {
	m, _, _, _ := outsideModel(t)
	m.Update(SessionMsg{Nick: "human"})
	if rows, _ := m.yourCallRows(); len(rows) != 0 || len(m.outside) != 0 {
		t.Fatalf("after a new session: %d rows, %d boxes outside kept", len(rows), len(m.outside))
	}
}
