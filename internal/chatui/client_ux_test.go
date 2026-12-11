package chatui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// view is the pane's text; a chip's non-breaking spaces read as spaces.
func view(m *Model) string { return nbsp.Replace(ansi.Strip(m.View().Content)) }

var nbsp = strings.NewReplacer("\u00a0", " ")

func TestCtrlCRequiresConfirmationAndKeepsTheDraft(t *testing.T) {
	m, _ := readyModel()
	paste(m, "unsent work")
	if cmd := press(m, 'c', tea.ModCtrl); cmd != nil {
		t.Fatal("a single Ctrl+C quit")
	}
	if m.Draft() != "unsent work" || !strings.Contains(m.notice, "again") || !strings.Contains(m.notice, "draft") {
		t.Fatalf("first Ctrl+C must warn and keep the draft: %q", m.notice)
	}
	press(m, 'x', 0) // any other key disarms
	if cmd := press(m, 'c', tea.ModCtrl); cmd != nil {
		t.Fatal("disarmed Ctrl+C quit")
	}
	if cmd := press(m, 'c', tea.ModCtrl); cmd == nil {
		t.Fatal("confirmed Ctrl+C did not quit")
	}
}

// Real printable key events carry Text and take the committed-data path, which
// must disarm quit like any other key.
func TestTypedComposedAndPastedInputDisarmQuit(t *testing.T) {
	for _, input := range []struct {
		name, text string
		msgs       []tea.Msg
	}{
		{"typed", "y", []tea.Msg{tea.KeyPressMsg(tea.Key{Code: 'y', Text: "y"})}},
		{"shifted", "Y", []tea.Msg{tea.KeyPressMsg(tea.Key{Code: 'y', ShiftedCode: 'Y', Mod: tea.ModShift, Text: "Y"})}},
		{"composed", "語", []tea.Msg{tea.KeyPressMsg(tea.Key{Code: tea.KeyExtended, Text: "語"})}},
		{"paste", "a\nb", []tea.Msg{tea.PasteMsg{Content: "a\nb"}}},
		{"bracketed keys", "a\nb", []tea.Msg{tea.PasteStartMsg{}, tea.KeyPressMsg(tea.Key{Code: 'a', Text: "a"}), tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}), tea.KeyPressMsg(tea.Key{Code: 'b', Text: "b"}), tea.PasteEndMsg{}}},
	} {
		t.Run(input.name, func(t *testing.T) {
			m, _ := readyModel()
			paste(m, "draft ")
			if cmd := press(m, 'c', tea.ModCtrl); cmd != nil {
				t.Fatal("a single Ctrl+C quit")
			}
			for _, msg := range input.msgs {
				m.Update(msg)
			}
			if m.Draft() != "draft "+input.text {
				t.Fatalf("input was not committed to the draft: %q", m.Draft())
			}
			if cmd := press(m, 'c', tea.ModCtrl); cmd != nil {
				t.Fatal("Ctrl+C after new input quit and lost the changed draft")
			}
			if cmd := press(m, 'c', tea.ModCtrl); cmd == nil {
				t.Fatal("two consecutive Ctrl+C presses must still quit")
			}
		})
	}
}

func TestIdentityMapNamesAuthorsAndSourceShowsAccounts(t *testing.T) {
	m, _ := readyModel()
	m.opts.Now = func() time.Time { return time.Unix(0, 0) }
	m.opts.Identities = map[string]Identity{"mhuman": {Name: "leogr", Human: true}, "mopus": {Name: "opus"}}
	m.Update(IncomingMsg{Message: Message{ID: "a", Account: "mopus", Nick: "opus", Text: "verified", Time: time.Unix(0, 0)}})
	m.Update(IncomingMsg{Message: Message{ID: "b", Account: "mstranger", Nick: "opus", Text: "same nick", Time: time.Unix(0, 0), ReplyTo: "a"}})
	out := view(m)
	// Trusted names carry their glyph; an unknown account shows only its
	// dim plain nick, with no glyph, mark or qualifier label.
	clock := time.Unix(0, 0).Local().Format("15:04")
	if !strings.Contains(out, "●  opus  "+clock) || !strings.Contains(out, "   opus  "+clock) || strings.Contains(out, "?  opus") || strings.Contains(out, "unverified") || strings.Contains(out, "✓") {
		t.Fatalf("trusted and untrusted authors must differ:\n%s", out)
	}
	if !strings.Contains(out, "↳ opus: verified") || strings.Contains(out, "mopus") {
		t.Fatalf("reply label should name its author without raw accounts:\n%s", out)
	}
	press(m, 's', tea.ModCtrl)
	if out := view(m); !strings.Contains(out, "opus(mopus)") || !strings.Contains(out, "reply a") {
		t.Fatalf("source mode shows raw identity and reference:\n%s", out)
	}
	if got := time.Unix(0, 0).Local().Format("15:04"); !strings.Contains(view(m), got) {
		t.Fatal("timestamps render in local time")
	}
}

func TestRosterAndMentionCompletion(t *testing.T) {
	m, _ := readyModel()
	m.opts.Identities = map[string]Identity{"mopus": {Name: "opus"}}
	m.Update(MembersMsg{Members: []Member{{Nick: "opus", Account: "mopus", Op: true}, {Nick: "orchestrator"}, {Nick: "sol"}}})
	out := view(m)
	if _, heading := lineWith(t, m, "PARTICIPANTS"); !strings.Contains(heading, "3") || strings.Contains(strings.SplitN(out, "\n", 2)[0], "online") {
		t.Fatalf("the panel heading, not the header, shows the roster count:\n%s", out)
	}
	// Participants are open by default at 80 columns: operators first, then
	// others alphabetically; unknown accounts carry no glyph or qualifier.
	if !strings.Contains(out, "PARTICIPANTS") || strings.Index(out, "opus") > strings.Index(out, "orchestrator") || !strings.Contains(out, "@opus") || strings.Contains(out, "@ operator") || strings.Contains(out, "unverified") || strings.Contains(out, "?") {
		t.Fatalf("roster panel:\n%s", out)
	}
	paste(m, "ping @so")
	if m.suggest == nil || m.suggest.items[0].label != "@sol" {
		t.Fatal("mention suggestions must open while typing, before Tab")
	}
	press(m, tea.KeyTab, 0)
	if m.Draft() != "ping @sol " {
		t.Fatalf("unique completion: %q", m.Draft())
	}
	paste(m, "@o")
	if m.suggest == nil || len(m.suggest.items) != 2 || m.suggest.items[0].label != "@opus" {
		t.Fatalf("ambiguous mentions list operators first: %+v", m.suggest)
	}
	press(m, tea.KeyDown, 0)
	press(m, tea.KeyTab, 0)
	if m.Draft() != "ping @sol @orchestrator " {
		t.Fatalf("keyboard choice inserts the highlighted nick: %q", m.Draft())
	}
	if err := m.SetDraft("\tcode"); err != nil {
		t.Fatal(err)
	}
	m.editor.cursor = 0
	press(m, tea.KeyTab, 0)
	if m.Draft() != "\t\tcode" {
		t.Fatalf("Tab still indents outside an @mention: %q", m.Draft())
	}
}

func TestPeoplePanelKeepsTheReadingPosition(t *testing.T) {
	m, _ := readyModel() // 80 columns: the default side panel narrows the transcript.
	m.Update(MembersMsg{Members: []Member{{Nick: "opus"}, {Nick: "sol"}}})
	m.Update(IncomingMsg{Message: Message{ID: "wrapped", Text: strings.Repeat("reading ", 600)}})
	m.Update(IncomingMsg{Message: Message{ID: "newest", Text: "newest"}})
	m.View()
	m.moveScroll(-10)
	m.View()
	reading := m.lastTranscript[m.scroll]
	if m.follow || reading.key != "server:wrapped" || reading.offset == 0 {
		t.Fatalf("fixture must read inside wrapped text: %+v", reading)
	}
	press(m, 'p', tea.ModCtrl)
	m.View()
	row := m.lastTranscript[m.scroll]
	if m.rosterOpen || row.key != reading.key || row.line != reading.line || row.offset > reading.offset {
		t.Fatalf("closing the panel moved the reading position: before=%+v after=%+v", reading, row)
	}
	if next := m.scroll + 1; next < len(m.lastTranscript) && m.lastTranscript[next].key == reading.key && m.lastTranscript[next].line == reading.line && m.lastTranscript[next].offset <= reading.offset {
		t.Fatalf("the top row must be the one containing the reading position: %+v", m.lastTranscript[next])
	}
	press(m, 'p', tea.ModCtrl)
	m.View()
	if row := m.lastTranscript[m.scroll]; !m.rosterOpen || row.key != reading.key || row.line != reading.line || row.offset != reading.offset {
		t.Fatalf("reopening the panel must restore the reading row: before=%+v after=%+v", reading, row)
	}
}

func TestOlderPagesInsertBeforeHistoryWithoutUnread(t *testing.T) {
	r := newJumpRig(t, "#space")
	m := r.m
	r.history("#space", 3, 4)
	press(m, tea.KeyPgUp, 0)
	if q := r.last(); q.Before != mid(3) || !q.Window {
		t.Fatalf("PgUp requests the page before the oldest ID: %+v", q)
	}
	press(m, tea.KeyPgUp, 0)
	if len(r.calls) != 1 {
		t.Fatal("only one older page is outstanding")
	}
	q := r.last()
	m.Update(WindowPageMsg{ID: q.ID, Channel: q.Channel, Messages: msgs(q.Channel, 1, 2)})
	if got := strings.Join(ids(m.Messages()), " "); got != "msg-001 msg-002 msg-003 msg-004" || m.unread != 0 || m.win.edge != nil {
		t.Fatalf("older page order/unread: %s unread=%d", got, m.unread)
	}
	m.View()
	m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	m.View()
	m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	q = r.last()
	if len(r.calls) != 2 || q.Before != mid(1) {
		t.Fatalf("wheel at the top requests the next page: %+v", r.calls)
	}
	m.Update(WindowPageMsg{ID: q.ID, Channel: q.Channel})
	press(m, tea.KeyPgUp, 0)
	if len(r.calls) != 2 || !strings.Contains(strings.ToLower(view(m)), "beginning of retained history") {
		t.Fatal("an empty page ends paging visibly")
	}
}

func TestOlderPageEndsOnlyItsOwnWait(t *testing.T) {
	for _, newer := range []string{"", "A later warning"} {
		t.Run(fmt.Sprintf("newer=%q", newer), func(t *testing.T) {
			r := newJumpRig(t, "#space")
			m := r.m
			r.history("#space", 2, 2)
			press(m, tea.KeyPgUp, 0)
			q := r.last()
			if !strings.Contains(view(m), "Loading older history") {
				t.Fatalf("older page did not start its wait: %+v, %q", q, m.notice)
			}
			m.Update(WindowPageMsg{ID: "stale", Channel: q.Channel, Messages: msgs(q.Channel, 1, 1)})
			if m.win.edge == nil || m.noticeLevel != levelWait || m.notice == "" {
				t.Fatal("stale page finished the current wait")
			}
			if newer != "" {
				m.say(levelWarn, newer)
			}
			m.Update(WindowPageMsg{ID: q.ID, Channel: q.Channel, Messages: msgs(q.Channel, 1, 1)})
			if got := strings.Join(ids(m.Messages()), " "); got != "msg-001 msg-002" || m.win.edge != nil {
				t.Fatalf("page did not insert the older row and settle: %s", got)
			}
			if m.notice != newer || newer != "" && m.noticeLevel != levelWarn {
				t.Fatalf("notice after page = %q, want %q", m.notice, newer)
			}
			if frame := view(m); m.status.running || strings.Contains(frame, "Loading older history") {
				t.Fatal("completed page still displays progress")
			}
		})
	}
}

func TestOlderPageShortenedByLinesKeepsTheContiguousNearSide(t *testing.T) {
	r := newJumpRig(t, "#space")
	m := r.m
	r.history("#space", 51, 51)
	press(m, tea.KeyPgUp, 0)
	q := r.last()
	page := msgs(q.Channel, 1, 50)
	for i := range page {
		page[i].Text = strings.Repeat("x\n", 1023) + "x"
	}
	m.Update(WindowPageMsg{ID: q.ID, Channel: q.Channel, Messages: page})
	shown := m.Messages()
	if len(shown) != 32 || shown[0].ID != mid(19) || shown[len(shown)-1].ID != mid(50) || m.historyAtStart() {
		t.Fatalf("shortened page: %d rows, IDs %v", len(shown), ids(shown))
	}
	for i, row := range shown {
		if row.ID != mid(19+i) {
			t.Fatalf("the kept part has a hole: %v", ids(shown))
		}
	}
}

func TestLiveArrivalsStayInTheirListWhileAnOlderPageLoads(t *testing.T) {
	r := newJumpRig(t, "#space")
	m := r.m
	r.history("#space", 51, 306)
	for i := 0; i < maxMessages && len(r.calls) == 0; i++ {
		press(m, tea.KeyPgUp, 0)
		m.View()
	}
	q := r.last()
	r.arrive("#space", 307, 308)
	m.Update(WindowPageMsg{ID: q.ID, Channel: q.Channel, Messages: msgs(q.Channel, 1, 50)})
	if m.messages[0].ID != mid(1) || m.messages[len(m.messages)-1].ID != mid(256) {
		t.Fatalf("page displaced the wrong reading rows: %v", ids(m.messages))
	}
	if live := m.liveMessages(); len(live) != maxMessages || live[0].ID != mid(53) || live[len(live)-1].ID != mid(308) {
		t.Fatalf("the live arrivals did not keep their own bounded list: %v", ids(live))
	}
}

func TestNegotiatedLimitsRefuseOverlongDraftsBeforeSending(t *testing.T) {
	m, sends := readyModel()
	m.Update(ConnectionMsg{Connected: true, MaxBytes: 64, MaxLines: 3})
	if m.editor.limit != 64 {
		t.Fatalf("negotiated byte limit not applied: %d", m.editor.limit)
	}
	paste(m, "a\nb\nc\nd")
	press(m, tea.KeyEnter, 0)
	if len(*sends) != 0 || !strings.Contains(m.notice, "accepts 3") || m.Draft() != "a\nb\nc\nd" {
		t.Fatalf("too many lines must be refused with the draft kept: %q", m.notice)
	}
	if err := m.SetDraft(strings.Repeat("x", 65)); err == nil {
		t.Fatal("draft exceeded the negotiated byte limit")
	}
}

func TestDisconnectExplainsReconnectAndUncertainty(t *testing.T) {
	m, _ := readyModel()
	paste(m, "in flight")
	press(m, tea.KeyEnter, 0)
	m.Update(ConnectionMsg{Connected: false})
	if !strings.Contains(m.notice, "rerun yoloctl chat") || !strings.Contains(m.notice, "uncertain") || m.Messages()[0].Delivery != Uncertain {
		t.Fatalf("disconnect guidance: %q", m.notice)
	}
}

func TestInlineMarkdownStylesWithoutChangingTheOriginal(t *testing.T) {
	theme := New(Options{}).theme
	for _, tc := range []struct{ in, want string }{
		{"use `go test ./...` **now** and *carefully*", "use go test ./... now and carefully"},
		{"***both*** and ~~gone~~ and ~single~", "both and gone and ~single~"},
		{"keep snake_case and a * b literal", "keep snake_case and a * b literal"},
		{"see [docs](https://example.com/x)", "see docs (https://example.com/x)"},
		{"`unclosed and **open", "`unclosed and **open"},
		{`escaped \*stars\*`, "escaped *stars*"},
	} {
		got, _ := inlineMarkdown(tc.in, spaceview.Style{FG: theme.Text}, theme)
		if got != tc.want {
			t.Errorf("%q rendered %q, want %q", tc.in, got, tc.want)
		}
	}
	m, _ := readyModel()
	original := "- item with `code`\n```\n**not bold in code**\n```"
	m.Update(IncomingMsg{Message: Message{ID: "x", Nick: "a", Text: original}})
	out := view(m)
	if !strings.Contains(out, "• item with code") || !strings.Contains(out, "**not bold in code**") {
		t.Fatalf("lists render; fenced code stays literal:\n%s", out)
	}
	if m.Messages()[0].Text != original {
		t.Fatal("rendering changed the original text")
	}
}
