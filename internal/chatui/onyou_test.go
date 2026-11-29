package chatui

import (
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

func question(to, prompt string) string {
	return "@" + to + " context for " + prompt + "\n```choices\n" + prompt + "\n- Yes\n- No\n```"
}

// onYouModel is two joined channels seen by the local account mh (nick human).
func onYouModel(t *testing.T) (*Model, *[]Outgoing) {
	t.Helper()
	m, sends, _ := channelModel(t)
	m.opts.Account = "mh"
	// Wide enough for the list and the detail side by side.
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	return m, sends
}

// screenCell is the screen cell where text first appears in the drawn view, as
// a person would aim at it: its column in cells and its row.
func screenCell(t *testing.T, m *Model, text string) (int, int) {
	t.Helper()
	out := view(m)
	for y, line := range strings.Split(out, "\n") {
		if c := strings.Index(line, text); c >= 0 {
			return m.widthMethod.StringWidth(line[:c]), y
		}
	}
	t.Fatalf("%q is not on screen:\n%s", text, out)
	return -1, -1
}

func arriveIn(m *Model, channel, id, account, nick, text string, at time.Time) {
	m.Update(IncomingMsg{Message: Message{ID: id, Channel: channel, Account: account, Nick: nick, Text: text, Time: at}})
}

func rowIDs(m *Model) []string {
	rows, _ := m.onYouRows()
	var out []string
	for _, r := range rows {
		out = append(out, r.key.channel+"/"+r.key.id)
	}
	return out
}

var t0 = time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)

func TestOnYouListsAddressedQuestionsAcrossChannelsOldestFirst(t *testing.T) {
	m, _ := onYouModel(t)
	arriveIn(m, "#build", "b1", "sol", "sol", question("human", "Ship it?"), t0.Add(2*time.Minute))
	arriveIn(m, "#space", "s1", "agy", "agy", question("human", "Which build?"), t0.Add(time.Minute))
	if got := rowIDs(m); !slices.Equal(got, []string{"#space/s1", "#build/b1"}) {
		t.Fatalf("rows: %v", got)
	}
	unread := m.views["#build"].unread
	paste(m, onYouCommand)
	press(m, tea.KeyEnter, 0)
	if m.onYou == nil || m.name != "#space" || m.views["#build"].unread != unread {
		t.Fatalf("/waiting opens the view over the current channel without reading others")
	}
	out := view(m)
	for _, want := range []string{onYouTitle + " (2)", "Which build?", "Ship it?", " Yes ", " Write a reply ", " Open message ", " Dismiss "} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
	press(m, tea.KeyEscape, 0)
	if m.onYou != nil || m.name != "#space" {
		t.Fatal("Esc returns to the channel")
	}
}

func TestOnYouLeavesOutWhatIsNotAPersonalQuestion(t *testing.T) {
	m, _ := onYouModel(t)
	m.Update(MembersMsg{Channel: "#build", Members: []Member{{Nick: "dup", Account: "a1"}}})
	for i, tc := range []struct{ account, text string }{
		{"sol", "@human FYI, the notes are ready."},
		{"sol", question("all", "Everyone?")},
		{"sol", "Hi team\n@human later\n```choices\nLater?\n- A\n```"},
		{"sol", "hello @human\n```choices\nInline?\n- A\n```"},
		{"sol", "@human @agy\n```choices\nTwo at once?\n- A\n```"},
		{"mh", question("human", "Mine?")},
		{"", question("human", "Unknown sender?")},
		{"sol", question("nobody", "Unbound?")},
	} {
		arriveIn(m, "#space", "x"+string(rune('a'+i)), tc.account, "sol", tc.text, t0)
	}
	if got := rowIDs(m); len(got) != 0 {
		t.Fatalf("no personal question here: %v", got)
	}
}

// One resolver for For me and On you: a nickname two accounts used, one in
// each loaded list, names nobody.
func TestOnYouAliasConflictAcrossBothLists(t *testing.T) {
	m, _ := onYouModel(t)
	v := m.views["#space"]
	arriveIn(m, "#space", "q", "sol", "sol", question("boss", "Approve?"), t0)
	arriveIn(m, "#space", "n1", "mh", "boss", "I am boss here", t0)
	if got := rowIDs(m); len(got) != 1 {
		t.Fatalf("boss names me: %v", got)
	}
	// The other use of "boss" sits in the set-aside live list behind a window.
	v.win = &window{live: messageList{messages: []Message{{ID: "n2", Channel: "#space", Account: "other", Nick: "boss", Text: "me too"}}}}
	if got := rowIDs(m); len(got) != 0 {
		t.Fatalf("a conflicting alias in either list names nobody: %v", got)
	}
}

func TestOnYouClosesOnTheWitnessedAnswerOnly(t *testing.T) {
	for _, tc := range []struct {
		name   string
		answer Message
		closed bool
	}{
		{"my reply", Message{ID: "a", Channel: "#space", Account: "mh", Nick: "human", ReplyTo: "q", Text: "Yes"}, true},
		{"other account", Message{ID: "a", Channel: "#space", Account: "agy", Nick: "agy", ReplyTo: "q", Text: "Yes"}, false},
		{"other parent", Message{ID: "a", Channel: "#space", Account: "mh", Nick: "human", ReplyTo: "zz", Text: "Yes"}, false},
		{"other channel", Message{ID: "a", Channel: "#build", Account: "mh", Nick: "human", ReplyTo: "q", Text: "Yes"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := onYouModel(t)
			arriveIn(m, "#space", "q", "sol", "sol", question("human", "Go?"), t0)
			m.Update(IncomingMsg{Message: tc.answer})
			if got := len(rowIDs(m)) == 0; got != tc.closed {
				t.Fatalf("closed = %v, want %v", got, tc.closed)
			}
		})
	}
}

func TestOnYouAnswerInEitherListAndOrderClosesOnce(t *testing.T) {
	m, _ := onYouModel(t)
	v := m.views["#space"]
	// The question is in the shown older window; the answer in the live list.
	v.messages = []Message{{ID: "q", Channel: "#space", Account: "sol", Nick: "sol", Text: question("human", "Go?"), Time: t0}}
	v.win = &window{live: messageList{messages: []Message{
		{ID: "a", Channel: "#space", Account: "mh", Nick: "human", ReplyTo: "q", Text: "Yes", Time: t0.Add(time.Minute)},
		{ID: "q", Channel: "#space", Account: "sol", Nick: "sol", Text: question("human", "Go?"), Time: t0},
	}}}
	if got := rowIDs(m); len(got) != 0 {
		t.Fatalf("answer in the other list closes it: %v", got)
	}
	// The answer leaves both lists; its question is still loaded: still closed.
	v.win.live.messages = v.win.live.messages[1:]
	if got := rowIDs(m); len(got) != 0 {
		t.Fatalf("a witnessed answer is remembered: %v", got)
	}
	// Once the question itself is gone, nothing is kept for it.
	v.messages, v.win = nil, nil
	m.onYouRows()
	if len(m.onYouAnswered) != 0 {
		t.Fatalf("answers of unloaded questions are dropped: %v", m.onYouAnswered)
	}
}

func TestOnYouReceiptClosesAndUncertainKeepsOpen(t *testing.T) {
	for _, state := range []Delivery{Confirmed, Uncertain, Rejected} {
		m, sends := onYouModel(t)
		arriveIn(m, "#space", "q", "sol", "sol", question("human", "Go?"), t0)
		press(m, tea.KeyUp, tea.ModAlt)
		_ = m.runAction("choice:0")
		press(m, tea.KeyTab, 0)
		press(m, tea.KeyEnter, 0)
		if len(*sends) != 1 {
			t.Fatalf("one reply sent: %v", *sends)
		}
		d := DeliveryMsg{ID: (*sends)[0].ID, Channel: "#space", State: state}
		if state == Confirmed {
			d.MessageID = "a1"
		}
		m.Update(d)
		if got := len(rowIDs(m)) == 0; got != (state == Confirmed) {
			t.Fatalf("%s: closed = %v", state, got)
		}
	}
}

func TestOnYouDismissIsLocalAndKept(t *testing.T) {
	m, sends := onYouModel(t)
	arriveIn(m, "#space", "q", "sol", "sol", question("human", "Go?"), t0)
	m.openOnYou()
	view(m)
	for range 3 { // Yes, No, Write a reply, then Open message, Dismiss
		press(m, tea.KeyRight, 0)
	}
	press(m, tea.KeyRight, 0)
	press(m, tea.KeyEnter, 0)
	if len(rowIDs(m)) != 0 || len(*sends) != 0 || !strings.Contains(m.notice, "nothing was sent") {
		t.Fatalf("dismissed locally: rows %v sends %v notice %q", rowIDs(m), *sends, m.notice)
	}
	press(m, tea.KeyEscape, 0)
	alt(m, '2')
	alt(m, '1')
	m.openOnYou()
	if len(rowIDs(m)) != 0 {
		t.Fatal("a dismissal is kept across visits and switches")
	}
}

// A reply prepared from the view goes to its channel's composer and waits:
// Enter does nothing, typing opens that channel with the text, Esc discards.
func TestOnYouPreparesAnInertReplyInItsChannel(t *testing.T) {
	m, sends := onYouModel(t)
	arriveIn(m, "#build", "q", "sol", "sol", question("human", "Go?"), t0)
	m.openOnYou()
	view(m)
	press(m, tea.KeyEnter, 0) // Yes
	b := m.views["#build"]
	if b.editor.text != "Yes" || b.replyTo != "q" || !b.prepared || m.name != "#space" || m.Draft() != "" {
		t.Fatalf("prepared in #build only: %q %q %v, shown %s %q", b.editor.text, b.replyTo, b.prepared, m.name, m.Draft())
	}
	press(m, tea.KeyEnter, 0)
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter, IsRepeat: true}))
	if len(*sends) != 0 || m.onYou == nil {
		t.Fatal("Enter on a prepared reply does nothing")
	}
	press(m, tea.KeyEscape, 0)
	if b.editor.text != "" || b.replyTo != "" || b.prepared || m.onYou == nil {
		t.Fatal("Esc discards the prepared reply and stays in the view")
	}
	press(m, tea.KeyEnter, 0)
	m.Update(tea.KeyPressMsg(tea.Key{Code: ',', Text: ","}))
	if m.onYou != nil || m.name != "#build" || m.Draft() != "Yes," || m.prepared || m.replyTo != "q" {
		t.Fatalf("typing edits it in #build: shown %s %q prepared %v", m.name, m.Draft(), m.prepared)
	}
	press(m, tea.KeyEnter, 0)
	if len(*sends) != 1 || (*sends)[0].Channel != "#build" || (*sends)[0].ReplyTo != "q" || (*sends)[0].Text != "Yes," {
		t.Fatalf("reply: %+v", *sends)
	}
}

func TestOnYouKeepsAnExistingDraftInTheSourceChannel(t *testing.T) {
	m, sends := onYouModel(t)
	arriveIn(m, "#build", "q", "sol", "sol", question("human", "Go?"), t0)
	alt(m, '2')
	paste(m, "unfinished announcement")
	alt(m, '1')
	m.openOnYou()
	view(m)
	press(m, tea.KeyEnter, 0) // Yes: meets the #build draft
	press(m, tea.KeyEnter, 0) // Open existing draft
	if m.onYou != nil || m.name != "#build" || m.Draft() != "unfinished announcement" || !m.held {
		t.Fatalf("open existing draft: shown %s %q held %v", m.name, m.Draft(), m.held)
	}
	press(m, tea.KeyEnter, 0)
	press(m, tea.KeyEnter, 0)
	if len(*sends) != 0 {
		t.Fatalf("Enter after opening the draft sends nothing: %+v", *sends)
	}
	// Back instead leaves everything as it was.
	m2, _ := onYouModel(t)
	arriveIn(m2, "#build", "q", "sol", "sol", question("human", "Go?"), t0)
	alt(m2, '2')
	paste(m2, "draft")
	alt(m2, '1')
	m2.openOnYou()
	view(m2)
	press(m2, tea.KeyEnter, 0)
	press(m2, tea.KeyRight, 0)
	press(m2, tea.KeyEnter, 0) // Back
	if m2.onYou == nil || m2.onYou.conflict != nil || m2.name != "#space" || m2.views["#build"].editor.text != "draft" {
		t.Fatal("Back keeps the view and the draft")
	}
}

// Pastes, in either form, edit the prepared reply in its own channel.
func TestOnYouPasteEditsThePreparedReplyOnly(t *testing.T) {
	for _, bracketed := range []bool{false, true} {
		m, _ := onYouModel(t)
		arriveIn(m, "#build", "q", "sol", "sol", question("human", "Go?"), t0)
		paste(m, "space draft")
		m.openOnYou()
		view(m)
		press(m, tea.KeyEnter, 0) // Yes, prepared in #build
		if bracketed {
			m.Update(tea.PasteStartMsg{})
			for _, r := range ", after tests" {
				m.Update(tea.KeyPressMsg(tea.Key{Code: r, Text: string(r)}))
			}
			m.Update(tea.PasteEndMsg{})
		} else {
			m.Update(tea.PasteMsg{Content: ", after tests"})
		}
		if m.name != "#build" || m.Draft() != "Yes, after tests" || m.views["#space"].editor.text != "space draft" {
			t.Fatalf("bracketed=%v: shown %s %q, #space %q", bracketed, m.name, m.Draft(), m.views["#space"].editor.text)
		}
	}
	// With nothing prepared, a paste edits nothing.
	m, _ := onYouModel(t)
	m.openOnYou()
	m.Update(tea.PasteMsg{Content: "stray"})
	m.Update(tea.PasteStartMsg{})
	m.Update(tea.KeyPressMsg(tea.Key{Code: 'x', Text: "x"}))
	m.Update(tea.PasteEndMsg{})
	if m.Draft() != "" || m.views["#build"].editor.text != "" {
		t.Fatalf("a paste in the view edits nothing: %q", m.Draft())
	}
}

func TestOnYouNeedsConfirmedMembershipAndNeverJoins(t *testing.T) {
	m, sends, actions := channelModel(t)
	m.opts.Account = "mh"
	m.Update(CatalogMsg{Generation: 2, Default: "#space", Channels: []ChannelInfo{{Name: "#space"}, {Name: "#build"}, {Name: "#ops"}}, Applied: true})
	arriveIn(m, "#ops", "o1", "sol", "sol", question("human", "Unjoined?"), t0)
	arriveIn(m, "#build", "q", "sol", "sol", question("human", "Go?"), t0)
	if got := rowIDs(m); !slices.Equal(got, []string{"#build/q"}) {
		t.Fatalf("only joined channels count: %v", got)
	}
	m.openOnYou()
	view(m)
	press(m, tea.KeyEnter, 0) // prepared in #build
	m.Update(MembershipMsg{Channel: "#build", State: "kicked"})
	press(m, tea.KeyTab, 0)
	if len(*actions) != 0 || len(*sends) != 0 || m.name != "#space" {
		t.Fatalf("a kicked channel is never joined: actions %+v shown %s", *actions, m.name)
	}
}

func TestOnYouKeepsTheChannelSelectionAndCountsHiddenArrivals(t *testing.T) {
	m, _ := onYouModel(t)
	arriveIn(m, "#space", "a", "sol", "sol", "hello", t0)
	press(m, tea.KeyUp, tea.ModAlt)
	picked, focus := m.picked, m.focus
	m.openOnYou()
	arriveIn(m, "#space", "b", "agy", "agy", "@human look", t0)
	if m.unread != 1 || m.unreadMentions != 1 {
		t.Fatalf("arrivals under the view are unread: %d %d", m.unread, m.unreadMentions)
	}
	press(m, tea.KeyEscape, 0)
	if m.picked != picked || m.focus != focus {
		t.Fatalf("selection and focus kept: picked %v focus %v", m.picked, m.focus)
	}
}

func TestOnYouRemembersAnswersSeenWhileClosed(t *testing.T) {
	m, _ := onYouModel(t)
	v := m.views["#space"]
	arriveIn(m, "#space", "q", "sol", "sol", question("human", "Go?"), t0)
	// My answer from another client arrives while the view is closed, then
	// ordinary arrivals push it out of the loaded list.
	arriveIn(m, "#space", "a", "mh", "human", "Yes", t0)
	v.messages[1].ReplyTo = "q"
	m.observeAnswer(v.messages[1])
	v.messages = v.messages[:1]
	if got := rowIDs(m); len(got) != 0 {
		t.Fatalf("an answer seen while closed keeps the question closed: %v", got)
	}
}

func TestOnYouGapAfterEvictingTheStart(t *testing.T) {
	m, _ := onYouModel(t)
	v := m.views["#space"]
	v.historyEnd = true
	_, gaps := m.onYouRows()
	if slices.Contains(gaps, "#space") {
		t.Fatal("history start reached: no gap")
	}
	v.evictedOldest = true
	if _, gaps := m.onYouRows(); !slices.Contains(gaps, "#space") {
		t.Fatal("the start was evicted since: a gap again")
	}
}

func TestOnYouCachesInTheSourceChannel(t *testing.T) {
	m, _ := onYouModel(t)
	arriveIn(m, "#build", "q", "sol", "sol", question("human", "Go?"), t0)
	m.openOnYou()
	view(m)
	if len(m.views["#space"].choices) != 0 || len(m.views["#build"].choices) != 1 {
		t.Fatalf("the source channel owns its recognition: space %d build %d", len(m.views["#space"].choices), len(m.views["#build"].choices))
	}
}

func TestOnYouFocusedActionStaysVisibleAndTabMentions(t *testing.T) {
	m, _ := onYouModel(t)
	arriveIn(m, "#space", "x", "sol", "sol", "@human\t@agy\n```choices\nTwo?\n- A\n```", t0)
	if len(rowIDs(m)) != 0 {
		t.Fatal("tab-separated mentions address two people")
	}
	arriveIn(m, "#space", "q", "sol", "sol", "@human line one\nline two\nline three\nline four\n```choices\nGo?\n- Yes\n- No\n```", t0)
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 12})
	m.openOnYou()
	press(m, tea.KeyEnter, 0) // opens the request below the split
	for range 4 {
		press(m, tea.KeyRight, 0)
	}
	if out := view(m); !strings.Contains(out, " Dismiss ") {
		t.Fatalf("the focused action is on screen:\n%s", out)
	}
}

func TestOnYouClickActsOnRelease(t *testing.T) {
	m, sends := onYouModel(t)
	arriveIn(m, "#space", "q", "sol", "sol", question("human", "Go?"), t0)
	m.openOnYou()
	x, y := screenCell(t, m, "Dismiss")
	m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	m.Update(tea.MouseReleaseMsg{X: 0, Y: 0, Button: tea.MouseLeft})
	if len(rowIDs(m)) != 1 || len(*sends) != 0 {
		t.Fatal("a press released elsewhere does nothing")
	}
	click(m, x, y)
	if len(rowIDs(m)) != 0 {
		t.Fatal("press and release on Dismiss dismisses")
	}
}

func TestOnYouComposerAndFooterDescribeTheView(t *testing.T) {
	m, _ := onYouModel(t)
	arriveIn(m, "#space", "q", "sol", "sol", question("human", "Go?"), t0)
	paste(m, "my draft")
	m.openOnYou()
	out := view(m)
	if strings.Contains(out, "my draft") || strings.Contains(out, "Enter send") || !strings.Contains(out, "Enter run") || !strings.Contains(out, "Esc close") {
		t.Fatalf("the composer and footer describe the view:\n%s", out)
	}
	m.views["#space"].editor = editor{limit: m.editor.limit}
	press(m, tea.KeyEnter, 0) // prepared
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 20})
	if !strings.Contains(view(m), "Tab edits, then Enter · Esc discards") {
		t.Fatalf("the instruction fits 40 columns:\n%s", view(m))
	}
}

func TestOnYouOpenMessageAndPickerRow(t *testing.T) {
	m, _ := onYouModel(t)
	arriveIn(m, "#build", "q", "sol", "sol", question("human", "Go?"), t0)
	press(m, 'g', tea.ModCtrl)
	for range len(m.order) {
		press(m, tea.KeyDown, 0)
	}
	if !strings.Contains(view(m), onYouTitle+" (1)") {
		t.Fatalf("the picker lists the view with its count:\n%s", view(m))
	}
	press(m, tea.KeyEnter, 0)
	if m.onYou == nil || m.name != "#space" {
		t.Fatal("the picker's last row opens the view")
	}
	press(m, 'g', tea.ModCtrl)
	press(m, tea.KeyEnter, 0) // index 0: #space
	if m.onYou != nil || m.name != "#space" {
		t.Fatal("a channel row still opens its channel and leaves the view")
	}
	m.openOnYou()
	view(m)
	for range 3 {
		press(m, tea.KeyRight, 0)
	}
	press(m, tea.KeyEnter, 0) // Open message
	if m.onYou != nil || m.name != "#build" {
		t.Fatalf("Open message goes to the question: %s", m.name)
	}
}

func TestOnYouEmptyAndNarrow(t *testing.T) {
	m, _ := onYouModel(t)
	m.openOnYou()
	if !strings.Contains(view(m), "No requests in loaded chat or current agent reports.") {
		t.Fatalf("empty text:\n%s", view(m))
	}
	arriveIn(m, "#space", "q", "sol", "sol", question("human", "Go?"), t0)
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 20})
	if out := view(m); !strings.Contains(out, "Go?") || strings.Contains(out, " Yes ") {
		t.Fatalf("narrow: the list alone, its question but no answers:\n%s", out)
	}
	gx, gy := screenCell(t, m, "Go?")
	click(m, gx, gy)
	if out := view(m); !strings.Contains(out, "All requests (1)") || !strings.Contains(out, " Yes ") {
		t.Fatalf("a click on the row opens it:\n%s", out)
	}
	x, y := screenCell(t, m, " No ")
	click(m, x+1, y)
	if v := m.views["#space"]; v.editor.text != "No" || !v.prepared {
		t.Fatalf("a click prepares the reply: %q", v.editor.text)
	}
}

func TestOnYouPaddingRowsAreInert(t *testing.T) {
	m, sends := onYouModel(t)
	arriveIn(m, "#space", "q", "sol", "sol", question("human", "Go?"), t0)
	m.openOnYou()
	view(m)
	for y := m.layout.inputTop - 2; y <= m.layout.inputTop+2; y++ {
		click(m, 2, y)
	}
	if m.focus == focusComposer && m.onYou == nil || len(*sends) != 0 {
		t.Fatal("clicks around the hint reach no editor")
	}
	if h, ok := m.hitAt(2, m.layout.inputTop+1); ok && h.area == hitComposer {
		t.Fatal("no composer hit while the view is open")
	}
}

// Moving to another question withdraws the view's prepared action: a paste
// then edits nothing, and the reply stays prepared, inert, in its channel.
func TestOnYouPasteFollowsTheVisibleQuestion(t *testing.T) {
	m, sends := onYouModel(t)
	arriveIn(m, "#build", "b", "sol", "sol", question("human", "Build?"), t0)
	arriveIn(m, "#space", "s", "sol", "sol", question("human", "Space?"), t0.Add(time.Minute))
	m.openOnYou()
	view(m)
	press(m, tea.KeyEnter, 0) // Yes for #build
	press(m, tea.KeyDown, 0)  // the #space question
	m.Update(tea.PasteMsg{Content: ", Tuesday"})
	press(m, tea.KeyEnter, 0) // Yes for #space
	b := m.views["#build"]
	if b.editor.text != "Yes" || !b.prepared || len(*sends) != 0 || m.onYou == nil {
		t.Fatalf("#build kept its untouched reply: %q prepared %v sends %v", b.editor.text, b.prepared, *sends)
	}
	// The row of a prepared reply disappears (answered elsewhere): withdrawn.
	m2, _ := onYouModel(t)
	arriveIn(m2, "#build", "b", "sol", "sol", question("human", "Build?"), t0)
	m2.openOnYou()
	view(m2)
	press(m2, tea.KeyEnter, 0)
	m2.Update(IncomingMsg{Message: Message{ID: "a", Channel: "#build", Account: "mh", Nick: "human", ReplyTo: "b", Text: "No"}})
	m2.Update(tea.PasteMsg{Content: "x"})
	if m2.views["#build"].editor.text != "Yes" || m2.name != "#space" {
		t.Fatalf("a vanished row's reply is not edited: %q shown %s", m2.views["#build"].editor.text, m2.name)
	}
}

func TestOnYouUnreadStaysUntilTheChannelIsShown(t *testing.T) {
	m, _ := onYouModel(t)
	arriveIn(m, "#build", "b", "sol", "sol", question("human", "Build?"), t0)
	m.openOnYou()
	view(m)
	press(m, tea.KeyEnter, 0)
	arriveIn(m, "#space", "x", "agy", "agy", "@human look", t0)
	press(m, tea.KeyTab, 0) // opens #build
	if s := m.views["#space"]; m.name != "#build" || s.unread != 1 || s.unreadMentions != 1 {
		t.Fatalf("#space stays unread: shown %s %d %d", m.name, s.unread, s.unreadMentions)
	}
}

// Answered elsewhere after a reply was prepared: the view is empty, and Esc
// closes it, keeping the prepared reply in its channel.
func TestOnYouEscAfterTheLastRowWasAnsweredKeepsTheReply(t *testing.T) {
	m, _ := onYouModel(t)
	arriveIn(m, "#build", "b", "sol", "sol", question("human", "Build?"), t0)
	m.openOnYou()
	view(m)
	press(m, tea.KeyEnter, 0)
	m.Update(IncomingMsg{Message: Message{ID: "a", Channel: "#build", Account: "mh", Nick: "human", ReplyTo: "b", Text: "No"}})
	view(m)
	press(m, tea.KeyEscape, 0)
	if m.onYou != nil || m.views["#build"].editor.text != "Yes" {
		t.Fatalf("Esc closes and keeps the reply: open %v, #build %q", m.onYou != nil, m.views["#build"].editor.text)
	}
}

// A reply prepared for a question in the covered channel: showing it reads
// what arrived meanwhile.
func TestOnYouShowingTheCoveredChannelReadsIt(t *testing.T) {
	m, _ := onYouModel(t)
	arriveIn(m, "#space", "q", "sol", "sol", question("human", "Go?"), t0)
	m.openOnYou()
	view(m)
	press(m, tea.KeyEnter, 0)
	arriveIn(m, "#space", "x", "agy", "agy", "@human look", t0)
	press(m, tea.KeyTab, 0)
	if m.onYou != nil || m.name != "#space" || m.unread != 0 || m.unreadMentions != 0 || m.Draft() != "Yes" {
		t.Fatalf("shown at the latest: %s unread %d/%d %q", m.name, m.unread, m.unreadMentions, m.Draft())
	}
}
