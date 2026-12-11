package chatui

import (
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

func question(to, prompt string) string {
	return "@" + to + " context for " + prompt + "\n```choices\n" + prompt + "\n- Yes\n- No\n```"
}

// yourCallModel is two joined channels seen by the local account mh (nick human).
func yourCallModel(t *testing.T) (*Model, *[]Outgoing) {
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
	if x, y, ok := findCell(m, text); ok {
		return x, y
	}
	t.Fatalf("%q is not on screen:\n%s", text, view(m))
	return -1, -1
}

func arriveIn(m *Model, channel, id, account, nick, text string, at time.Time) {
	m.Update(IncomingMsg{Message: Message{ID: id, Channel: channel, Account: account, Nick: nick, Text: text, Time: at}})
}

// openRowIDs are the listed requests still open: an answered question moves
// to In resolution and is not among them.
func openRowIDs(m *Model) []string {
	rows, _ := m.yourCallRows()
	var out []string
	for _, r := range rows {
		if r.wait != nil || r.stage == stageOpen {
			out = append(out, r.key.channel+"/"+r.key.id)
		}
	}
	return out
}

func rowIDs(m *Model) []string {
	rows, _ := m.yourCallRows()
	var out []string
	for _, r := range rows {
		out = append(out, r.key.channel+"/"+r.key.id)
	}
	return out
}

var t0 = time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)

func TestYourCallDrawsWriteReplyWithChoiceButtons(t *testing.T) {
	for _, tc := range []struct {
		name  string
		width int
		wrap  bool
	}{
		{"side by side", 120, false},
		{"narrow detail", 40, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, sends := yourCallModel(t)
			m.Update(tea.WindowSizeMsg{Width: tc.width, Height: 30})
			const text = "@human Does this question show up for you?\n```choices\nDoes it show up in Your call?\n- Yes, listed\n- No, missing\n```"
			arriveIn(m, "#space", "q", "agy", "agy", text, t0)
			m.openYourCall()
			if tc.wrap {
				press(m, tea.KeyEnter, 0)
			}
			firstX, firstY := screenCell(t, m, "Yes, listed")
			lastX, lastY := screenCell(t, m, "No, missing")
			replyX, replyY := screenCell(t, m, "Write a reply")
			_, openY := screenCell(t, m, "Open message")
			_, closeY := screenCell(t, m, "Close")
			if firstY != lastY || firstX >= lastX || openY <= replyY || closeY > openY || closeY <= replyY-1 {
				t.Fatalf("choices or links out of order:\n%s", view(m))
			}
			if tc.wrap {
				if replyY != lastY+1 {
					t.Fatalf("reply button did not wrap directly after the choices:\n%s", view(m))
				}
			} else if replyY != lastY || replyX <= lastX {
				t.Fatalf("reply button is not beside the choices:\n%s", view(m))
			}

			rows := strings.Split(m.View().Content, "\n")
			choiceCells := renderedCells(rows[lastY])
			replyCells := renderedCells(rows[replyY])
			choiceBG := renderedCells(spaceview.StyleText("x", spaceview.Style{BG: m.theme.Frame}))[0].bg
			replyBG := renderedCells(spaceview.StyleText("x", spaceview.Style{BG: m.theme.Raised}))[0].bg
			if choiceCells[lastX].bg != choiceBG || replyCells[replyX].bg != replyBG || replyCells[replyX-1].bg != replyBG {
				t.Fatalf("answer and reply actions did not draw their distinct button faces:\n%s", view(m))
			}
			click(m, replyX-1, replyY)
			if m.yourCall != nil || m.name != "#space" || m.replyTo != "q" ||
				m.Draft() != "" || m.View().Cursor == nil || len(*sends) != 0 {
				t.Fatal("clicking the button padding did not open an empty reply with the cursor in it")
			}
			if msg := m.selectedMessage(); msg == nil || msg.ID != "q" {
				t.Fatal("the reply did not open at the question")
			}
			if strings.Contains(view(m), "Tab or type to edit") {
				t.Fatal("the composer still shows the prepared-reply hint")
			}
		})
	}
}

func TestYourCallListsAddressedQuestionsAcrossChannelsOldestFirst(t *testing.T) {
	m, _ := yourCallModel(t)
	arriveIn(m, "#build", "b1", "sol", "sol", question("human", "Ship it?"), t0.Add(2*time.Minute))
	arriveIn(m, "#space", "s1", "agy", "agy", question("human", "Which build?"), t0.Add(time.Minute))
	if got := rowIDs(m); !slices.Equal(got, []string{"#space/s1", "#build/b1"}) {
		t.Fatalf("rows: %v", got)
	}
	unread := m.views["#build"].unread
	paste(m, yourCallCommand)
	press(m, tea.KeyEnter, 0)
	if m.yourCall == nil || m.name != "#space" || m.views["#build"].unread != unread {
		t.Fatalf("/waiting opens the view over the current channel without reading others")
	}
	out := view(m)
	for _, want := range []string{"QUESTIONS 2", "Which build?", "Ship it?", "▸Yes ", " Write a reply ", " Open message ", " Close "} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
	press(m, tea.KeyEscape, 0)
	if m.yourCall != nil || m.name != "#space" {
		t.Fatal("Esc returns to the channel")
	}
}

func TestYourCallLeavesOutWhatIsNotAPersonalQuestion(t *testing.T) {
	m, _ := yourCallModel(t)
	m.Update(MembersMsg{Channel: "#build", Members: []Member{{Nick: "dup", Account: "a1"}}})
	for i, tc := range []struct{ account, text string }{
		{"sol", "@human FYI, the notes are ready."},
		{"sol", question("all", "Everyone?")},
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

// One resolver for For me and Your call: a nickname two accounts used, one in
// each loaded list, names nobody.
func TestYourCallAliasConflictAcrossBothLists(t *testing.T) {
	m, _ := yourCallModel(t)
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

func TestYourCallClosesOnTheWitnessedAnswerOnly(t *testing.T) {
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
			m, _ := yourCallModel(t)
			arriveIn(m, "#space", "q", "sol", "sol", question("human", "Go?"), t0)
			m.Update(IncomingMsg{Message: tc.answer})
			if got := len(openRowIDs(m)) == 0; got != tc.closed {
				t.Fatalf("moved to In resolution = %v, want %v", got, tc.closed)
			}
		})
	}
}

func TestYourCallAnswerInEitherListAndOrderClosesOnce(t *testing.T) {
	m, _ := yourCallModel(t)
	// The question is in the shown older window; the answer in the live list.
	m.Update(IncomingMsg{Message: Message{ID: "a", Channel: "#space", Account: "mh", Nick: "human", ReplyTo: "q", Text: "Yes", Time: t0.Add(time.Minute)}})
	m.showWindow([]Message{{ID: "q", Channel: "#space", Account: "sol", Nick: "sol", Text: question("human", "Go?"), Time: t0}})
	if got := openRowIDs(m); len(got) != 0 {
		t.Fatalf("answer in the other list moves it out of the open ones: %v", got)
	}
	// The answer leaves both lists; its question is still loaded: still not
	// open.
	m.onLive(func() { m.evict(0) })
	if got := openRowIDs(m); len(got) != 0 {
		t.Fatalf("a witnessed answer is remembered: %v", got)
	}
	// Reopening the older page without its answer still keeps it closed.
	m.endWindow()
	m.showWindow([]Message{{ID: "q", Channel: "#space", Account: "sol", Nick: "sol", Text: question("human", "Go?"), Time: t0}})
	if got := openRowIDs(m); len(got) != 0 || len(rowIDs(m)) != 1 {
		t.Fatalf("loading the question again reopened it: %v", got)
	}
}

func TestYourCallReceiptClosesAndUncertainKeepsOpen(t *testing.T) {
	for _, state := range []Delivery{Confirmed, Uncertain, Rejected} {
		m, sends := yourCallModel(t)
		arriveIn(m, "#space", "q", "sol", "sol", question("human", "Go?"), t0)
		m.openYourCall()
		view(m)
		press(m, tea.KeyEnter, 0)
		if len(*sends) != 1 {
			t.Fatalf("one reply sent: %v", *sends)
		}
		d := DeliveryMsg{ID: (*sends)[0].ID, Channel: "#space", State: state}
		if state == Confirmed {
			d.MessageID = "a1"
		}
		m.Update(d)
		if got := len(openRowIDs(m)) == 0; got != (state == Confirmed) {
			t.Fatalf("%s: moved to In resolution = %v", state, got)
		}
		if m.Draft() != "" || m.replyTo != "" || (*sends)[0].Text != "Yes" || (*sends)[0].ReplyTo != "q" {
			t.Fatalf("%s changed the composer or lost the outgoing answer: %+v", state, *sends)
		}
	}
}

func TestYourCallChoiceSendsLiteralReplyAndWaitsForEcho(t *testing.T) {
	m, sends := yourCallModel(t)
	m.opts.Send = func(out Outgoing) tea.Cmd {
		return func() tea.Msg {
			*sends = append(*sends, out)
			return nil
		}
	}
	paste(m, "space draft")
	m.within("#build", func() { m.edit(m.editor.insert("build draft")) })
	arriveIn(m, "#build", "q", "sol", "sol", "@human Pick?\n```choices\nSend which label?\n- /part\n- No\n```", t0)
	m.openYourCall()
	x, y := screenCell(t, m, " /part ")
	runCmd(click(m, x+1, y))
	if len(*sends) != 1 || m.yourCall == nil || m.name != "#space" || m.Draft() != "space draft" {
		t.Fatalf("expected one send with Your call and its covered draft intact: %+v", *sends)
	}
	sent := (*sends)[0]
	if sent.Channel != "#build" || sent.ReplyTo != "q" || sent.Text != "/part" || len(rowIDs(m)) != 1 {
		t.Fatalf("literal reply and pending row: %+v, %v", sent, rowIDs(m))
	}
	runCmd(click(m, x+1, y))
	_, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	runCmd(cmd)
	if len(*sends) != 1 {
		t.Fatal("another activation sent a duplicate before the echo")
	}
	m.Update(IncomingMsg{Message: Message{
		ID: "echo", ClientID: sent.ID, Channel: sent.Channel, Account: "mh", Nick: "human",
		ReplyTo: sent.ReplyTo, Text: sent.Text,
	}})
	if m.yourCall == nil || len(openRowIDs(m)) != 0 || len(rowIDs(m)) != 1 || m.views["#build"].editor.text != "build draft" || m.Draft() != "space draft" {
		t.Fatalf("echo did not move only the answered row to In resolution and preserve both drafts: %v", rowIDs(m))
	}
}

func TestYourCallKeepsAnExistingDraftInTheSourceChannel(t *testing.T) {
	m, sends := yourCallModel(t)
	arriveIn(m, "#build", "q", "sol", "sol", question("human", "Go?"), t0)
	alt(m, '2')
	paste(m, "unfinished announcement")
	alt(m, '1')
	m.openYourCall()
	x, y := screenCell(t, m, " Write a reply ")
	click(m, x+1, y)          // Write a reply meets the #build draft
	press(m, tea.KeyEnter, 0) // Open existing draft
	if m.yourCall != nil || m.name != "#build" || m.Draft() != "unfinished announcement" || !m.held {
		t.Fatalf("open existing draft: shown %s %q held %v", m.name, m.Draft(), m.held)
	}
	press(m, tea.KeyEnter, 0)
	press(m, tea.KeyEnter, 0)
	if len(*sends) != 0 {
		t.Fatalf("Enter after opening the draft sends nothing: %+v", *sends)
	}
	// Back instead leaves everything as it was.
	m2, sends2 := yourCallModel(t)
	arriveIn(m2, "#build", "q", "sol", "sol", question("human", "Go?"), t0)
	alt(m2, '2')
	paste(m2, "draft")
	alt(m2, '1')
	m2.openYourCall()
	view(m2)
	for range 2 {
		press(m2, tea.KeyRight, 0)
	}
	press(m2, tea.KeyEnter, 0) // Write a reply: keeps the #build draft
	if m2.yourCall == nil || m2.yourCall.conflict == nil || len(*sends2) != 0 {
		t.Fatal("Write a reply did not offer the existing draft without sending")
	}
	press(m2, tea.KeyRight, 0)
	press(m2, tea.KeyEnter, 0) // Back
	if m2.yourCall == nil || m2.yourCall.conflict != nil || m2.name != "#space" || m2.views["#build"].editor.text != "draft" {
		t.Fatal("Back keeps the view and the draft")
	}
}

// Both paste forms reach the reply composer opened by Write a reply.
func TestYourCallWriteReplyOpensTheComposerForPaste(t *testing.T) {
	for _, bracketed := range []bool{false, true} {
		m, _ := yourCallModel(t)
		arriveIn(m, "#build", "q", "sol", "sol", question("human", "Go?"), t0)
		paste(m, "space draft")
		m.openYourCall()
		view(m)
		for range 2 {
			press(m, tea.KeyRight, 0)
		}
		press(m, tea.KeyEnter, 0) // Write a reply in #build
		if bracketed {
			m.Update(tea.PasteStartMsg{})
			for _, r := range "after tests" {
				m.Update(tea.KeyPressMsg(tea.Key{Code: r, Text: string(r)}))
			}
			m.Update(tea.PasteEndMsg{})
		} else {
			m.Update(tea.PasteMsg{Content: "after tests"})
		}
		if m.name != "#build" || m.Draft() != "after tests" || m.views["#space"].editor.text != "space draft" {
			t.Fatalf("bracketed=%v: shown %s %q, #space %q", bracketed, m.name, m.Draft(), m.views["#space"].editor.text)
		}
	}
	// With nothing prepared, a paste edits nothing.
	m, _ := yourCallModel(t)
	m.openYourCall()
	m.Update(tea.PasteMsg{Content: "stray"})
	m.Update(tea.PasteStartMsg{})
	m.Update(tea.KeyPressMsg(tea.Key{Code: 'x', Text: "x"}))
	m.Update(tea.PasteEndMsg{})
	if m.Draft() != "" || m.views["#build"].editor.text != "" {
		t.Fatalf("a paste in the view edits nothing: %q", m.Draft())
	}
}

func TestYourCallNeedsConfirmedMembershipAndNeverJoins(t *testing.T) {
	m, sends, actions := channelModel(t)
	m.opts.Account = "mh"
	m.Update(CatalogMsg{Generation: 2, Default: "#space", Channels: []ChannelInfo{{Name: "#space"}, {Name: "#build"}, {Name: "#ops"}}, Applied: true})
	arriveIn(m, "#ops", "o1", "sol", "sol", question("human", "Unjoined?"), t0)
	arriveIn(m, "#build", "q", "sol", "sol", question("human", "Go?"), t0)
	if got := rowIDs(m); !slices.Equal(got, []string{"#build/q"}) {
		t.Fatalf("only joined channels count: %v", got)
	}
	m.openYourCall()
	view(m)
	press(m, tea.KeyEnter, 0) // prepared in #build
	m.Update(MembershipMsg{Channel: "#build", State: "kicked"})
	press(m, tea.KeyTab, 0)
	if len(*actions) != 0 || len(*sends) != 0 || m.name != "#space" {
		t.Fatalf("a kicked channel is never joined: actions %+v shown %s", *actions, m.name)
	}
}

func TestYourCallKeepsTheChannelSelectionAndCountsHiddenArrivals(t *testing.T) {
	m, _ := yourCallModel(t)
	arriveIn(m, "#space", "a", "sol", "sol", "hello", t0)
	press(m, tea.KeyUp, tea.ModAlt)
	picked, focus := m.picked, m.focus
	m.openYourCall()
	arriveIn(m, "#space", "b", "agy", "agy", "@human look", t0)
	if m.unread != 1 || m.unreadMentions != 1 {
		t.Fatalf("arrivals under the view are unread: %d %d", m.unread, m.unreadMentions)
	}
	press(m, tea.KeyEscape, 0)
	if m.picked != picked || m.focus != focus {
		t.Fatalf("selection and focus kept: picked %v focus %v", m.picked, m.focus)
	}
}

func TestYourCallRemembersAnswersSeenWhileClosed(t *testing.T) {
	m, _ := yourCallModel(t)
	v := m.views["#space"]
	arriveIn(m, "#space", "q", "sol", "sol", question("human", "Go?"), t0)
	// My answer from another client arrives while the view is closed, then
	// ordinary arrivals push it out of the loaded list.
	arriveIn(m, "#space", "a", "mh", "human", "Yes", t0)
	v.messages[1].ReplyTo = "q"
	m.observeAnswer(v.messages[1])
	v.messages = v.messages[:1]
	if got := openRowIDs(m); len(got) != 0 {
		t.Fatalf("an answer seen while closed keeps the question in resolution: %v", got)
	}
}

func TestYourCallGapAfterEvictingTheStart(t *testing.T) {
	m, _ := yourCallModel(t)
	v := m.views["#space"]
	v.historyEnd = true
	_, gaps := m.yourCallRows()
	if slices.Contains(gaps, "#space") {
		t.Fatal("history start reached: no gap")
	}
	arriveIn(m, "#space", "oldest", "sol", "sol", "start of history", t0)
	m.evict(0)
	if _, gaps := m.yourCallRows(); !slices.Contains(gaps, "#space") {
		t.Fatal("the start was evicted since: a gap again")
	}
}

func TestYourCallCachesInTheSourceChannel(t *testing.T) {
	m, _ := yourCallModel(t)
	arriveIn(m, "#build", "q", "sol", "sol", question("human", "Go?"), t0)
	m.openYourCall()
	view(m)
	if len(m.views["#space"].choices) != 0 || len(m.views["#build"].choices) != 1 {
		t.Fatalf("the source channel owns its recognition: space %d build %d", len(m.views["#space"].choices), len(m.views["#build"].choices))
	}
}

func TestYourCallFocusedActionStaysVisible(t *testing.T) {
	m, _ := yourCallModel(t)
	arriveIn(m, "#space", "q", "sol", "sol", "@human line one\nline two\nline three\nline four\n```choices\nGo?\n- Yes\n- No\n```", t0)
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 12})
	m.openYourCall()
	press(m, tea.KeyEnter, 0) // opens the request below the split
	for range 4 {
		press(m, tea.KeyRight, 0)
	}
	if out := view(m); !strings.Contains(out, " Close ") {
		t.Fatalf("the focused action is on screen:\n%s", out)
	}
}

func TestYourCallClickActsOnRelease(t *testing.T) {
	m, sends := yourCallModel(t)
	arriveIn(m, "#space", "q", "sol", "sol", question("human", "Go?"), t0)
	m.openYourCall()
	x, y := screenCell(t, m, "Close")
	m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	m.Update(tea.MouseReleaseMsg{X: 0, Y: 0, Button: tea.MouseLeft})
	if len(rowIDs(m)) != 1 || len(*sends) != 0 {
		t.Fatal("a press released elsewhere does nothing")
	}
	runCmd(click(m, x, y))
	if len(*sends) != 1 || (*sends)[0].Text != closeMarkText("ack", refFor("q")) {
		t.Fatalf("press and release on Close sends the mark: %+v", *sends)
	}
}

func TestYourCallComposerAndFooterDescribeTheView(t *testing.T) {
	m, _ := yourCallModel(t)
	arriveIn(m, "#space", "q", "sol", "sol", question("human", "Go?"), t0)
	paste(m, "my draft")
	m.openYourCall()
	out := view(m)
	if strings.Contains(out, "my draft") || strings.Contains(out, "Enter send") || !strings.Contains(out, "Enter run") || !strings.Contains(out, "Esc close") {
		t.Fatalf("the composer and footer describe the view:\n%s", out)
	}

}

func TestYourCallOpenMessageAndPickerRow(t *testing.T) {
	m, _ := yourCallModel(t)
	arriveIn(m, "#build", "q", "sol", "sol", question("human", "Go?"), t0)
	press(m, 'g', tea.ModCtrl)
	for range len(m.order) {
		press(m, tea.KeyDown, 0)
	}
	if _, row := lineWith(t, m, "Your call"); !strings.Contains(row, "›⏳ Your call") || !strings.Contains(strings.SplitN(row, "│", 2)[0], "1") {
		t.Fatalf("the panel's keyboard is on the view's row, with its count:\n%s", view(m))
	}
	press(m, tea.KeyEnter, 0)
	if m.yourCall == nil || m.name != "#space" {
		t.Fatal("the picker's last row opens the view")
	}
	press(m, 'g', tea.ModCtrl)
	press(m, tea.KeyEnter, 0) // index 0: #space
	if m.yourCall != nil || m.name != "#space" {
		t.Fatal("a channel row still opens its channel and leaves the view")
	}
	m.openYourCall()
	view(m)
	for range 5 { // Yes, No, Write a reply, Close, Dismiss as not needed
		press(m, tea.KeyRight, 0)
	}
	press(m, tea.KeyEnter, 0) // Open message
	if m.yourCall != nil || m.name != "#build" {
		t.Fatalf("Open message goes to the question: %s", m.name)
	}
}

func TestYourCallEmptyAndNarrow(t *testing.T) {
	m, _ := yourCallModel(t)
	m.openYourCall()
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
	if v := m.views["#space"]; v.editor.text != "" || m.inflight == "" || m.sentText != "No" {
		t.Fatalf("a click sends the reply: %q", v.editor.text)
	}
}

func TestYourCallPaddingRowsAreInert(t *testing.T) {
	m, sends := yourCallModel(t)
	arriveIn(m, "#space", "q", "sol", "sol", question("human", "Go?"), t0)
	m.openYourCall()
	view(m)
	for y := m.layout.inputTop - 2; y <= m.layout.inputTop+2; y++ {
		click(m, 2, y)
	}
	if m.focus == focusComposer && m.yourCall == nil || len(*sends) != 0 {
		t.Fatal("clicks around the hint reach no editor")
	}
	if h, ok := m.hitAt(2, m.layout.inputTop+1); ok && h.area == hitComposer {
		t.Fatal("no composer hit while the view is open")
	}
}

func TestYourCallUnreadStaysUntilTheChannelIsShown(t *testing.T) {
	m, _ := yourCallModel(t)
	arriveIn(m, "#build", "b", "sol", "sol", question("human", "Build?"), t0)
	m.openYourCall()
	view(m)
	arriveIn(m, "#space", "x", "agy", "agy", "@human look", t0)
	for range 2 {
		press(m, tea.KeyRight, 0)
	}
	press(m, tea.KeyEnter, 0) // Write a reply in #build
	if s := m.views["#space"]; m.name != "#build" || s.unread != 1 || s.unreadMentions != 1 {
		t.Fatalf("#space stays unread: shown %s %d %d", m.name, s.unread, s.unreadMentions)
	}
}

// An answer sent elsewhere does not discard this window's unresolved send.
func TestYourCallEscAfterTheLastRowWasAnsweredKeepsThePendingReply(t *testing.T) {
	m, _ := yourCallModel(t)
	arriveIn(m, "#build", "b", "sol", "sol", question("human", "Build?"), t0)
	m.openYourCall()
	view(m)
	press(m, tea.KeyEnter, 0)
	m.Update(IncomingMsg{Message: Message{ID: "a", Channel: "#build", Account: "mh", Nick: "human", ReplyTo: "b", Text: "No"}})
	view(m)
	press(m, tea.KeyEscape, 0)
	if m.yourCall != nil || m.inflight == "" || m.views["#build"].editor.text != "" || m.sentText != "Yes" {
		t.Fatalf("Esc closes and keeps the reply: open %v, #build %q", m.yourCall != nil, m.views["#build"].editor.text)
	}
}

// Write a reply in the covered channel shows and reads arrivals there.
func TestYourCallShowingTheCoveredChannelReadsIt(t *testing.T) {
	m, _ := yourCallModel(t)
	arriveIn(m, "#space", "q", "sol", "sol", question("human", "Go?"), t0)
	m.openYourCall()
	view(m)
	arriveIn(m, "#space", "x", "agy", "agy", "@human look", t0)
	for range 2 {
		press(m, tea.KeyRight, 0)
	}
	press(m, tea.KeyEnter, 0) // Write a reply
	if m.yourCall != nil || m.name != "#space" || m.unread != 0 || m.unreadMentions != 0 || m.Draft() != "" || m.replyTo != "q" {
		t.Fatalf("shown at the latest: %s unread %d/%d %q", m.name, m.unread, m.unreadMentions, m.Draft())
	}
}
