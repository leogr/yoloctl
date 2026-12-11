package chatui

import (
	"errors"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestReviewShortReplayGap(t *testing.T) {
	r := newJumpRig(t, "#space")
	m := r.m
	r.history("#space", 1, 2)
	m.Update(GapMsg{Channel: "#space", Text: "lost events"})
	m.Update(MembershipMsg{Channel: "#space", State: "joined"})
	m.Update(LatestHistoryMsg{Channel: "#space", ID: "replay", Started: true})
	m.Update(LatestHistoryMsg{Channel: "#space", ID: "replay", Messages: msgs("#space", 51, 52)})
	m.View()
	if !m.follow || m.lastRows > m.lastBodyHeight || len(m.messages) != 4 || !m.messages[2].breakBefore {
		t.Fatalf("invalid setup: follow %t rows %d height %d", m.follow, m.lastRows, m.lastBodyHeight)
	}
	press(m, tea.KeyPgUp, 0)
	q := r.last()
	if q.Before != mid(51) {
		t.Fatalf("Page Up from live on [1,2] gap [51,52] asked BEFORE %q, want %q", q.Before, mid(51))
	}
}

func TestReviewBudgetAfterRefusedPage(t *testing.T) {
	r := newJumpRig(t, "#space")
	m := r.m
	m.opts.HistoryWindowMessages = 1536
	r.history("#space", 100, 1635)
	for range 500 {
		press(m, tea.KeyPgUp, 0)
		if len(r.calls) > 0 {
			break
		}
		m.View()
	}
	q := r.last()
	if q.Before != mid(100) {
		t.Fatalf("unexpected request %+v", q)
	}
	if n := len(m.messages) + len(m.liveMessages()); n > 1536 {
		t.Fatalf("while the first page is pending, held %d ordered rows with limit 1536", n)
	}
	m.Update(WindowPageMsg{Channel: q.Channel, ID: q.ID, Err: errors.New("unavailable")})
	n := 0
	for _, list := range m.lists() {
		n += len(list)
	}
	if n > 1536 {
		t.Fatalf("after the read refusal, held %d ordered rows with aggregate limit 1536", n)
	}
	if m.edgeID(false) != mid(100) || historyEdgeID(m.liveMessages(), true) != mid(1635) {
		t.Fatal("entering the paging window must preserve the reading edge and latest live cursor")
	}
}

func TestReviewRejectedSendsAtOne(t *testing.T) {
	r := newJumpRig(t, "#space")
	m := r.m
	m.opts.HistoryWindowMessages = 1
	r.history("#space", 10, 10)
	paste(m, "draft")
	for range 5 {
		press(m, tea.KeyEnter, 0)
		id := m.inflight
		if id == "" {
			t.Fatal("missing send")
		}
		m.Update(DeliveryMsg{Channel: "#space", ID: id, State: Rejected})
		if m.Draft() != "draft" || len(m.messages) != 1 || m.edgeID(true) != mid(10) {
			t.Fatalf("rejection did not preserve the draft and the one-row live budget: %+v", m.messages)
		}
	}
	r.arrive("#space", 11, 11)
	rejected := 0
	for _, row := range m.messages {
		if row.Delivery == Rejected {
			rejected++
		}
	}
	if rejected > 1 {
		t.Fatalf("count 1 after a new confirmed arrival: %d old rejected sends, %d held, pending=%q", rejected, len(m.messages), m.inflight)
	}
}

func TestReviewEmptyAfterRacesALiveArrival(t *testing.T) {
	r := newJumpRig(t, "#space")
	m := r.m
	r.history("#space", 1, 2)
	r.jump(mid(20), "#space", msgs("#space", 19, 20))
	for range 8 {
		press(m, tea.KeyPgDown, 0)
		m.View()
		if r.last().After == mid(20) {
			break
		}
	}
	q := r.last()
	if q.After != mid(20) {
		t.Fatalf("expected AFTER 20, got %+v", q)
	}
	r.arrive("#space", 21, 21)
	m.Update(WindowPageMsg{Channel: q.Channel, ID: q.ID})
	m.View()
	last := len(r.calls)
	press(m, tea.KeyPgDown, 0)
	if m.win != nil && len(r.calls) == last {
		t.Fatalf("no path forward from 20: AFTER completed empty while 21 arrived, win.end=%t, newest in live=%s", m.win.end, m.win.live.messages[len(m.win.live.messages)-1].ID)
	}
}

func TestPageUpFromTailWithGapInsideViewport(t *testing.T) {
	r := newJumpRig(t, "#space")
	m := r.m
	r.history("#space", 1, 40)
	m.Update(GapMsg{Channel: "#space", Text: "lost events"})
	m.Update(MembershipMsg{Channel: "#space", State: "joined"})
	m.Update(LatestHistoryMsg{Channel: "#space", ID: "replay", Started: true})
	m.Update(LatestHistoryMsg{Channel: "#space", ID: "replay", Messages: msgs("#space", 51, 52)})
	m.View()
	if !m.follow || m.lastRows <= m.lastBodyHeight {
		t.Fatalf("invalid tail setup: follow %t rows %d height %d", m.follow, m.lastRows, m.lastBodyHeight)
	}
	gap := -1
	for i, row := range m.lastTranscript {
		if row.line == lineGap && row.key == "server:"+mid(51) {
			gap = i
		}
	}
	top := m.historyScrollTop()
	if gap <= top || gap >= top+m.lastBodyHeight {
		t.Fatalf("gap %d outside visible rows starting at %d, height %d", gap, top, m.lastBodyHeight)
	}
	press(m, tea.KeyPgUp, 0)
	q := r.last()
	if q.Before != mid(51) {
		t.Fatalf("from live with a visible gap at transcript row %d (top %d, height %d), first request was BEFORE %s; want BEFORE %s to read 41–50", gap, top, m.lastBodyHeight, q.Before, mid(51))
	}
}

func TestPageUpFromTailScrollsWhenGapIsOutsideTheGesture(t *testing.T) {
	r := newJumpRig(t, "#space")
	m := r.m
	r.history("#space", 1, 40)
	m.Update(GapMsg{Channel: "#space", Text: "lost events"})
	m.Update(MembershipMsg{Channel: "#space", State: "joined"})
	m.Update(LatestHistoryMsg{Channel: "#space", ID: "replay", Started: true})
	m.Update(LatestHistoryMsg{Channel: "#space", ID: "replay", Messages: msgs("#space", 51, 90)})
	m.View()
	before := m.historyScrollTop()
	press(m, tea.KeyPgUp, 0)
	if len(r.calls) != 0 || m.win != nil || m.scroll >= before {
		t.Fatalf("Page Up should scroll within the newer range: requests=%+v top=%d, want top below %d", r.calls, m.scroll, before)
	}
}
