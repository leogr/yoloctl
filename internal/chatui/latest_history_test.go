package chatui

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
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

// replayLatest drops the connection, joins #space again and completes its
// latest history with messages.
func replayLatest(m *Model, messages ...Message) {
	m.Update(ConnectionMsg{Err: errors.New("link lost")})
	m.Update(ConnectionMsg{Connected: true})
	m.Update(MembershipMsg{Channel: "#space", State: "joined"})
	m.Update(LatestHistoryMsg{Channel: "#space", ID: "again", Started: true})
	replay := slices.Clone(messages)
	for i := range replay {
		replay[i].Channel, replay[i].Replay = "#space", true
	}
	m.Update(LatestHistoryMsg{Channel: "#space", ID: "again", Messages: replay})
}

// A refused send keeps its place after a reconnect, and no gap is drawn where
// nothing is missing. A send without an outcome still goes below the history.
func TestLatestHistoryKeepsRefusedSendsInPlace(t *testing.T) {
	refused := func(id string) Message {
		return Message{ClientID: id, Channel: "#space", Nick: "human", Text: id, Delivery: Rejected}
	}
	for _, tc := range []struct {
		name  string
		held  []Message // the messages 1 to 6 and the sends among them
		first int       // the replay holds the messages from first to 6
		want  string
	}{
		{"before the replayed page", slices.Concat(msgs("#space", 1, 3), []Message{refused("a")}, msgs("#space", 4, 6)), 4, "1 2 3 a 4 5 6"},
		{"within the replayed page", slices.Concat(msgs("#space", 1, 4), []Message{refused("a"), refused("b")}, msgs("#space", 5, 6)), 3, "1 2 3 4 a b 5 6"},
		{"before every message", slices.Concat([]Message{refused("a"), refused("b")}, msgs("#space", 1, 6)), 1, "a b 1 2 3 4 5 6"},
		{"after every message", slices.Concat(msgs("#space", 1, 6), []Message{refused("a")}), 4, "1 2 3 4 5 6 a"},
		{"beside an uncertain send", slices.Concat(msgs("#space", 1, 3), []Message{{ClientID: "u", Channel: "#space", Text: "u", Delivery: Uncertain}, refused("a")}, msgs("#space", 4, 6)), 4, "1 2 3 a 4 5 6 u"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newJumpRig(t, "#space", "#build").m
			for i, msg := range tc.held {
				if msg.ID != "" {
					tc.held[i].Delivery = Confirmed
				}
				m.append(tc.held[i])
			}
			all := msgs("#space", 1, 6)
			replayLatest(m, all[tc.first-1:]...)
			number := map[string]string{}
			for i, msg := range all {
				number[msg.ID] = fmt.Sprint(i + 1)
			}
			var got []string
			for _, row := range m.messages {
				got = append(got, cmp.Or(number[row.ID], row.ClientID))
				if row.breakBefore {
					t.Errorf("a gap is drawn before %s although nothing is missing", got[len(got)-1])
				}
			}
			if strings.Join(got, " ") != tc.want {
				t.Fatalf("order after the reconnect: %v, want %s", got, tc.want)
			}
		})
	}
}

// Where messages may be missing, the gap stays, below the refused send.
func TestLatestHistoryKeepsTheGapBesideARefusedSend(t *testing.T) {
	m := newJumpRig(t, "#space", "#build").m
	for _, msg := range msgs("#space", 1, 3) {
		m.append(msg)
	}
	m.append(Message{ClientID: "a", Channel: "#space", Text: "a", Delivery: Rejected})
	replayLatest(m, msgs("#space", 8, 9)...)
	var gaps []int
	for i, row := range m.messages {
		if row.breakBefore {
			gaps = append(gaps, i)
		}
	}
	if len(m.messages) != 6 || m.messages[3].ClientID != "a" || !slices.Equal(gaps, []int{4}) {
		t.Fatalf("rows %v, refused row fourth: %v, gaps before rows %v, want only 4", ids(m.messages), m.messages[3].ClientID == "a", gaps)
	}
}

// A refused send must not make Your call lose an open question's answers.
func TestLatestHistoryKeepsAQuestionOpenBesideARefusedSend(t *testing.T) {
	m, _ := yourCallModel(t)
	arriveIn(m, "#space", "q", "sol", "sol", question("human", "Ship it?"), t0)
	m.append(Message{ClientID: "a", Channel: "#space", Nick: "human", Text: "refused", Delivery: Rejected})
	var held []Message
	for _, msg := range msgs("#space", 1, 20) {
		arriveIn(m, "#space", msg.ID, "sol", "sol", msg.Text, t0)
		held = append(held, Message{ID: msg.ID, Account: "sol", Nick: "sol", Text: msg.Text, Time: t0})
	}
	replayLatest(m, held...)
	if got := stageOfRow(m); got != stageOpen {
		t.Fatalf("nothing was missed, but the question is now at stage %d, want open (%d)", got, stageOpen)
	}
}

// A receipt gives the person's own message an ID but no place in the order. A
// replay that starts there proves nothing about what came before it: an answer
// may be missing, so the gap stays and the questions are not known.
func TestLatestHistoryKeepsTheGapBeforeAReceiptOnlySend(t *testing.T) {
	for _, tc := range []struct {
		name             string
		refused, ordered bool
		stage            callStage
	}{
		{"receipt only, after refused sends", true, false, stageUnknown},
		{"receipt only", false, false, stageUnknown},
		{"in order, after refused sends", true, true, stageOpen},
		{"in order", false, true, stageOpen},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := yourCallModel(t)
			arriveIn(m, "#space", "q1", "sol", "sol", question("human", "Ship it?"), t0)
			arriveIn(m, "#space", "q2", "sol", "sol", question("human", "Tag it?"), t0)
			if tc.refused {
				m.append(Message{ClientID: "a", Channel: "#space", Nick: "human", Text: "a", Delivery: Rejected})
				m.append(Message{ClientID: "b", Channel: "#space", Nick: "human", Text: "b", Delivery: Rejected})
			}
			own := Message{ID: "x", ClientID: "out", Channel: "#space", Account: "mh", Nick: "human", Text: "unrelated", Time: t0}
			m.append(Message{ClientID: own.ClientID, Channel: "#space", Nick: "human", Text: own.Text, Delivery: Pending})
			m.Update(DeliveryMsg{ID: own.ClientID, Channel: "#space", MessageID: own.ID, State: Confirmed})
			if tc.ordered {
				m.Update(IncomingMsg{Message: own})
			}
			replayLatest(m, own)
			rows, _ := m.yourCallRows()
			stages := map[string]callStage{}
			for _, row := range rows {
				stages[row.key.id] = row.stage
			}
			if len(stages) != 2 || stages["q1"] != tc.stage || stages["q2"] != tc.stage {
				t.Fatalf("stages %v, want both questions at %d (open is %d, not known is %d)", stages, tc.stage, stageOpen, stageUnknown)
			}
			last := m.messages[len(m.messages)-1]
			if last.ID != own.ID || last.breakBefore == tc.ordered {
				t.Fatalf("last row %q, gap before it: %v, want %v", last.ID, last.breakBefore, !tc.ordered)
			}
		})
	}
}

// Messages that arrived while the connection was lost come back in the join's
// history. They are as new to the person as live ones; what the view held
// before, and the history of a first join, is not.
func TestMessagesMissedWhileDisconnectedAreUnread(t *testing.T) {
	row := func(id, text string) Message {
		return Message{ID: id, Channel: "#build", Account: "sol", Nick: "sol", Text: text}
	}
	const note, mention = "a note", "@human please answer"
	event := row("e1", "box started")
	event.System = &SystemLine{Severity: SystemInfo}
	for _, tc := range []struct {
		name             string
		empty            bool      // the first join's history was complete and empty
		held             []Message // read before the connection was lost
		before           []Message // live, before the history starts
		early            []Message // live, before the history is complete
		history          []Message
		shown            bool // #build is the channel on screen
		unread, mentions int
	}{
		{name: "after the last held one", held: []Message{row("b1", note)}, history: []Message{row("b0", note), row("b1", note), row("b2", mention), event}, unread: 1, mentions: 1},
		{name: "more than the history holds", held: []Message{row("b1", note)}, history: []Message{row("b8", note), row("b9", mention)}, unread: 2, mentions: 1},
		{name: "nothing missed", held: []Message{row("b1", note)}, history: []Message{row("b0", mention), row("b1", note)}},
		{name: "beside live ones", held: []Message{row("b1", note)}, early: []Message{row("b3", note)}, history: []Message{row("b1", note), row("b2", note), row("b3", note)}, unread: 2},
		{name: "beside live ones before the history starts", held: []Message{row("b1", note)}, before: []Message{row("b3", note)}, history: []Message{row("b1", note), row("b2", mention), row("b3", note)}, unread: 2, mentions: 1},
		{name: "in a channel that was empty", empty: true, history: []Message{row("b1", mention)}, unread: 1, mentions: 1},
		{name: "first join", history: []Message{row("b1", mention)}},
		{name: "first join beside a live one", early: []Message{row("b2", note)}, history: []Message{row("b1", mention), row("b2", note)}, unread: 1},
		{name: "on screen", held: []Message{row("b1", note)}, history: []Message{row("b1", note), row("b2", mention)}, shown: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, _, _ := channelModel(t)
			m.opts.Account, m.opts.RoomID = "mhuman", "room"
			if tc.empty {
				m.Update(LatestHistoryMsg{Channel: "#build", ID: "empty", Started: true})
				m.Update(LatestHistoryMsg{Channel: "#build", ID: "empty"})
			}
			for _, msg := range tc.held {
				m.Update(IncomingMsg{Message: msg})
			}
			alt(m, '2') // read them
			if !tc.shown {
				alt(m, '1')
			}
			for _, id := range []string{"first", "second"} { // the second finds nothing new
				reopened(t, m)
				for _, msg := range tc.before {
					m.Update(IncomingMsg{Message: msg})
				}
				m.Update(LatestHistoryMsg{Channel: "#build", ID: id, Started: true})
				for _, msg := range tc.early {
					m.Update(IncomingMsg{Message: msg})
				}
				history := slices.Clone(tc.history)
				for i := range history {
					history[i].Replay = true
				}
				m.Update(LatestHistoryMsg{Channel: "#build", ID: id, Messages: history})
				if v := m.views["#build"]; v.unread != tc.unread || v.unreadMentions != tc.mentions {
					t.Fatalf("%s reconnect: %d unread, %d for me; want %d and %d", id, v.unread, v.unreadMentions, tc.unread, tc.mentions)
				}
			}
		})
	}
}

// A missed reply shows in the open thread like a live one, however many come
// at once: only what the filter hides is counted beside its name.
func TestMissedRepliesToAnOpenThreadAreNotHidden(t *testing.T) {
	m, _, _ := filterModel(t)
	threadRoom(m)
	threadOf(t, m, "ask")
	reply := func(id, to string) Message {
		return Message{ID: id, Account: "mo", Nick: "opus", Text: "answer", ReplyTo: to}
	}
	history := slices.Clone(m.messages)
	replayLatest(m, append(history, reply("late-1", "ask"), reply("late-2", "ask"), reply("late-3", "late-1"))...)
	if got := shownIDs(m); !slices.Equal(got[len(got)-3:], []string{"late-1", "late-2", "late-3"}) || m.filter.hiddenNew != 0 {
		t.Fatalf("missed replies: %d counted as hidden, shown %v", m.filter.hiddenNew, got)
	}
	history = slices.Clone(m.messages)
	replayLatest(m, append(history, reply("late-4", "ask"), Message{ID: "unrelated", Account: "mq", Nick: "qa", Text: "other"}, reply("late-5", "ask"))...)
	if m.filter.hiddenNew != 1 || slices.Contains(shownIDs(m), "unrelated") {
		t.Fatalf("an unrelated message: %d counted as hidden, shown %v", m.filter.hiddenNew, shownIDs(m))
	}
}
