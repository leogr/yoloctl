package chatui

import (
	"fmt"
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestOrdinaryScrollOpensAPageAtTheFullLiveEdge(t *testing.T) {
	r := newJumpRig(t, "#space")
	r.history("#space", 645, 900)
	paste(r.m, "draft survives reading")
	for i := 0; i < maxMessages && len(r.calls) == 0; i++ {
		press(r.m, tea.KeyPgUp, 0)
		r.m.View()
	}
	if len(r.calls) != 1 {
		t.Fatalf("Page Up at the full live edge sent %d history requests, want one", len(r.calls))
	}
	q := r.last()
	if !q.Window || q.Before != mid(645) || q.Channel != "#space" {
		t.Fatalf("Page Up sent %+v, want the window page before message 645", q)
	}
	r.m.Update(WindowPageMsg{ID: q.ID, Channel: q.Channel, Messages: msgs(q.Channel, 595, 644)})
	if r.m.win == nil || r.m.messages[0].ID != mid(595) || len(r.m.messages) != maxMessages {
		t.Fatalf("older page did not slide the full display: %d rows", len(r.m.messages))
	}
	if got := r.m.editor.text; got != "draft survives reading" {
		t.Fatalf("page changed the draft to %q", got)
	}
}

func TestOrdinaryScrollReadsEveryRetainedMessageBothWays(t *testing.T) {
	for _, count := range []int{maxMessages, 1} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			r := newJumpRig(t, "#space")
			m := r.m
			m.opts.HistoryWindowMessages = count
			r.history("#space", 901-count, 900)
			read := func(key rune) {
				seen := map[string]bool{}
				for range 1000 {
					for i, row := range m.messages {
						seen[row.ID] = true
						if i > 0 && historyNumber(t, row.ID) != historyNumber(t, m.messages[i-1].ID)+1 {
							t.Fatalf("nonconsecutive messages %s and %s", m.messages[i-1].ID, row.ID)
						}
					}
					if len(m.messages) > count {
						t.Fatalf("window shows %d rows at count %d", len(m.messages), count)
					}
					if key == tea.KeyPgUp && m.win != nil && m.win.start || key == tea.KeyPgDown && m.follow {
						for n := 1; n <= 900; n++ {
							if !seen[mid(n)] {
								t.Fatalf("scroll direction %d skipped %s", key, mid(n))
							}
						}
						return
					}
					before := len(r.calls)
					press(m, key, 0)
					if len(r.calls) > before {
						q := r.last()
						var from, to int
						if key == tea.KeyPgUp {
							n := historyNumber(t, q.Before)
							from, to = max(1, n-50), n-1
						} else {
							n := historyNumber(t, q.After)
							from, to = n+1, min(n+50, 900)
						}
						m.Update(WindowPageMsg{ID: q.ID, Channel: q.Channel, Messages: msgs(q.Channel, from, to)})
					}
					m.View()
				}
				t.Fatalf("scroll direction %d never reached its end", key)
			}
			read(tea.KeyPgUp)
			read(tea.KeyPgDown)
		})
	}
}

func historyNumber(t *testing.T, id string) int {
	t.Helper()
	n, err := strconv.Atoi(strings.TrimPrefix(id, "msg-"))
	if err != nil {
		t.Fatalf("invalid history ID %q", id)
	}
	return n
}

func TestOrdinaryScrollReadsAcrossAGapBeforeChangingRanges(t *testing.T) {
	r := newJumpRig(t, "#space")
	m := r.m
	r.history("#space", 100, 140)
	m.Update(GapMsg{Channel: "#space", Text: "lost stream events"})
	m.Update(MembershipMsg{Channel: "#space", State: "joined"})
	m.Update(LatestHistoryMsg{Channel: "#space", ID: "current", Started: true})
	m.Update(LatestHistoryMsg{Channel: "#space", ID: "current", Messages: msgs("#space", 151, 175)})
	m.View()
	for i := 0; i < maxMessages && len(r.calls) == 0; i++ {
		press(m, tea.KeyPgUp, 0)
		m.View()
	}
	q := r.last()
	if q.Before != mid(151) || !q.Window {
		t.Fatalf("older scroll crossed the gap without a page: %+v", q)
	}
	m.Update(WindowPageMsg{ID: q.ID, Channel: q.Channel, Messages: msgs(q.Channel, 101, 150)})
	if len(m.messages) != 75 || m.messages[0].ID != mid(101) || m.messages[74].ID != mid(175) || m.messages[50].breakBefore {
		t.Fatalf("the page must join the retained newer range without a break: %v", ids(m.messages))
	}
}

func TestLargerHistoryTrimKeepsVisibleRowsAndCachedBodies(t *testing.T) {
	r := newJumpRig(t, "#space", "#build")
	m := r.m
	m.opts.HistoryWindowMessages = 1536
	r.arrive("#build", 2000, 2100)
	r.arrive("#space", 1, 1500)
	before := m.body(&m.messages[99], 55)
	r.arrive("#space", 1501, 1501)
	after := m.body(&m.messages[99], 55)
	if m.messages[99].ID != mid(100) || &before.lines[0] != &after.lines[0] {
		t.Fatal("an unrelated append lost the rendered body")
	}
	if hidden := m.views["#build"]; len(m.messages) != 1501 || len(hidden.messages) != 35 || hidden.messages[0].ID != mid(2066) {
		t.Fatalf("aggregate trim kept %d visible and %d hidden rows", len(m.messages), len(hidden.messages))
	}
}

func TestOneHistoryRowKeepsItsCursorBesideAnUnresolvedSend(t *testing.T) {
	r := newJumpRig(t, "#space")
	m := r.m
	m.opts.HistoryWindowMessages = 1
	r.history("#space", 100, 100)
	paste(m, "pending reply")
	press(m, tea.KeyEnter, 0)
	send := m.inflight
	r.arrive("#space", 101, 102)
	if send == "" || len(m.messages) != 2 || m.edgeID(true) != mid(102) || m.trimOne() {
		t.Fatal("trimming must keep both the ordered cursor and unresolved send")
	}
	m.Update(DeliveryMsg{Channel: "#space", ID: send, State: Uncertain})
	m.Update(DeliveryMsg{Channel: "#space", ID: send, State: Confirmed, MessageID: mid(103)})
	if m.edgeID(true) != mid(102) {
		t.Fatal("the send receipt alone must not move the cursor")
	}
	m.Update(IncomingMsg{Message: Message{Channel: "#space", ID: mid(103), ClientID: send, Text: "pending reply"}})
	if len(m.messages) != 1 || m.edgeID(true) != mid(103) || m.messages[0].ClientID != send {
		t.Fatalf("the ordered echo did not settle into the one-row window: %+v", m.messages)
	}
}

func TestOneHistoryRowKeepsTheReferenceTarget(t *testing.T) {
	r := newJumpRig(t, "#space")
	r.m.opts.HistoryWindowMessages = 1
	r.history("#space", 250, 250)
	r.jump(mid(100), "#space", msgs("#space", 75, 124))
	if len(r.m.messages) != 1 || r.selectedID() != mid(100) {
		t.Fatalf("reference window did not keep its exact target: %v", ids(r.m.messages))
	}
}
