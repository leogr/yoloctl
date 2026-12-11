package chatui

import (
	"slices"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestLatestHistoryKeepsBatchOrderThroughALiveEcho(t *testing.T) {
	r := newJumpRig(t, "#space")
	m := r.m
	r.history("#space", 1, 20)
	m.Update(GapMsg{Text: "lost events"})
	m.Update(MembershipMsg{Channel: "#space", State: "unknown"})
	m.Update(MembershipMsg{Channel: "#space", State: "joined"})
	m.Update(LatestHistoryMsg{Channel: "#space", ID: "latest", Started: true})
	r.arrive("#space", 53, 53)

	echo := msgs("#space", 54, 54)[0]
	echo.ClientID = "outgoing"
	m.append(Message{ClientID: echo.ClientID, Text: echo.Text, Delivery: Pending})
	m.Update(DeliveryMsg{ID: echo.ClientID, Channel: "#space", MessageID: echo.ID, State: Confirmed})
	m.Update(IncomingMsg{Message: echo})
	m.Update(LatestHistoryMsg{Channel: "#space", ID: "latest", Messages: msgs("#space", 51, 53)})

	want := append(ids(msgs("#space", 1, 20)), ids(msgs("#space", 51, 54))...)
	if got := ids(m.messages); !slices.Equal(got, want) {
		t.Fatalf("replayed and live order = %v, want %v", got, want)
	}
	if !m.messages[20].breakBefore || m.messages[21].breakBefore {
		t.Fatalf("replay did not preserve the break at %s", mid(51))
	}
	last := m.messages[len(m.messages)-1]
	if last.ClientID != echo.ClientID || last.Delivery != Confirmed || last.awaitingOrder {
		t.Fatalf("settled echo lost correlation or stream order: %+v", last)
	}
	if _, _, ok := liveJoin(msgs("#space", 15, 20), m.liveList()); ok {
		t.Fatal("the old range could return the reader across the break")
	}
}

func TestLatestHistoryCompletesOnlyTheCurrentJoin(t *testing.T) {
	r := newJumpRig(t, "#space")
	m := r.m
	r.history("#space", 1, 20)
	m.Update(LatestHistoryMsg{Channel: "#space", ID: "old", Started: true})
	m.Update(MembershipMsg{Channel: "#space", State: "left"})
	m.Update(MembershipMsg{Channel: "#space", State: "joined"})
	m.Update(LatestHistoryMsg{Channel: "#space", ID: "new", Started: true})
	m.Update(LatestHistoryMsg{Channel: "#space", ID: "old", Messages: msgs("#space", 51, 53)})
	if got := ids(m.messages); !slices.Equal(got, ids(msgs("#space", 1, 20))) {
		t.Fatalf("a stale completion changed the held rows: %v", got)
	}
	m.Update(LatestHistoryMsg{Channel: "#space", ID: "new", Messages: msgs("#space", 16, 35)})
	if got := ids(m.messages); !slices.Equal(got, ids(msgs("#space", 1, 35))) {
		t.Fatalf("the overlapping replay did not close the gap: %v", got)
	}
	if m.messages[15].breakBefore {
		t.Fatal("the proven overlap still has a break")
	}
}

func TestLatestHistoryGapKeepsYourCallIncomplete(t *testing.T) {
	m, _ := yourCallModel(t)
	arriveIn(m, "#space", "q", "sol", "sol", question("human", "Ship it?"), t0)
	arriveIn(m, "#space", "held", "sol", "sol", "held before the gap", t0)
	m.Update(GapMsg{Text: "lost events"})
	m.Update(MembershipMsg{Channel: "#space", State: "unknown"})
	m.Update(MembershipMsg{Channel: "#space", State: "joined"})
	m.Update(LatestHistoryMsg{Channel: "#space", ID: "latest", Started: true})
	arriveIn(m, "#space", "fresh", "sol", "sol", "after the gap", t0)
	m.Update(LatestHistoryMsg{Channel: "#space", ID: "stale", Messages: []Message{{ID: "held"}}})
	if got := stageOfRow(m); got != stageUnknown {
		t.Fatalf("an unrelated replay cleared the gap, stage %d", got)
	}
	m.Update(LatestHistoryMsg{Channel: "#space", ID: "latest", Messages: []Message{
		{ID: "held", Channel: "#space", Account: "sol", Nick: "sol", Text: "held before the gap", Replay: true},
		{ID: "fresh", Channel: "#space", Account: "sol", Nick: "sol", Text: "after the gap", Replay: true},
	}})
	if got := stageOfRow(m); got != stageOpen {
		t.Fatalf("the completed overlapping replay did not clear the gap, stage %d", got)
	}
}

func TestHistoryCursorWaitsForTheOrderedEcho(t *testing.T) {
	r := newJumpRig(t, "#space")
	m := r.m
	echo := msgs("#space", 2, 2)[0]
	echo.ClientID = "outgoing"
	m.append(Message{ClientID: echo.ClientID, Text: echo.Text, Delivery: Pending})
	m.Update(DeliveryMsg{ID: echo.ClientID, Channel: "#space", MessageID: echo.ID, State: Confirmed})
	if got := m.edgeID(false); got != "" {
		t.Fatalf("receipt-only cursor = %q", got)
	}
	r.arrive("#space", 1, 1)
	m.Update(IncomingMsg{Message: echo})
	if first, last := m.edgeID(false), m.edgeID(true); first != mid(1) || last != echo.ID {
		t.Fatalf("ordered cursors = %q through %q", first, last)
	}
}

// A reference already overlaps the cached tail, but its page cannot be
// prepended without exceeding the live list's capacity.
func TestPendingGapKeepsReferenceOnItsWindow(t *testing.T) {
	r := newJumpRig(t, "#space")
	r.history("#space", 100, 355)
	r.jump(mid(95), "#space", msgs("#space", 90, 130))
	m := r.m
	if m.win == nil {
		t.Fatal("setup failed: window already closed")
	}
	m.Update(ConnectionMsg{Connected: false})
	m.Update(ConnectionMsg{Connected: true})
	m.Update(MembershipMsg{Channel: "#space", State: "joined"})
	m.Update(LatestHistoryMsg{Channel: "#space", ID: "current", Started: true})
	// Scroll until the top of the reference view reaches the cached overlap.
	for i := 0; i < 80 && m.win != nil; i++ {
		m.View()
		m.scrollDown(1)
	}
	if m.win == nil {
		t.Fatal("scroll returned to cached live tail 355 before any evidence from the new stream")
	}
	m.jumpToLatest()
	if m.win != nil || !m.follow || m.edgeID(true) != mid(355) {
		t.Fatal("explicit Jump to latest failed while the history break was pending")
	}
}

func TestOlderPageKeepsQuestionBeforeGapUnknown(t *testing.T) {
	m, _ := yourCallModel(t)
	arriveIn(m, "#space", "old", "sol", "sol", "old range", t0)
	m.Update(ConnectionMsg{Connected: false})
	m.Update(ConnectionMsg{Connected: true})
	m.Update(MembershipMsg{Channel: "#space", State: "joined"})
	m.Update(LatestHistoryMsg{Channel: "#space", ID: "current", Started: true})
	m.Update(LatestHistoryMsg{Channel: "#space", ID: "current", Messages: []Message{
		{ID: "fresh", Channel: "#space", Account: "sol", Nick: "sol", Text: "new range", Replay: true},
	}})
	if len(m.messages) != 2 || !m.messages[1].breakBefore {
		t.Fatal("setup failed: no gap")
	}
	var page HistoryRequest
	m.opts.LoadWindow = func(q HistoryRequest) tea.Cmd { page = q; return nil }
	m.seedHistoryWindow(0, false)
	m.Update(WindowPageMsg{ID: page.ID, Channel: "#space", Messages: []Message{
		{ID: "q", Channel: "#space", Account: "sol", Nick: "sol", Text: question("human", "Ship it?"), Time: t0},
	}})
	if got := stageOfRow(m); got != stageUnknown {
		t.Fatalf("older question has stage %d, want unknown (%d) while the gap remains", got, stageUnknown)
	}
}

func TestHiddenChannelLatestUpdatesPickedMention(t *testing.T) {
	m, copies, _ := filterModel(t)
	m.opts.Clipboard = "on"
	m.Update(MembershipMsg{Channel: "#build", State: "joined"})
	arrive(m, "k", "m1", "bob", "first bob")
	arrive(m, "n", "mq", "qa", "@bob are you there?")
	m.setFilter("m1", "bob")
	m.pick("server:n")
	if !m.picked {
		t.Fatal("setup failed: mention not picked")
	}
	m.Update(LatestHistoryMsg{Channel: "#build", ID: "current", Started: true})
	m.Update(LatestHistoryMsg{Channel: "#build", ID: "current", Messages: []Message{
		{ID: "x1", Channel: "#build", Account: "m2", Nick: "bob", Text: "another bob", Replay: true},
	}})
	if got := shownIDs(m); !slices.Equal(got, []string{"k"}) {
		t.Fatalf("expected hidden mention; visible %v", got)
	}
	m.runAction("copy")
	if m.picked || slices.Contains(*copies, "@bob are you there?") {
		t.Fatalf("filtered mention remains picked=%t, copy returned %v", m.picked, *copies)
	}
}
