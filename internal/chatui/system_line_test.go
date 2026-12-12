package chatui

import (
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

func TestPlainSystemRowsAreOneDimEventRowEach(t *testing.T) {
	m, asked, _ := activityRoom(t, 120)
	before := len(*asked)
	day := restyleDay()
	for i, s := range []SystemSeverity{SystemInfo, SystemWarning, SystemError} {
		m.Update(IncomingMsg{Message: Message{ID: restyleID(30 + i), Channel: "#space", Text: "chat server restarted https://example.com @human",
			Time: day.Add(time.Duration(20+i) * time.Minute), Delivery: Confirmed, Replay: true, System: &SystemLine{Severity: s}}})
	}
	m.View()
	var rows []transcriptRow
	for _, row := range m.lastTranscript {
		if i := m.indexOf(row.key); i >= 0 && m.messages[i].System != nil {
			rows = append(rows, row)
		}
	}
	if len(rows) != 3 {
		t.Fatalf("%d system rows: %+v", len(rows), rows)
	}
	for i, want := range []struct {
		mark  string
		color spaceview.Color
	}{{"·", m.theme.Label}, {"!", m.theme.Warn}, {"✗", m.theme.Bad}} {
		row := rows[i]
		text := runsText(row.runs)
		if row.kind != rowEvent || !strings.HasPrefix(text, strings.Repeat(" ", bodyIndent)+want.mark+" chat server restarted") || row.runs[1].Style.FG != want.color {
			t.Fatalf("row %d: %v %q", i, row.kind, text)
		}
		for _, r := range row.runs {
			if r.Act.Kind != 0 {
				t.Fatalf("row %d offers an action: %+v", i, r.Act)
			}
		}
	}
	for _, f := range (*asked)[before:] {
		if f.Line != "yoloctl activity yolospace --operation op-3" { // the failed Activity line's own chip
			t.Fatalf("a plain system row asked the host for a card: %+v", f)
		}
	}
}

// Neither an Activity line nor a plain system row raises the unread count,
// a mention, the "N new" jump or a filter's hidden +N, or is kept by For me.
func TestEventRowsAreNeverUnreadNewOrForMe(t *testing.T) {
	m, _, _ := activityRoom(t, 120)
	m.follow = false
	at := restyleDay().Add(time.Hour)
	activity := Activity{Outcome: ActivityFailed, Sentence: "box start qa-1 failed @leogr", Operation: "op-9"}
	m.Update(IncomingMsg{Message: Message{ID: "live-activity", Channel: "#space", Text: activity.Sentence, Time: at, Activity: &activity}})
	m.Update(IncomingMsg{Message: Message{ID: "live-system", Channel: "#space", Text: "server notice @leogr", Time: at, System: &SystemLine{Severity: SystemWarning}}})
	if m.unread != 0 || m.unreadMentions != 0 {
		t.Fatalf("event rows counted: unread %d, mentions %d", m.unread, m.unreadMentions)
	}
	m.Update(IncomingMsg{Message: Message{ID: "live-peer", Channel: "#space", Account: "peer", Nick: "peer", Text: "hello", Time: at}})
	if m.unread != 1 {
		t.Fatalf("an ordinary message is unread: %d", m.unread)
	}
	m.filter = &messageFilter{picks: []filterPick{{account: m.opts.Account}}}
	for _, i := range []int{m.indexOfID("live-activity"), m.indexOfID("live-system")} {
		if i < 0 || m.matches(&m.messages[i], m.bindings()) {
			t.Fatalf("For me keeps an event row: %d", i)
		}
	}
	m.Update(IncomingMsg{Message: Message{ID: "late-system", Channel: "#space", Text: "late", Time: at, System: &SystemLine{Severity: SystemInfo}}})
	if m.filter.hiddenNew != 0 {
		t.Fatalf("an event row raised the hidden count: %d", m.filter.hiddenNew)
	}
}

// An arrival in a channel that is not shown counts in the panel; an event
// row there does not.
func TestEventRowsElsewhereLeaveThePanelCount(t *testing.T) {
	m, _, _ := channelModel(t)
	alt(m, '2')
	m.Update(IncomingMsg{Message: Message{ID: "s1", Channel: "#space", Text: "box start qa-1 failed", System: &SystemLine{Severity: SystemError}}})
	a := Activity{Outcome: ActivityDone, Sentence: "box restart sol5", Operation: "op-1"}
	m.Update(IncomingMsg{Message: Message{ID: "s2", Channel: "#space", Text: a.Sentence, Activity: &a}})
	if v := m.views["#space"]; v.unread != 0 || v.unreadMentions != 0 {
		t.Fatalf("event rows counted elsewhere: %d", v.unread)
	}
	m.Update(IncomingMsg{Message: Message{ID: "s3", Channel: "#space", Nick: "x", Account: "mx", Text: "hello"}})
	if v := m.views["#space"]; v.unread != 1 {
		t.Fatalf("an ordinary arrival elsewhere: %d", v.unread)
	}
}

// An event row is never listed in Your call, whatever its text says.
func TestEventRowsAreNotInYourCall(t *testing.T) {
	m, _ := yourCallModel(t)
	m.Update(IncomingMsg{Message: Message{ID: "s", Channel: "#space", Account: "sol", Nick: "sol", Text: question("human", "Restart?"), Time: t0, System: &SystemLine{Severity: SystemInfo}}})
	arriveIn(m, "#build", "b", "sol", "sol", question("human", "Build?"), t0.Add(time.Minute))
	if ids := rowIDs(m); len(ids) != 1 || ids[0] != "#build/b" {
		t.Fatalf("Your call lists %v", ids)
	}
}

// Neither kind of event row is an action's target. Following the tail, Reply
// and Open act on the newest ordinary message; a channel holding only event
// rows offers no target; a jump that lands on an event row selects nothing to
// act on. The failed line's own chip is unchanged (its own test).
func TestEventRowsAreNeverActionTargets(t *testing.T) {
	m, _, _ := activityRoom(t, 120)
	m.follow, m.picked = true, false
	var links []string
	m.opts.OpenLink = func(url string) tea.Cmd { links = append(links, url); return nil }
	human := ""
	for _, msg := range m.messages {
		if !msg.eventLine() {
			human = msg.ID
		}
	}
	m.Update(IncomingMsg{Message: Message{ID: "sys-link", Channel: "#space", Text: "See https://example.com/status", System: &SystemLine{Severity: SystemInfo}}})
	m.View()
	press(m, 'r', tea.ModCtrl)
	if human == "" || m.replyTo != human {
		t.Errorf("Ctrl+R targets %q, want the newest ordinary message %q", m.replyTo, human)
	}
	press(m, 'o', tea.ModCtrl)
	if slices.Contains(links, "https://example.com/status") {
		t.Errorf("Ctrl+O opened an event row's link: %v", links)
	}
	if !m.selectLoaded("sys-link") || m.selectedMessage() != nil || len(m.messageActions()) != 0 {
		t.Errorf("a jump to an event row gave it actions: %+v", m.selectedMessage())
	}

	only, _, _ := channelModel(t)
	alt(only, '2')
	only.opts.OpenLink = func(url string) tea.Cmd { links = append(links, url); return nil }
	links = nil
	failed := Activity{Outcome: ActivityFailed, Sentence: "box start qa-1 failed https://example.com/qa", Operation: "op-9"}
	only.Update(IncomingMsg{Message: Message{ID: "b1", Channel: "#build", Text: "https://example.com/build", System: &SystemLine{Severity: SystemWarning}}})
	only.Update(IncomingMsg{Message: Message{ID: "b2", Channel: "#build", Text: failed.Sentence, Activity: &failed}})
	only.View()
	press(only, 'r', tea.ModCtrl)
	press(only, 'o', tea.ModCtrl)
	if only.replyTo != "" || len(links) != 0 || only.selectedMessage() != nil {
		t.Errorf("an event-only channel gave a target: reply %q, links %v", only.replyTo, links)
	}
}

func TestSystemRecordDeduplicationIsPerTabAndByID(t *testing.T) {
	m, _, _ := channelModel(t)
	for _, channel := range []string{"#build", "#space"} {
		message := Message{ID: "shared", Channel: channel, Text: "Build complete", System: &SystemLine{Severity: SystemInfo}}
		m.Update(IncomingMsg{Message: message})
		message.Replay = true
		m.Update(IncomingMsg{Message: message})
	}
	for _, channel := range []string{"#build", "#space"} {
		m.within(channel, func() {
			if len(m.messages) != 1 || m.messages[0].ID != "shared" {
				t.Fatalf("%s after replay: %+v", channel, m.messages)
			}
		})
	}
	m.Update(IncomingMsg{Message: Message{ID: "another", Channel: "#build", Text: "Build complete", System: &SystemLine{Severity: SystemInfo}}})
	m.within("#build", func() {
		if len(m.messages) != 2 || m.messages[0].ID == m.messages[1].ID {
			t.Fatalf("same text with distinct IDs: %+v", m.messages)
		}
	})
}

// A SYSTEM record that is not an Activity line is one dim event row: its
// severity's mark, its text and the time; no sender, no chip, no link.
