package chatui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/chatstream"
)

// Cases from archyFable's review of the restyle candidate 84871998, findings 1 to 3 and the stale blue mark (restyle_review_test.go holds archyAstra's).

// The back chip on the header a jump landed on, with the pointer on that
// message: an operator's blue ⊡ is part of the row the chip must fit beside,
// at every width (the view stopped on a negative pad at 12 of them).
func TestTheBackChipLeavesRoomForThePointersMark(t *testing.T) {
	for n := 2; n <= 5; n++ {
		for w := 30; w <= 170; w++ {
			m, _ := restyleRoom(t, w, 34)
			m.View()
			runCmd(m.showMessage(restyleID(n)))
			if len(m.back) != 1 {
				t.Fatalf("w=%d n=%d: no back entry", w, n)
			}
			y := -1
			m.View()
			for i, row := range m.lastTranscript {
				if row.key == m.back[0].target && row.kind == rowHeader {
					y = m.layout.bodyTop + i - m.scroll
				}
			}
			if y < 0 {
				continue
			}
			move(m, m.layout.transcriptX+3, y)
			for i, line := range strings.Split(ansi.Strip(m.View().Content), "\n") {
				if got := ansi.StringWidthWc(line); got > w {
					t.Fatalf("w=%d n=%d: line %d is %d cells: %q", w, n, i, got, line)
				}
			}
		}
	}
}

// A held Alt+T acts once: the repeats that follow the room's answer send
// nothing (it alternated pin and unpin), as a held Alt+M toggles once.
func TestAHeldAltTPinsOnce(t *testing.T) {
	m, requests := pinsView(true, true)
	_, plain := twoPinRows(m)
	*requests = nil
	m.pick(messageKey(plain.Message))
	m.focus = focusMessages
	for i := range 5 {
		m.Update(tea.KeyPressMsg(tea.Key{Code: 't', Mod: tea.ModAlt, IsRepeat: i > 0}))
	}
	if len(*requests) != 1 {
		t.Fatalf("%d requests from one held press", len(*requests))
	}
	pinReply(m, (*requests)[0], chatstream.PinEvent{Kind: "ack", Revision: 5, MsgID: secondPin, Status: "pinned"})
	for range 3 {
		m.Update(tea.KeyPressMsg(tea.Key{Code: 't', Mod: tea.ModAlt, IsRepeat: true}))
	}
	if len(*requests) != 1 || !m.pinnedMark(&plain.Message) {
		t.Fatalf("after the answer the held key sent %d requests; pinned %v", len(*requests)-1, m.pinnedMark(&plain.Message))
	}
	m.Update(tea.KeyPressMsg(tea.Key{Code: 't', Mod: tea.ModAlt}))
	if len(*requests) != 2 || (*requests)[1].Action.Kind != chatstream.PinsRemove {
		t.Fatalf("a fresh press did not unpin: %+v", *requests)
	}
}

// The stream's order on each connection: the roster after NAMES (no
// accounts, nobody away), then after WHO (accounts and away flags).
// Connecting or reconnecting writes no away line; a later change does.
func TestConnectingWritesNoAwayLine(t *testing.T) {
	m := New(Options{Space: "yolospace", Channel: "#space", Account: "mh", Nick: "leogr"})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	names := []Member{{Nick: "leogr", Op: true}, {Nick: "opus"}, {Nick: "sol"}, {Nick: "archyAstra"}}
	who := []Member{{Nick: "leogr", Account: "mh", Op: true}, {Nick: "opus", Account: "mo", Away: true}, {Nick: "sol", Account: "ms"}, {Nick: "archyAstra", Account: "ma", Away: true}}
	lines := func(word string) int { return strings.Count(ansi.Strip(m.View().Content), " is "+word) }
	for range 2 {
		m.Update(ConnectionMsg{Connected: false})
		m.Update(ConnectionMsg{Connected: true})
		m.Update(MembershipMsg{Channel: "#space", State: "joined"})
		m.Update(MembersMsg{Channel: "#space", Members: names})
		m.Update(MembersMsg{Channel: "#space", Members: who})
		if n := lines("away") + lines("back"); n != 0 {
			t.Fatalf("connecting wrote %d away or back lines:\n%s", n, ansi.Strip(m.View().Content))
		}
	}
	later := append([]Member(nil), who...)
	later[2].Away, later[2].AwayReason = true, "lunch"
	later[1].Away = false
	m.Update(MembersMsg{Channel: "#space", Members: later})
	screen := ansi.Strip(m.View().Content)
	if !strings.Contains(screen, "• sol is away: lunch") || !strings.Contains(screen, "• opus is back") {
		t.Fatalf("a later change wrote no line:\n%s", screen)
	}
}

// The blue ⊡ follows the rows: messages arriving under a still pointer
// take it to the message now under the pointer, never leave it on the one
// that moved away.
func TestTheBlueMarkFollowsThePointer(t *testing.T) {
	m, _ := restyleRoom(t, 120, 34)
	key := messageKey(m.messages[3]) // leogr's, not pinned
	y, end := headerAt(t, m, key)
	move(m, end-1, y)
	if _, ok := markRun(drawnHeader(t, m, key)); !ok {
		t.Fatal("no blue mark under the pointer")
	}
	for i := range 4 {
		m.Update(IncomingMsg{Message: Message{ID: restyleID(60 + i), Channel: "#space", Account: "ms", Nick: "sol",
			Text: fmt.Sprintf("later %d", i), Time: restyleDay().Add(time.Duration(20+i) * time.Minute), Delivery: Confirmed}})
		m.View()
		under, _ := m.rowAt(y)
		_, marked := markRun(drawnHeader(t, m, key))
		if marked != (under.key == key) {
			t.Fatalf("after %d arrivals: mark on leogr's message %v, pointer on %q", i+1, marked, under.key)
		}
	}
}
