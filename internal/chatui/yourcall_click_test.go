package chatui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// A click on another list row while a reply prepared here waits selects that
// row, as ↑/↓ do: the reply stays prepared, inert, in its channel. A click on
// the prepared request's own actions stays inert, as Enter does.
func TestYourCallClickAnotherRowWhilePrepared(t *testing.T) {
	m, _ := yourCallModel(t)
	arriveIn(m, "#build", "b", "sol", "sol", question("human", "Build?"), t0)
	arriveIn(m, "#space", "s", "sol", "sol", question("human", "Space?"), t0.Add(time.Minute))
	m.openYourCall()
	view(m)
	press(m, tea.KeyEnter, 0) // prepares Yes for Build?
	if m.yourCall.prepared == nil || m.yourCall.sel.id != "b" {
		t.Fatalf("nothing prepared: %+v", m.yourCall)
	}
	x, y := screenCell(t, m, "Dismiss")
	click(m, x, y)
	if m.yourCall.prepared == nil || len(rowIDs(m)) != 2 {
		t.Fatalf("a click on the prepared request's Dismiss acted: %v %v", m.yourCall.prepared, rowIDs(m))
	}
	x, y = screenCell(t, m, "Space?")
	click(m, x, y)
	if m.yourCall.sel.id != "s" || m.yourCall.prepared != nil {
		t.Fatalf("the click did not select the other row: sel %v prepared %v", m.yourCall.sel, m.yourCall.prepared)
	}
	if v := m.views["#build"]; !v.prepared || v.editor.text != "Yes" {
		t.Fatalf("the prepared reply left its channel: %v %q", v.prepared, v.editor.text)
	}
	if !strings.Contains(m.notice, "stays prepared in #build") {
		t.Fatalf("notice %q", m.notice)
	}
}

// Below the split the other request is not on screen beside the prepared
// one: the link back to the list works while the reply waits, then a click
// selects the other request. Nothing is sent and the reply stays prepared.
func TestYourCallPreparedBackToListBelowTheSplit(t *testing.T) {
	m, sends := yourCallModel(t)
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 24})
	arriveIn(m, "#build", "b", "sol", "sol", question("human", "Build?"), t0)
	arriveIn(m, "#space", "s", "sol", "sol", question("human", "Space?"), t0.Add(time.Minute))
	m.openYourCall()
	x, y := screenCell(t, m, "Build?")
	click(m, x, y)
	x, y = screenCell(t, m, "Yes")
	click(m, x, y)
	if m.yourCall.prepared == nil || !m.yourCall.open {
		t.Fatal("Build? is not prepared and open")
	}
	x, y = screenCell(t, m, "All requests")
	click(m, x, y)
	if m.yourCall.open || m.yourCall.prepared != nil || !strings.Contains(m.notice, "stays prepared in #build") {
		t.Fatalf("the link: open %v, prepared %v, notice %q", m.yourCall.open, m.yourCall.prepared, m.notice)
	}
	// An ordinary list: Enter opens the selected request, and a letter does
	// nothing to the reply.
	press(m, tea.KeyEnter, 0)
	if !m.yourCall.open {
		t.Fatal("Enter in the list did not open the request")
	}
	press(m, tea.KeyEscape, 0)
	m.Update(tea.KeyPressMsg(tea.Key{Code: 'x', Text: "x"}))
	if v := m.views["#build"]; m.yourCall == nil || v.editor.text != "Yes" {
		t.Fatalf("a letter reached the reply: %q", v.editor.text)
	}
	x, y = screenCell(t, m, "Space?")
	click(m, x, y)
	if v := m.views["#build"]; m.yourCall.sel.id != "s" || !v.prepared || v.editor.text != "Yes" || len(*sends) != 0 {
		t.Fatalf("selection %s, reply %v %q, sends %d", m.yourCall.sel.id, v.prepared, v.editor.text, len(*sends))
	}
}

// The commonest sequence around the kept scan: the pointer moves onto
// Dismiss (motion keeps the scan), then clicks it; the click scans afresh.
// archyFable's review test for r2.
func TestYourCallMotionThenClickDismiss(t *testing.T) {
	m, _ := yourCallModel(t)
	arriveIn(m, "#build", "b", "sol", "sol", question("human", "Build?"), t0)
	arriveIn(m, "#space", "s", "sol", "sol", question("human", "Space?"), t0.Add(time.Minute))
	m.openYourCall()
	view(m)
	x, y := screenCell(t, m, "Dismiss")
	for i := 3; i >= 0; i-- {
		m.Update(tea.MouseMotionMsg{X: x + i, Y: y})
		view(m)
	}
	if m.yourCallKept == nil {
		t.Fatal("control: no scan is kept after motion")
	}
	click(m, x, y)
	if strings.Contains(view(m), "Build?") || len(rowIDs(m)) != 1 {
		t.Fatalf("the dismissed request is still listed after the click: %v", rowIDs(m))
	}
}

// A request that takes the place of one that left has no action focused:
// the footer offers choosing one, not "Enter run", until one is chosen.
func TestYourCallFooterWithNoActionFocused(t *testing.T) {
	for _, gap := range []bool{false, true} {
		m, attached, _ := terminalModel(t)
		now := time.Now()
		m.Update(AgentsMsg{Runtime: map[string]AgentRuntime{"msol5": waiting(launchA, StateWaitingPermission, now)}, At: now})
		m.openYourCall()
		view(m)
		if gap {
			m.Update(AgentsMsg{Runtime: map[string]AgentRuntime{}, At: now})
			view(m)
		}
		m.Update(AgentsMsg{Runtime: map[string]AgentRuntime{"msol5": waiting(launchB, StateWaitingPermission, now)}, At: now})
		footer := footerText(m)
		if m.yourCall.action != -1 || strings.Contains(footer, "Enterrun") || !strings.Contains(footer, "←→action") {
			t.Fatalf("gap %v: action %d, footer %q", gap, m.yourCall.action, footer)
		}
		press(m, tea.KeyEnter, 0)
		if len(*attached) != 0 || strings.Contains(footerText(m), "Enterrun") {
			t.Fatalf("gap %v: Enter with no action focused", gap)
		}
		press(m, tea.KeyRight, 0)
		if footer := footerText(m); !strings.Contains(footer, "Enterrun") {
			t.Fatalf("gap %v: an action is focused but the footer is %q", gap, footer)
		}
	}
}

func footerText(m *Model) string {
	ls := strings.Split(view(m), "\n")
	return squeezed(ls[len(ls)-1])
}

// The last View's scan is reused only while pointer motion or screen frames
// follow it; any other event, and opening or closing the view, scans
// afresh. A change made behind the model's back (here a Dismiss written
// directly) shows which scan a draw used.
func TestYourCallKeptScanOnlyAcrossInertEvents(t *testing.T) {
	for _, tc := range []struct {
		name  string
		inert tea.Msg
		next  func(m *Model)
	}{
		{"motion then a key", tea.MouseMotionMsg{X: 3, Y: 3}, func(m *Model) { press(m, tea.KeyUp, 0) }},
		{"screen frame then a message", PeekFrameMsg{Key: "none"}, func(m *Model) {
			arriveIn(m, "#space", "x", "sol", "sol", "noted", t0.Add(time.Hour))
		}},
		{"motion then reopening", tea.MouseMotionMsg{X: 4, Y: 4}, func(m *Model) { m.closeYourCall(); m.openYourCall() }},
	} {
		m, _ := yourCallModel(t)
		m.opts.Peek = func(PeekRequest) PeekHandle { return scanHandle{} }
		arriveIn(m, "#build", "b", "sol", "sol", question("human", "Build?"), t0)
		m.openYourCall()
		if !strings.Contains(view(m), "Build?") {
			t.Fatalf("%s: the question is not listed", tc.name)
		}
		m.seedDismissed()
		m.yourCallDismissed[questionKey{"#build", "b"}] = true
		m.Update(tc.inert)
		if !strings.Contains(view(m), "Build?") {
			t.Fatalf("%s: an inert event scanned afresh", tc.name)
		}
		tc.next(m)
		if strings.Contains(view(m), "Build?") {
			t.Fatalf("%s: a scan was reused after an event that may change it", tc.name)
		}
	}
}
