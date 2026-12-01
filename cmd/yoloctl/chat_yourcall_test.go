package main

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/chatui"
	"github.com/leogr/yoloctl/internal/managedchat"
)

// Your call's scope across a reconnect: the room and person shown own the
// requests; a change of room leaves the earlier room's questions out.
func s2Header(room, member, nick string) chatstream.Header {
	self, err := managedchat.AuthAccount(member)
	if err != nil {
		panic(err)
	}
	return chatstream.Header{Nick: nick, Channel: "#space", Bootstrap: managedchat.Bootstrap{RoomID: room, SelfAccount: self, Identities: []managedchat.BootstrapIdentity{{Account: self, Name: nick, Nick: nick, Role: "human", ID: member}}}}
}
func s2View(t *testing.T, s *chatSession) *chatui.Model {
	t.Helper()
	h := s.header
	ids, _ := chatIdentities(h)
	m := chatui.New(chatui.Options{Channel: h.Channel, Nick: h.Nick, Account: h.SelfAccount, Identities: ids, YourCall: chatYourCall(h)})
	t.Cleanup(m.CloseLinks)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	m.OpenView("on-you")
	return m
}
func s2Ask(m *chatui.Model, id, nick, prompt string) {
	m.Update(chatui.IncomingMsg{Message: chatui.Message{ID: id, Channel: "#space", Nick: "poster", Account: "poster-id", Time: time.Now(), Text: "Thanks @" + nick + "\n```choices\n" + prompt + "\n- Yes\n- No\n```"}})
}
func s2Draw(m *chatui.Model) string { return ansi.Strip(m.View().Content) }

// s2Switch is a reconnect as reconnect does it: the header first, then one
// session message with the account and its remembered dismissals.
func s2Switch(m *chatui.Model, s *chatSession, next chatstream.Header) {
	s.mu.Lock()
	s.header = next
	s.mu.Unlock()
	ids, _ := chatIdentities(next)
	m.Update(s.sessionUpdate(next, ids))
}

func TestChatYourCallReconnectSwitchesTheAccount(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	a := s2Header(managedchat.NewID(), managedchat.NewID(), "alice")
	b := s2Header(managedchat.NewID(), managedchat.NewID(), "bob")
	s := &chatSession{header: a}
	m := s2View(t, s)
	s2Switch(m, s, b)
	s2Ask(m, "new-message", b.Nick, "Which build, Bob?")
	if !strings.Contains(s2Draw(m), "Which build, Bob?") {
		t.Fatal("new room and account loaded; a fresh question addressed to Bob is missing")
	}
}

// After a change of room, a question loaded under the earlier room is no
// request.
func TestChatYourCallEarlierRoomQuestionIsNoRequest(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	a := s2Header(managedchat.NewID(), managedchat.NewID(), "alice")
	b := s2Header(managedchat.NewID(), managedchat.NewID(), "alice")
	s := &chatSession{header: a}
	m := s2View(t, s)
	join := func() {
		m.Update(chatui.ConnectionMsg{Connected: true})
		m.Update(chatui.CatalogMsg{Generation: 1, Default: "#space", Channels: []chatui.ChannelInfo{{Name: "#space", ID: managedchat.NewID()}}})
		m.Update(chatui.MembershipMsg{Channel: "#space", State: "joined"})
	}
	join()
	s2Ask(m, "only-in-A", "alice", "Question only in room A?")
	if !strings.Contains(s2Draw(m), "Question only in room A?") {
		t.Fatal("setup: no question shown in room A")
	}
	m.Update(chatui.ConnectionMsg{})
	s2Switch(m, s, b)
	join()
	if strings.Contains(s2Draw(m), "Question only in room A?") {
		t.Error("after joining B an old question from A is still a request")
	}
	s2Ask(m, "only-in-B", "alice", "Question only in room B?")
	if !strings.Contains(s2Draw(m), "Question only in room B?") {
		t.Error("fresh question from B missing")
	}
}

// Offered with the S2 r3 review (archyFable): after the room changed, a later
// ordinary reconnect in the new room (the same room and person again) does
// not bring the earlier room's question back into Your call. The messages
// marked at the change of room are carried from one session message to the
// next.
func TestChatYourCallEarlierRoomStaysOutAfterAReconnect(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	member := managedchat.NewID()
	a := s2Header(managedchat.NewID(), member, "alice")
	b := s2Header(managedchat.NewID(), member, "alice")
	s := &chatSession{header: a}
	m := s2View(t, s)
	join := func() {
		m.Update(chatui.ConnectionMsg{Connected: true})
		m.Update(chatui.CatalogMsg{Generation: 1, Default: "#space", Channels: []chatui.ChannelInfo{{Name: "#space", ID: managedchat.NewID()}}})
		m.Update(chatui.MembershipMsg{Channel: "#space", State: "joined"})
	}
	join()
	s2Ask(m, "only-in-A", "alice", "Question only in room A?")
	if !strings.Contains(s2Draw(m), "Question only in room A?") {
		t.Fatal("fixture: no question shown in room A")
	}
	m.Update(chatui.ConnectionMsg{})
	s2Switch(m, s, b) // the room was recreated: its question leaves Your call
	join()
	if strings.Contains(s2Draw(m), "Question only in room A?") {
		t.Fatal("fixture: the earlier room's question is still listed after the change of room")
	}
	m.Update(chatui.ConnectionMsg{})
	s2Switch(m, s, b) // an ordinary reconnect: the same room and person
	join()
	if strings.Contains(s2Draw(m), "Question only in room A?") {
		t.Fatal("after an ordinary reconnect in the new room, the earlier room's question is listed again")
	}
}
