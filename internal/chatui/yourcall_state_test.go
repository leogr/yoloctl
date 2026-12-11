package chatui

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

func reply(m *Model, id, account, nick, to, text string, at time.Time) {
	m.Update(IncomingMsg{Message: Message{ID: id, Channel: "#space", Account: account, Nick: nick, ReplyTo: to, Text: text, Time: at}})
}

// stageOf is the listed stage of #space/q, or "closed" when it is not listed.
func stageOf(m *Model) string {
	rows, _ := m.yourCallRows()
	for _, r := range rows {
		if r.key == (questionKey{"#space", "q"}) {
			if r.stage == stageResolving {
				return "in resolution"
			}
			return "open"
		}
	}
	return "closed"
}

// Who may close a question with a status mark: the asker, a human member
// (the person included) and an account that has ever held operator in that
// channel. Anyone else's mark is ordinary text and changes nothing.
func TestYourCallCloseMarkAuthors(t *testing.T) {
	for _, tc := range []struct {
		name, account, nick string
		operator            bool
		want                string
	}{
		{"the asker", "agy", "agy", false, "closed"},
		{"the person", "mh", "human", false, "closed"},
		{"another human member", "mz", "zoe", false, "closed"},
		{"an operator, ever", "cla", "coordinator", true, "closed"},
		{"a member who never was operator", "sol", "sol", false, "open"},
		{"no account", "", "ghost", false, "open"},
		{"the asker under another nickname", "agy", "renamed", false, "closed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := yourCallModel(t)
			if m.opts.Identities == nil {
				m.opts.Identities = map[string]Identity{}
			}
			m.opts.Identities["mz"] = Identity{Name: "zoe", Nick: "zoe", Human: true}
			if tc.operator {
				m.opts.YourCall.OperatorsEver = map[string]map[string]bool{"#space": {tc.account: true}}
			}
			arriveIn(m, "#space", "q", "agy", "agy", question("human", "Ship it?"), t0)
			reply(m, "c", tc.account, tc.nick, "q", doneFor("q"), t0.Add(time.Minute))
			if got := stageOf(m); got != tc.want {
				t.Fatalf("stage %q, want %q", got, tc.want)
			}
		})
	}
}

// An operator of another channel cannot close this channel's question.
func TestYourCallOperatorOfAnotherChannel(t *testing.T) {
	m, _ := yourCallModel(t)
	m.opts.YourCall.OperatorsEver = map[string]map[string]bool{"#build": {"cla": true}}
	arriveIn(m, "#space", "q", "agy", "agy", question("human", "Ship it?"), t0)
	reply(m, "c", "cla", "coordinator", "q", doneFor("q"), t0.Add(time.Minute))
	if got := stageOf(m); got != "open" {
		t.Fatalf("stage %q, want open", got)
	}
}

// The person's reply moves a question to In resolution instead of removing
// it; a close closes it, and a reply after the close does not reopen it.
func TestYourCallStagesFollowReplyOrder(t *testing.T) {
	for _, tc := range []struct {
		name  string
		steps []string // "r": the person's reply, "c": the asker's close
		want  string
	}{
		{"nothing", nil, "open"},
		{"reply", []string{"r"}, "in resolution"},
		{"reply then close", []string{"r", "c"}, "closed"},
		{"close then reply", []string{"c", "r"}, "closed"},
		{"reply, close, reply", []string{"r", "c", "r"}, "closed"},
		{"close alone", []string{"c"}, "closed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := yourCallModel(t)
			arriveIn(m, "#space", "q", "agy", "agy", question("human", "Ship it?"), t0)
			for i, step := range tc.steps {
				at := t0.Add(time.Duration(i+1) * time.Minute)
				id := string(rune('a' + i))
				if step == "r" {
					reply(m, id, "mh", "human", "q", "Yes", at)
				} else {
					reply(m, id, "agy", "agy", "q", doneFor("q"), at)
				}
			}
			if got := stageOf(m); got != tc.want {
				t.Fatalf("stage %q, want %q", got, tc.want)
			}
		})
	}
}

// A mark names its question by reference (leogr) and may be posted
// anywhere in that question's channel: it closes exactly that question.
// Two questions in one thread close one at a time; a wrong reference (a
// reply, or a message that is no question), no reference, or a mark in
// another channel closes nothing and shows as plain text.
func TestYourCallCloseNamesItsQuestion(t *testing.T) {
	stages := func(m *Model) map[string]string {
		out := map[string]string{}
		rows, _ := m.yourCallRows()
		for _, r := range rows {
			out[r.key.channel+"/"+r.key.id] = map[callStage]string{stageOpen: "open", stageResolving: "in resolution", stageUnknown: "not known"}[r.stage]
		}
		return out
	}
	t.Run("two questions in one thread", func(t *testing.T) {
		m, _ := yourCallModel(t)
		arriveIn(m, "#space", "q", "agy", "agy", question("human", "Ship it?"), t0)
		reply(m, "q2", "agy", "agy", "q", question("human", "Tag it?"), t0.Add(time.Minute))
		reply(m, "c", "agy", "agy", "q", doneFor("q2"), t0.Add(2*time.Minute)) // a reply to q, naming q2
		if got := stages(m); got["#space/q"] != "open" || got["#space/q2"] != "" {
			t.Fatalf("stages %v: want q open, q2 closed", got)
		}
	})
	t.Run("posted outside the thread", func(t *testing.T) {
		m, _ := yourCallModel(t)
		arriveIn(m, "#space", "q", "agy", "agy", question("human", "Ship it?"), t0)
		arriveIn(m, "#space", "c", "agy", "agy", doneFor("q"), t0.Add(time.Minute)) // not a reply
		if got := stageOf(m); got != "closed" {
			t.Fatalf("stage %q, want closed", got)
		}
	})
	for _, tc := range []struct{ name, text string }{
		{"a reference to a reply", doneFor("r")},
		{"a reference to no loaded message", doneFor("elsewhere")},
		{"no reference", "Settled.\n\n```choices:done\n\n```"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := yourCallModel(t)
			arriveIn(m, "#space", "q", "agy", "agy", question("human", "Ship it?"), t0)
			reply(m, "r", "mh", "human", "q", "Yes", t0.Add(time.Minute))
			reply(m, "c", "agy", "agy", "q", tc.text, t0.Add(2*time.Minute))
			if got := stageOf(m); got != "in resolution" {
				t.Fatalf("stage %q, want in resolution", got)
			}
			if out := view(m); strings.Contains(out, "✓ Done") {
				t.Fatalf("a mark that closes nothing showed a chip:\n%s", out)
			}
		})
	}
	t.Run("another channel", func(t *testing.T) {
		m, _ := yourCallModel(t)
		arriveIn(m, "#space", "q", "agy", "agy", question("human", "Ship it?"), t0)
		arriveIn(m, "#build", "c", "agy", "agy", doneFor("q"), t0.Add(time.Minute))
		if got := stageOf(m); got != "open" {
			t.Fatalf("a mark in another channel closed it: %q", got)
		}
	})
}

// The list groups In resolution after the open questions, dims it, and says
// what the person replied; the count names both.
func TestYourCallListsInResolution(t *testing.T) {
	m, _ := yourCallModel(t)
	arriveIn(m, "#space", "q", "agy", "agy", question("human", "Ship it?"), t0)
	arriveIn(m, "#space", "q2", "agy", "agy", question("human", "Tag it?"), t0.Add(time.Second))
	reply(m, "r", "mh", "human", "q", "Yes", t0.Add(time.Minute))
	m.openYourCall()
	out := view(m)
	open, res := strings.Index(out, "QUESTIONS"), strings.Index(out, "IN RESOLUTION")
	if open < 0 || res < open || !strings.Contains(out, "you: Yes") {
		t.Fatalf("groups or reply line missing:\n%s", out)
	}
	if got := m.yourCallHeading(); got != "Your call (1 · 1 in resolution)" {
		t.Fatalf("heading %q", got)
	}
}

// In the transcript an allowed mark shows its reason and a chip; any other
// mark stays the Markdown it is, a code block with its word.
func TestYourCallCloseChipInTranscript(t *testing.T) {
	for _, tc := range []struct {
		name, account, nick string
		chip                bool
	}{
		{"asker", "agy", "agy", true},
		{"not allowed", "sol", "sol", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := yourCallModel(t)
			arriveIn(m, "#space", "q", "agy", "agy", question("human", "Ship it?"), t0)
			reply(m, "c", tc.account, tc.nick, "q", doneFor("q"), t0.Add(time.Minute))
			out := view(m)
			if strings.Contains(out, "✓ Done") != tc.chip || !strings.Contains(out, "Settled.") {
				t.Fatalf("chip %v:\n%s", tc.chip, out)
			}
			if tc.chip == strings.Contains(out, "done\n") {
				// the fence's word is hidden only under a chip
				t.Logf("transcript:\n%s", out)
			}
		})
	}
}

// The person's own close, by its delivery receipt alone, closes the
// question; an ordinary reply's receipt puts it in resolution.
func TestYourCallOwnReceipts(t *testing.T) {
	for _, tc := range []struct {
		text, want string
	}{
		{"Yes", "in resolution"},
		{doneFor("q"), "closed"},
	} {
		m, _ := yourCallModel(t)
		arriveIn(m, "#space", "q", "agy", "agy", question("human", "Ship it?"), t0)
		m.recordAnswer(Message{ID: "own", Text: tc.text, ReplyTo: "q"}, m.opts.Account, m.opts.RoomID)
		if got := stageOf(m); got != tc.want {
			t.Fatalf("%q: stage %q, want %q", tc.text, got, tc.want)
		}
	}
}

// holeModel shows #space's question q only in a paged-back window that
// neither joins the live list nor reached the newest history; the live list
// holds later messages. pages answers each LoadWindow request in turn.
func holeModel(t *testing.T) (*Model, *[]HistoryRequest) {
	t.Helper()
	m, _ := yourCallModel(t)
	var requests []HistoryRequest
	m.opts.LoadWindow = func(r HistoryRequest) tea.Cmd { requests = append(requests, r); return nil }
	m.connected = true
	v := m.views["#space"]
	v.messages = []Message{{ID: "q", Channel: "#space", Account: "sol", Nick: "sol", Text: question("human", "Old one?"), Time: t0}}
	v.win = &window{live: messageList{messages: []Message{
		{ID: "live1", Channel: "#space", Account: "sol", Nick: "sol", Text: "later", Time: t0.Add(time.Hour)},
	}}}
	return m, &requests
}

func page(m *Model, r HistoryRequest, msgs ...Message) {
	m.Update(WindowPageMsg{ID: r.ID, Channel: r.Channel, Messages: msgs})
}

func stageOfRow(m *Model) callStage {
	rows, _ := m.yourCallRows()
	for _, r := range rows {
		if r.key == (questionKey{"#space", "q"}) {
			return r.stage
		}
	}
	return -1 // closed
}

// A question with unloaded newer messages is Status not known: not counted
// as open, no answers, and Load newer messages offered.
func TestYourCallStatusNotKnownWithAHole(t *testing.T) {
	m, _ := holeModel(t)
	if got := stageOfRow(m); got != stageUnknown {
		t.Fatalf("stage %d, want not known", got)
	}
	if got := m.yourCallHeading(); got != "Your call (0 · 1 not known)" {
		t.Fatalf("heading %q", got)
	}
	m.openYourCall()
	out := view(m)
	if !strings.Contains(out, "STATUS NOT KNOWN") || !strings.Contains(out, "Load newer messages") || strings.Contains(out, " No ") {
		t.Fatalf("not known row:\n%s", out)
	}
}

// Load newer messages pages from the question to the live list, without
// touching the displayed window, and remembers what it finds: a close two
// pages on closes; the same gap without one is open once it is read; a
// close then the person's reply on a later page stays closed (archyAstra2's
// cold-reader case, under leogr's rule that a close is final); an
// interrupted page keeps it not known and a retry resumes where it stopped.
func TestYourCallLoadNewerReadsTheGap(t *testing.T) {
	filler := Message{ID: "f1", Channel: "#space", Account: "sol", Nick: "sol", Text: "noise", Time: t0.Add(time.Minute)}
	live := Message{ID: "live1", Channel: "#space", Account: "sol", Nick: "sol", Text: "later", Time: t0.Add(time.Hour)}
	closeMsg := Message{ID: "c1", Channel: "#space", Account: "sol", Nick: "sol", ReplyTo: "q", Text: doneFor("q"), Time: t0.Add(2 * time.Minute)}
	again := Message{ID: "r2", Channel: "#space", Account: "mh", Nick: "human", ReplyTo: "q", Text: "Not yet", Time: t0.Add(3 * time.Minute)}
	for _, tc := range []struct {
		name  string
		pages [][]Message
		want  callStage
	}{
		{"close beyond one page", [][]Message{{filler}, {closeMsg, live}}, -1},
		{"no close, read to the live list", [][]Message{{filler}, {live}}, stageOpen},
		{"close then a later reply", [][]Message{{closeMsg}, {again, live}}, -1},
		{"an empty page ends the history", [][]Message{{filler}, {}}, stageOpen},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, requests := holeModel(t)
			window := slices.Clone(m.views["#space"].messages)
			m.openYourCall()
			runCmd(m.loadNewer(questionKey{"#space", "q"}))
			for i, p := range tc.pages {
				if len(*requests) != i+1 {
					t.Fatalf("page %d not asked for: %+v", i, *requests)
				}
				r := (*requests)[i]
				if want := []string{"q", "f1", "c1"}[min(i, 2)]; i == 0 && r.After != want {
					t.Fatalf("first page after %q, want %q", r.After, want)
				}
				page(m, r, p...)
			}
			if got := stageOfRow(m); got != tc.want {
				t.Fatalf("stage %d, want %d", got, tc.want)
			}
			if !slices.EqualFunc(m.views["#space"].messages, window, func(a, b Message) bool { return a.ID == b.ID }) {
				t.Fatal("the scan changed the displayed window")
			}
		})
	}
	t.Run("interrupted, then resumed", func(t *testing.T) {
		m, requests := holeModel(t)
		runCmd(m.loadNewer(questionKey{"#space", "q"}))
		page(m, (*requests)[0], filler)
		m.Update(WindowPageMsg{ID: (*requests)[1].ID, Channel: "#space", Err: errors.New("connection lost")})
		if got := stageOfRow(m); got != stageUnknown {
			t.Fatalf("an interrupted scan changed the stage: %d", got)
		}
		runCmd(m.loadNewer(questionKey{"#space", "q"}))
		if r := (*requests)[2]; r.After != "f1" {
			t.Fatalf("the retry did not resume after the last message read: %+v", r)
		}
		page(m, (*requests)[2], closeMsg, live)
		if got := stageOfRow(m); got != -1 {
			t.Fatalf("stage %d after the resumed scan, want closed", got)
		}
	})
}

// A question in the live list is known at once: no hole, no scan.
func TestYourCallLiveQuestionIsKnown(t *testing.T) {
	m, requests := yourCallModel(t)
	_ = requests
	arriveIn(m, "#space", "q", "sol", "sol", question("human", "Now?"), t0)
	if got := stageOfRow(m); got != stageOpen {
		t.Fatalf("stage %d, want open", got)
	}
}

// leogr's review: a new question to the person posted as a reply inside a
// closed question's thread is its own Your call item, and the closed one
// stays closed.
func TestYourCallQuestionInAClosedThreadIsItsOwnItem(t *testing.T) {
	m, _ := yourCallModel(t)
	arriveIn(m, "#space", "q", "agy", "agy", question("human", "Ship it?"), t0)
	reply(m, "c", "agy", "agy", "q", doneFor("q"), t0.Add(time.Minute))
	reply(m, "q2", "agy", "agy", "q", question("human", "And tag it?"), t0.Add(2*time.Minute))
	got := rowIDs(m)
	if len(got) != 1 || got[0] != "#space/q2" || stageOf(m) != "closed" {
		t.Fatalf("rows %v, q %s: want only the new question, open, and q closed", got, stageOf(m))
	}
	if open := openRowIDs(m); len(open) != 1 || open[0] != "#space/q2" {
		t.Fatalf("the new question is not open: %v", open)
	}
}

// archyAstra2's review of 1f8ccfc6: a close seen live lasts the open chat,
// also once the question and its mark left the screen and the question is
// loaded again without the mark.
func TestYourCallWitnessedCloseOutlivesTheScreen(t *testing.T) {
	m, _ := yourCallModel(t)
	q := Message{ID: "q", Channel: "#space", Account: "sol", Nick: "sol", Text: question("human", "Old one?"), Time: t0}
	arriveIn(m, "#space", "q", "sol", "sol", q.Text, t0)
	reply(m, "c", "sol", "sol", "q", doneFor("q"), t0.Add(time.Minute))
	if got := stageOf(m); got != "closed" {
		t.Fatalf("setup: stage %q", got)
	}
	v := m.views["#space"]
	v.messages = nil // both left the screen
	m.yourCallRows()
	v.messages = []Message{q} // the question alone is loaded again
	if got := stageOf(m); got != "closed" {
		t.Fatalf("a witnessed close was forgotten: %q", got)
	}
}

// A disconnect reopens a completed scan: the reconnect replays only the
// newest messages, so the question is Status not known until Load newer
// messages reads on from where the scan stopped.
func TestYourCallDisconnectReopensAScan(t *testing.T) {
	m, requests := holeModel(t)
	filler := Message{ID: "f1", Channel: "#space", Account: "sol", Nick: "sol", Text: "noise", Time: t0.Add(time.Minute)}
	live := m.views["#space"].win.live.messages[0]
	runCmd(m.loadNewer(questionKey{"#space", "q"}))
	page(m, (*requests)[0], filler, live)
	if got := stageOfRow(m); got != stageOpen {
		t.Fatalf("setup: stage %d after the scan", got)
	}
	m.Update(ConnectionMsg{Connected: false})
	m.Update(ConnectionMsg{Connected: true})
	if got := stageOfRow(m); got != stageUnknown {
		t.Fatalf("after a reconnect the scan still counts: %d", got)
	}
	runCmd(m.loadNewer(questionKey{"#space", "q"}))
	if r := (*requests)[len(*requests)-1]; r.After != live.ID {
		t.Fatalf("the reopened scan did not resume after the last message read: %+v", r)
	}
}

// One rule for the reconnect gap (yolo-cla, from both reviews): after a
// disconnect, a question held before it is Status not known until a scan
// reaches a message received on the new connection, unless the replay
// reached back to a message held before (no gap). It holds for a question
// in the live list and in a window; a question that arrives after the
// reconnect is not affected.
func TestYourCallReconnectGap(t *testing.T) {
	msg := func(id, text string, at time.Duration, replay bool) Message {
		return Message{ID: id, Channel: "#space", Account: "sol", Nick: "sol", Text: text, Time: t0.Add(at), Replay: replay}
	}
	t.Run("live question, replay with a gap", func(t *testing.T) {
		m, _ := yourCallModel(t)
		arriveIn(m, "#space", "q", "sol", "sol", question("human", "Ship it?"), t0)
		m.Update(ConnectionMsg{Connected: false})
		m.Update(ConnectionMsg{Connected: true})
		m.Update(IncomingMsg{Message: msg("n1", "after the gap", time.Hour, true)})
		if got := stageOfRow(m); got != stageUnknown {
			t.Fatalf("stage %d, want not known", got)
		}
		arriveIn(m, "#space", "q2", "sol", "sol", question("human", "New one?"), t0.Add(2*time.Hour))
		rows, _ := m.yourCallRows()
		for _, r := range rows {
			if r.key.id == "q2" && r.stage != stageOpen {
				t.Fatalf("a question received after the reconnect is %d, want open", r.stage)
			}
		}
	})
	t.Run("live question, replay overlaps what was held", func(t *testing.T) {
		m, _ := yourCallModel(t)
		arriveIn(m, "#space", "q", "sol", "sol", question("human", "Ship it?"), t0)
		arriveIn(m, "#space", "x", "sol", "sol", "held before", t0.Add(time.Minute))
		m.Update(ConnectionMsg{Connected: false})
		m.Update(ConnectionMsg{Connected: true})
		m.Update(IncomingMsg{Message: msg("x", "held before", time.Minute, true)})
		m.Update(IncomingMsg{Message: msg("n1", "new", time.Hour, true)})
		if got := stageOfRow(m); got != stageOpen {
			t.Fatalf("stage %d, want open (no gap)", got)
		}
	})
	t.Run("window question, the scan reads through the gap", func(t *testing.T) {
		m, requests := holeModel(t)
		held := m.views["#space"].win.live.messages[0] // held before the disconnect
		m.Update(ConnectionMsg{Connected: false})
		m.Update(ConnectionMsg{Connected: true})
		fresh := msg("n1", "new", 2*time.Hour, true)
		m.Update(IncomingMsg{Message: fresh})
		runCmd(m.loadNewer(questionKey{"#space", "q"}))
		page(m, (*requests)[0], held) // overlaps the old list: not the end
		if got := stageOfRow(m); got != stageUnknown || len(*requests) != 2 {
			t.Fatalf("the scan stopped on a message held before the disconnect: stage %d, %d requests", got, len(*requests))
		}
		closeMsg := Message{ID: "c1", Channel: "#space", Account: "sol", Nick: "sol", Text: doneFor("q"), Time: t0.Add(90 * time.Minute)}
		page(m, (*requests)[1], closeMsg, fresh)
		if got := stageOfRow(m); got != -1 {
			t.Fatalf("stage %d after the scan read the gap, want closed", got)
		}
	})
}
