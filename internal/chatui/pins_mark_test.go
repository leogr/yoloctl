package chatui

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/chatstream"
)

// headerAt is the screen row of the message's header and the column right
// after its runs as drawn (the hover mark's gap starts there).
func headerAt(t *testing.T, m *Model, key string) (y, end int) {
	t.Helper()
	m.View()
	for i, row := range m.lastTranscript {
		if row.key == key && row.kind == rowHeader {
			return m.layout.bodyTop + i - m.scroll, m.layout.transcriptX + runsWidth(m.widthMethod, row.runs)
		}
	}
	t.Fatalf("no header for %s", key)
	return 0, 0
}

// headerLine is the drawn header row of the message, as plain text.
func headerLine(t *testing.T, m *Model, key string) string {
	t.Helper()
	y, _ := headerAt(t, m, key)
	lines := strings.Split(ansi.Strip(m.View().Content), "\n")
	return lines[y]
}

// drawnHeader is the message's header row as drawn now, hover included.
func drawnHeader(t *testing.T, m *Model, key string) []run {
	t.Helper()
	m.View()
	for _, row := range m.lastTranscript {
		if row.key == key && row.kind == rowHeader {
			return m.hoverRow(row)
		}
	}
	t.Fatalf("no header for %s", key)
	return nil
}

// markRun is the drawn mark of the header, if any.
func markRun(runs []run) (run, bool) {
	for _, r := range runs {
		if r.Act.Kind == actPin {
			return r, true
		}
	}
	return run{}, false
}

func twoPinRows(m *Model) (pinned, plain IncomingMsg) {
	pinned = pinHistoryRow(firstPin, 4, true)
	plain = pinHistoryRow(secondPin, 4, false)
	m.Update(pinned)
	m.Update(plain)
	return pinned, plain
}

// A pinned message shows ⊡ after its time, always and for everyone; the
// words "▴ Pinned" are gone.
func TestAPinnedMessageShowsItsMarkForEveryone(t *testing.T) {
	for _, op := range []bool{false, true} {
		m, _ := pinsView(true, op)
		pinned, plain := twoPinRows(m)
		line := headerLine(t, m, messageKey(pinned.Message))
		if !strings.Contains(line, "  "+pinMark) || strings.Contains(line, "Pinned") {
			t.Fatalf("op=%v pinned header %q", op, line)
		}
		runs := drawnHeader(t, m, messageKey(pinned.Message))
		clock := pinned.Message.Time.Local().Format("15:04")
		at := slices.IndexFunc(runs, func(r run) bool { return strings.Contains(r.Text, clock) })
		mark := slices.IndexFunc(runs, func(r run) bool { return r.Act.Kind == actPin })
		if at < 0 || mark < at {
			t.Fatalf("the mark is not after the time %s: %+v", clock, runs)
		}
		if line := headerLine(t, m, messageKey(plain.Message)); strings.Contains(line, pinMark) {
			t.Fatalf("op=%v an unpinned message shows the mark with no pointer: %q", op, line)
		}
	}
}

// The pointer on a message that is not pinned shows the blue ⊡ to a channel
// operator only; it goes with the pointer.
func TestThePointerShowsTheBlueMarkToOperatorsOnly(t *testing.T) {
	for _, op := range []bool{false, true} {
		m, _ := pinsView(true, op)
		_, plain := twoPinRows(m)
		key := messageKey(plain.Message)
		y, end := headerAt(t, m, key)
		move(m, end-1, y)
		line := headerLine(t, m, key)
		if strings.Contains(line, pinMark) != op {
			t.Fatalf("op=%v pointer on the message: %q", op, line)
		}
		// Anywhere on the message, its body included.
		move(m, end-1, y+1)
		if strings.Contains(headerLine(t, m, key), pinMark) != op {
			t.Fatalf("op=%v pointer on the body: %q", op, headerLine(t, m, key))
		}
		move(m, 0, 0)
		if strings.Contains(headerLine(t, m, key), pinMark) {
			t.Fatalf("op=%v the mark stayed after the pointer left", op)
		}
	}
}

// A click on the mark pins or unpins with the room's confirmation; a member
// who clicks a pinned message's mark gets the Pinned list.
func TestAClickOnTheMarkPinsUnpinsOrOpensPinned(t *testing.T) {
	m, requests := pinsView(true, true)
	pinned, plain := twoPinRows(m)
	*requests = nil
	key := messageKey(plain.Message)
	y, end := headerAt(t, m, key)
	move(m, end-1, y)
	runCmd(click(m, end+2, y))
	if len(*requests) != 1 || (*requests)[0].Action.Kind != chatstream.PinsAdd || (*requests)[0].Action.Pins.MsgID != secondPin {
		t.Fatalf("the blue mark did not pin: %+v", *requests)
	}
	pinReply(m, (*requests)[0], chatstream.PinEvent{Kind: "ack", Revision: 5, MsgID: secondPin, Status: "pinned"})
	if !m.pinnedMark(&plain.Message) {
		t.Fatal("the pin did not take effect after the room's confirmation")
	}
	// The orange mark of the other message unpins it.
	key = messageKey(pinned.Message)
	y, end = headerAt(t, m, key)
	runCmd(click(m, end-1, y)) // the pinned header ends with its mark
	if len(*requests) != 2 || (*requests)[1].Action.Kind != chatstream.PinsRemove || (*requests)[1].Action.Pins.MsgID != firstPin {
		t.Fatalf("the orange mark did not unpin: %+v", *requests)
	}

	member, memberRequests := pinsView(true, false)
	pinned, _ = twoPinRows(member)
	*memberRequests = nil
	key = messageKey(pinned.Message)
	y, end = headerAt(t, member, key)
	runCmd(click(member, end-1, y))
	if member.overlay == nil || member.overlay.kind != overlayPinned {
		t.Fatalf("a member's click on a pinned mark did not open Pinned: %+v", member.overlay)
	}
	for _, r := range *memberRequests {
		if r.Action.Kind == chatstream.PinsAdd || r.Action.Kind == chatstream.PinsRemove {
			t.Fatalf("a member changed a pin: %+v", r)
		}
	}
}

// Alt+T with a message selected is the click; the bar under the composer
// says Alt+T pin or unpin and lists no Pin or Unpin.
func TestAltTPinsTheSelectedMessage(t *testing.T) {
	m, requests := pinsView(true, true)
	_, plain := twoPinRows(m)
	*requests = nil
	m.pick(messageKey(plain.Message))
	m.focus = focusMessages
	bar := ansi.Strip(m.View().Content)
	if !strings.Contains(bar, "Alt+T pin") || slices.ContainsFunc(m.messageActions(), func(a messageAction) bool { return pinActionID(a.id) }) {
		t.Fatalf("the bar:\n%s\nactions %+v", bar, m.messageActions())
	}
	press(m, 't', tea.ModAlt)
	if len(*requests) != 1 || (*requests)[0].Action.Kind != chatstream.PinsAdd || (*requests)[0].Action.Pins.MsgID != secondPin {
		t.Fatalf("Alt+T did not pin: %+v", *requests)
	}
	pinReply(m, (*requests)[0], chatstream.PinEvent{Kind: "ack", Revision: 5, MsgID: secondPin, Status: "pinned"})
	if bar := ansi.Strip(m.View().Content); !strings.Contains(bar, "Alt+T unpin") {
		t.Fatalf("after pinning, the bar:\n%s", bar)
	}
}

// The mark is a click target of its own and is never underlined, whether
// the pointer is on it or on the author's name; the pinned mark is drawn in
// the selection orange, the pointer's in the label blue.
func TestTheMarkIsNeverUnderlined(t *testing.T) {
	m, _ := pinsView(true, true)
	pinned, plain := twoPinRows(m)
	key := messageKey(plain.Message)
	y, end := headerAt(t, m, key)
	for _, x := range []int{end + 2, m.layout.transcriptX + 3} {
		move(m, x, y)
		mark, ok := markRun(drawnHeader(t, m, key))
		if !ok || mark.Style.Underline || mark.Style.FG != m.theme.Label {
			t.Fatalf("pointer at %d: mark %+v (found %v)", x, mark, ok)
		}
		row := m.lastTranscript[y-m.layout.bodyTop+m.scroll]
		if got := m.transcriptAction(row, end+2-m.layout.transcriptX); got.Kind != actPin || got.Value != secondPin {
			t.Fatalf("the mark's cell is not its own target: %+v", got)
		}
	}
	pinnedKey := messageKey(pinned.Message)
	py, pend := headerAt(t, m, pinnedKey)
	move(m, pend-1, py)
	if mark, ok := markRun(drawnHeader(t, m, pinnedKey)); !ok || mark.Style.Underline || mark.Style.FG != m.theme.Brand {
		t.Fatalf("pinned mark %+v (found %v)", mark, ok)
	}
}
