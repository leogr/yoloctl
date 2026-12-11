package chatui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

func TestYourCallClickAnotherRowWhileAnswerIsPending(t *testing.T) {
	m, sends := yourCallModel(t)
	arriveIn(m, "#build", "b", "sol", "sol", question("human", "Build?"), t0)
	arriveIn(m, "#space", "s", "sol", "sol", question("human", "Space?"), t0.Add(time.Minute))
	m.openYourCall()
	x, y := screenCell(t, m, " Yes ")
	click(m, x+1, y)
	x, y = screenCell(t, m, "Space?")
	click(m, x, y)
	x, y = screenCell(t, m, " Yes ")
	click(m, x+1, y)
	if m.yourCall.sel.id != "s" || len(*sends) != 1 || m.views["#space"].editor.text != "" ||
		!strings.Contains(m.notice, "unresolved") {
		t.Fatalf("selection or pending send changed: selection %s, sends %+v, notice %q", m.yourCall.sel.id, *sends, m.notice)
	}
}

// The commonest sequence around the kept scan: the pointer moves onto
// Close (motion keeps the scan), then clicks it; the click scans afresh and
// closes the request it shows. archyFable's review test for r2.
func TestYourCallMotionThenClickClose(t *testing.T) {
	m, sends := yourCallModel(t)
	arriveIn(m, "#build", "b", "sol", "sol", question("human", "Build?"), t0)
	arriveIn(m, "#space", "s", "sol", "sol", question("human", "Space?"), t0.Add(time.Minute))
	m.openYourCall()
	view(m)
	x, y := screenCell(t, m, "Close")
	for i := 3; i >= 0; i-- {
		m.Update(tea.MouseMotionMsg{X: x + i, Y: y})
		view(m)
	}
	if m.yourCallKept == nil {
		t.Fatal("control: no scan is kept after motion")
	}
	runCmd(click(m, x, y))
	if len(*sends) != 1 || (*sends)[0].ReplyTo != "b" || (*sends)[0].Text != closeMarkText("ack", refFor("b")) {
		t.Fatalf("the click did not close the request it showed: %+v", *sends)
	}
	out := (*sends)[0]
	m.Update(IncomingMsg{Message: Message{ID: "c", ClientID: out.ID, Channel: out.Channel, Account: "mh", Nick: "human", ReplyTo: out.ReplyTo, Text: out.Text}})
	if strings.Contains(view(m), "Build?") || len(rowIDs(m)) != 1 {
		t.Fatalf("the closed request is still listed after its echo: %v", rowIDs(m))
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
// afresh. A change made behind the model's back (here a close remembered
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
		m.noteClose(questionKey{"#build", "b"}, closeWitness{id: "close-b", at: time.Now()}, nil)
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
