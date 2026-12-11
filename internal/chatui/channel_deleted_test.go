package chatui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// A channel deleted while chat is open keeps its view: history and draft stay
// readable, nothing is sent, joined, paged or moved, and no later report or
// in-view reconnect reopens it for a channel created with the same name.
func TestDeletedChannelViewStaysReadOnly(t *testing.T) {
	m, sends, actions := channelModel(t)
	m.opts.LoadWindow = func(HistoryRequest) tea.Cmd { t.Fatal("history requested for a deleted channel"); return nil }
	alt(m, '2')
	m.Update(IncomingMsg{Message: Message{ID: "b1", Channel: "#build", Nick: "x", Text: "kept history"}})
	paste(m, "unsent draft")
	m.replyTo, m.replyRevision = "b1", m.replyRevision+1
	m.Update(MembershipMsg{Channel: "#build", State: "deleted"})
	v := m.views["#build"]
	if !v.deleted || m.Draft() != "unsent draft" || m.replyTo != "b1" || len(v.messages) != 1 || !strings.Contains(m.notice, "was deleted") {
		t.Fatalf("deletion lost the view, its draft or reply: deleted=%v draft=%q reply=%q notice=%q", v.deleted, m.Draft(), m.replyTo, m.notice)
	}
	if !strings.Contains(view(m), "#build was deleted") {
		t.Fatalf("the view does not show the deletion:\n%s", view(m))
	}
	press(m, tea.KeyEnter, 0)
	if len(*sends) != 0 || m.Draft() != "unsent draft" || !strings.Contains(m.notice, "read-only") {
		t.Fatalf("a deleted channel sent or dropped its draft: %v %q", *sends, m.notice)
	}
	for _, command := range []string{"/join #build", "/part", "/topic"} {
		m.edit(m.editor.replace(0, len(m.editor.text), command))
		press(m, tea.KeyEnter, 0)
		if len(*actions) != 0 {
			t.Fatalf("%s started an action on a deleted channel: %+v", command, *actions)
		}
	}
	// Later reports, a recreated name in the catalog and a reconnect leave it
	// deleted; it is never treated as the new channel.
	m.Update(MembershipMsg{Channel: "#build", State: "joined"})
	m.Update(CatalogMsg{Generation: 3, Default: "#space", Channels: []ChannelInfo{{Name: "#space"}, {Name: "#build"}}, Applied: true})
	m.Update(ConnectionMsg{Connected: false})
	m.Update(ConnectionMsg{Connected: true})
	if !v.deleted || m.canSend() {
		t.Fatal("a later report, catalog or reconnect reopened the deleted view")
	}
	m.scrollUp(100)
	alt(m, '1')
	if m.name != "#space" || !m.canSend() {
		t.Fatal("deletion affected another channel")
	}
	for _, row := range m.channelRail(30) {
		if strings.Contains(runsText(row.runs), "#build") {
			t.Fatal("the channel rail offered a deleted channel after leaving it")
		}
	}
}

// identityCatalog names #space and, if build is set, #build with that ID.
func identityCatalog(generation uint64, build string, deleted ...string) CatalogMsg {
	channels := []ChannelInfo{{Name: "#space", ID: "space-id"}}
	if build != "" {
		channels = append(channels, ChannelInfo{Name: "#build", ID: build})
	}
	return CatalogMsg{Generation: generation, Default: "#space", Channels: channels, Deleted: deleted, Applied: true}
}

// A deletion this chat never saw live (it was disconnected, or the deleting
// catalog had not arrived) is still found on reconnect: the view keeps the
// identity it showed, and a catalog recording that identity's deletion or
// naming another one makes it read-only. Successor content never reaches it.
func TestChannelDeletedWhileDisconnectedKeepsTheOldViewReadOnly(t *testing.T) {
	for _, test := range []struct {
		name string
		next CatalogMsg
	}{
		{"recreated", identityCatalog(4, "build-new", "build-old")},
		{"deleted", identityCatalog(4, "", "build-old")},
		{"replaced identity without a record", identityCatalog(4, "build-new")},
	} {
		t.Run(test.name, func(t *testing.T) {
			m, sends, actions := channelModel(t)
			m.Update(identityCatalog(2, "build-old"))
			alt(m, '2')
			m.Update(IncomingMsg{Message: Message{ID: "old", Channel: "#build", Nick: "x", Text: "old history"}})
			paste(m, "draft for old identity")
			m.Update(ConnectionMsg{Connected: false})
			m.Update(SessionMsg{Nick: m.opts.Nick})
			m.Update(ConnectionMsg{Connected: true})
			m.Update(test.next)
			m.Update(MembershipMsg{Channel: "#build", State: "joined"})
			m.Update(IncomingMsg{Message: Message{ID: "new", Channel: "#build", Nick: "y", Text: "successor content"}})
			m.Update(TopicMsg{Channel: "#build", Text: "successor topic"})
			press(m, tea.KeyEnter, 0)
			v := m.views["#build"]
			if !v.deleted || len(*sends) != 0 || m.Draft() != "draft for old identity" {
				t.Fatalf("old draft became sendable under the reused name: deleted=%v sends=%+v", v.deleted, *sends)
			}
			if len(v.messages) != 1 || v.messages[0].ID != "old" || v.topic != "" {
				t.Fatalf("successor content reached the old view: %+v topic=%q", v.messages, v.topic)
			}
			m.edit(m.editor.replace(0, len(m.editor.text), "/join #build"))
			press(m, tea.KeyEnter, 0)
			if len(*actions) != 0 {
				t.Fatalf("the old view joined the successor: %+v", *actions)
			}
		})
	}
	// A reconnect without a deletion keeps the same identity usable.
	m, sends, _ := channelModel(t)
	m.Update(identityCatalog(2, "build-id"))
	alt(m, '2')
	m.Update(ConnectionMsg{Connected: false})
	m.Update(ConnectionMsg{Connected: true})
	m.Update(identityCatalog(3, "build-id", "older-unrelated"))
	m.Update(MembershipMsg{Channel: "#build", State: "joined"})
	paste(m, "still usable")
	press(m, tea.KeyEnter, 0)
	if m.views["#build"].deleted || len(*sends) != 1 || (*sends)[0].Channel != "#build" {
		t.Fatalf("an unchanged identity became read-only: %+v", *sends)
	}
}

func TestDeletedChannelsStayOutOfNavigation(t *testing.T) {
	m, _, _ := channelModel(t)
	catalog := identityCatalog(2, "build-id")
	catalog.Channels = append(catalog.Channels, ChannelInfo{Name: "#ship", ID: "ship-id"})
	m.Update(catalog)
	m.Update(MembershipMsg{Channel: "#ship", State: "joined"})
	archived := m.views["#ship"]
	archived.unread, archived.unreadMentions = 2, 1
	m.Update(MembershipMsg{Channel: "#ship", State: "archived"})
	m.views["#build"].unread, m.views["#build"].unreadMentions = 9, 8
	m.Update(MembershipMsg{Channel: "#build", State: "deleted"})

	var ship string
	for _, row := range m.channelRail(30) {
		text := runsText(row.runs)
		if strings.Contains(text, "#build") {
			t.Fatalf("deleted row in the rail: %q", text)
		}
		if strings.Contains(text, "#ship") {
			ship = text
		}
	}
	if !strings.Contains(ship, "@1") {
		t.Fatalf("archived channel lost its mention badge: %q", ship)
	}
	m.clearNotice()
	for _, size := range []tea.WindowSizeMsg{{Width: 40, Height: 20}, {Width: 18, Height: 10}} {
		m.Update(size)
		frame := view(m)
		if strings.Contains(frame, "#build") || !strings.Contains(frame, "#ship") {
			t.Fatalf("size %v shows the wrong channels:\n%s", size, frame)
		}
	}
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	paste(m, "#")
	if m.suggest == nil {
		t.Fatal("expected channel-name suggestions")
	}
	for _, s := range m.suggest.items {
		if s.label == "#build" {
			t.Fatal("the picker suggested a hidden deleted name")
		}
	}
}

func TestDeletedChannelKeepsPanelFocusByIdentity(t *testing.T) {
	for _, channel := range []bool{false, true} {
		t.Run(fmt.Sprint("focus channel ", channel), func(t *testing.T) {
			m, _ := pinsView(true, true)
			catalog := identityCatalog(2, "build-id")
			catalog.Channels = append(catalog.Channels, ChannelInfo{Name: "#ship", ID: "ship-id"})
			m.Update(catalog)
			m.Update(MembershipMsg{Channel: "#ship", State: "joined"})
			press(m, 'g', tea.ModCtrl)
			for range 2 {
				press(m, tea.KeyDown, 0)
			}
			if !channel {
				press(m, tea.KeyDown, 0)
			}
			next := identityCatalog(3, "", "build-id")
			next.Channels = append(next.Channels, ChannelInfo{Name: "#ship", ID: "ship-id"})
			m.Update(next)
			press(m, tea.KeyEnter, 0)
			if channel && m.name != "#ship" || !channel && m.yourCall == nil {
				t.Fatalf("Enter opened a different panel item: channel=%s Your call=%v", m.name, m.yourCall != nil)
			}
		})
	}
}

func TestDeletedChannelsDoNotSpendTheOfferedChannelLimit(t *testing.T) {
	m, _, actions := channelModel(t)
	catalog := identityCatalog(2, "build-id")
	for i := 2; i < maxChannels; i++ {
		name := fmt.Sprintf("#open-%d", i)
		catalog.Channels = append(catalog.Channels, ChannelInfo{Name: name, ID: name})
	}
	m.Update(catalog)
	if len(m.views) != maxChannels {
		t.Fatalf("fixture views: %d", len(m.views))
	}
	m.Update(MembershipMsg{Channel: "#build", State: "deleted"})
	paste(m, "/join #new")
	press(m, tea.KeyEnter, 0)
	if len(*actions) != 1 || (*actions)[0].Channel != "#new" || !m.views["#build"].deleted {
		t.Fatalf("a hidden view spent the open-channel limit: actions=%+v notice=%q", *actions, m.notice)
	}
	m.Update(MembershipMsg{Channel: "#new", State: "joined", ID: (*actions)[0].ID})
	m.Update(ControlMsg{Channel: "#new", Kind: "join", State: "confirmed", ID: (*actions)[0].ID})
	paste(m, "/join #overflow")
	press(m, tea.KeyEnter, 0)
	if len(*actions) != 1 || m.notice != "This chat view already has 16 channels. Use /channels to switch to one." {
		t.Fatalf("the 16 offered channels no longer limit admission: actions=%+v notice=%q", *actions, m.notice)
	}
}

func TestCatalogDeletionMakesRoomForANewOfferedChannel(t *testing.T) {
	m, _, _ := channelModel(t)
	catalog := identityCatalog(2, "build-id")
	for i := 2; i < maxChannels; i++ {
		name := fmt.Sprintf("#open-%d", i)
		catalog.Channels = append(catalog.Channels, ChannelInfo{Name: name, ID: name})
	}
	m.Update(catalog)
	next := identityCatalog(3, "", "build-id")
	next.Channels = append(next.Channels, catalog.Channels[2:]...)
	next.Channels = append(next.Channels, ChannelInfo{Name: "#new", ID: "new-id"})
	m.Update(next)
	names := m.offeredChannels()
	if len(names) != maxChannels || names[len(names)-1] != "#new" || !m.views["#build"].deleted {
		t.Fatalf("same-catalog deletion did not free the slot: %v", names)
	}
}

func TestLeavingDeletedChannelOffersAlreadyKnownReplacement(t *testing.T) {
	m, sends, actions := channelModel(t)
	m.opts.RefreshChannels = func() tea.Cmd {
		t.Fatal("leaving a deleted channel requested another catalog")
		return nil
	}
	catalog := identityCatalog(2, "build-id")
	for i := 2; i < maxChannels; i++ {
		name := fmt.Sprintf("#open-%d", i)
		catalog.Channels = append(catalog.Channels, ChannelInfo{Name: name, ID: name})
	}
	m.Update(catalog)
	alt(m, '2')
	m.Update(IncomingMsg{Message: Message{ID: "b1", Channel: "#build", Nick: "x", Text: "kept history"}})
	paste(m, "unsent draft")
	m.replyTo = "b1"
	old := m.cur

	next := identityCatalog(3, "", "build-id")
	next.Channels = append(next.Channels, ChannelInfo{Name: "#new", ID: "new-id"})
	next.Channels = append(next.Channels, catalog.Channels[2:]...)
	m.Update(next)
	if m.name != "#build" || !old.deleted || !m.offersChannel("#build") || m.offersChannel("#new") || len(m.offeredChannels()) != maxChannels {
		t.Fatalf("the displayed channel should use the last slot: %v", m.offeredChannels())
	}
	alt(m, '1')
	got := m.offeredChannels()
	if m.name != "#space" || len(got) != maxChannels || got[1] != "#new" || m.offersChannel("#build") {
		t.Fatalf("leaving the deleted channel should offer #new in catalog order: %v", got)
	}
	if v := m.views["#new"]; v == nil || v.channelID != "new-id" || v.membership == "joined" {
		t.Fatalf("the new view should use the accepted identity without joining: %+v", v)
	}
	if m.views["#build"] != old || old.channelID != "build-id" || !old.deleted || old.editor.text != "unsent draft" || old.replyTo != "b1" || len(old.messages) != 1 || old.messages[0].ID != "b1" {
		t.Fatal("leaving the deleted channel changed its retained read-only view")
	}
	// A loaded reference can still show the retained history. Its row fits
	// within the offer limit while it is current again.
	runCmd(m.showMessage("b1"))
	if m.cur != old || !m.offersChannel("#build") || len(m.offeredChannels()) != maxChannels {
		t.Fatalf("returning to retained history should keep the navigation limit: %v", m.offeredChannels())
	}
	alt(m, '1')
	if m.name != "#space" || !m.offersChannel("#new") || m.offersChannel("#build") || len(m.offeredChannels()) != maxChannels {
		t.Fatalf("leaving retained history should offer the same 16 live channels: %v", m.offeredChannels())
	}
	if len(*sends)+len(*actions) != 0 {
		t.Fatalf("leaving the deleted channel invoked transport: sends=%v actions=%v", *sends, *actions)
	}
}

func TestDeletedChannelsKeepMouseAndAltTargetsOnTheOfferedChannel(t *testing.T) {
	m, _, actions := channelModel(t)
	catalog := identityCatalog(2, "build-id")
	catalog.Channels = append(catalog.Channels, ChannelInfo{Name: "#ship", ID: "ship-id"})
	m.Update(catalog)
	m.Update(MembershipMsg{Channel: "#ship", State: "joined"})
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 20})
	view(m)
	x, y := hitForID(t, m, hitChannel, "#build")
	m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	m.Update(MembershipMsg{Channel: "#build", State: "deleted"})
	_, cmd := m.Update(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
	runCmd(cmd)
	if m.name != "#space" || len(*actions) != 0 {
		t.Fatal("a stale hit used the deleted channel or its replacement cell")
	}

	view(m)
	x, y = hitForID(t, m, hitChannel, "#ship")
	m.Update(tea.MouseMotionMsg{X: x, Y: y})
	if hint := runsText(m.hoverHint()); !strings.Contains(hint, "#ship") {
		t.Fatalf("hover described a different channel: %q", hint)
	}
	runCmd(click(m, x, y))
	if m.name != "#ship" {
		t.Fatalf("narrow channel hit opened %s", m.name)
	}
	press(m, tea.KeyLeft, tea.ModAlt)
	if m.name != "#space" {
		t.Fatalf("cycling backward opened %s", m.name)
	}
	press(m, tea.KeyRight, tea.ModAlt)
	if m.name != "#ship" {
		t.Fatalf("cycling forward opened %s", m.name)
	}
	alt(m, '1')
	alt(m, '2')
	if m.name != "#ship" {
		t.Fatalf("Alt+2 opened %s", m.name)
	}
}

func TestDeletedChannelsDoNotContributeToTheStripOverflow(t *testing.T) {
	m, _, _ := channelModel(t)
	catalog := identityCatalog(2, "build-id")
	for _, name := range []string{"#one-long-channel", "#two-long-channel", "#three-long-channel"} {
		catalog.Channels = append(catalog.Channels, ChannelInfo{Name: name, ID: name})
	}
	m.Update(catalog)
	build := m.views["#build"]
	build.unread, build.unreadMentions = 9, 8
	m.Update(MembershipMsg{Channel: "#build", State: "deleted"})
	m.clearNotice()
	m.Update(tea.WindowSizeMsg{Width: 25, Height: 20})
	frame := view(m)
	if !strings.Contains(frame, "+2") || strings.Contains(frame, "@8") || strings.Contains(frame, "#build") {
		t.Fatalf("strip counted the deleted view:\n%s", frame)
	}
}
