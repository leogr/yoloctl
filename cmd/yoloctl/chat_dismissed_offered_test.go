package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/leogr/yoloctl/internal/chatui"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
)

// The S2 review's offered tests (archyFable), the first two driven through
// the view as the reviewers agreed: a Dismiss of a question shown after a
// reconnect goes to the new room's list (archyAstra's control holds the
// request shown before it); a reconnect as another person in the same room
// replaces the list, the same room and person keep it.

func TestChatDismissedFollowsTheShownSession(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	a := s2Header(managedchat.NewID(), managedchat.NewID(), "alice")
	recreated := s2Header(managedchat.NewID(), a.Identities[0].ID, "alice")
	s := &chatSession{header: a}
	m := s2View(t, s)
	s2Switch(m, s, recreated)
	s2Ask(m, "m1", "alice", "Shown after the reconnect?")
	if !strings.Contains(s2Draw(m), "Shown after the reconnect?") {
		t.Fatal("setup: the question is not shown")
	}
	m.Update(s2SelectDismiss(t, m)())
	old, _ := loadChatDismissed(a.RoomID, a.SelfAccount)
	now, _ := loadChatDismissed(recreated.RoomID, recreated.SelfAccount)
	if len(old) != 0 || !slices.Equal(dismissedIDs(now), []string{"#space/m1"}) {
		t.Fatalf("the room the chat started on has %v, the room it is on has %v", dismissedIDs(old), dismissedIDs(now))
	}
}

func TestChatDismissedReconnectReplacesOrKeepsTheList(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	room := managedchat.NewID()
	a := s2Header(room, managedchat.NewID(), "alice")
	b := s2Header(room, managedchat.NewID(), "bob")
	if _, err := addChatDismissed(room, b.SelfAccount, "#space", "for-bob"); err != nil {
		t.Fatal(err)
	}
	s := &chatSession{header: a}
	m := s2View(t, s)
	s2Ask(m, "shared", "alice and @bob", "Shared question?")
	m.Update(s2SelectDismiss(t, m)()) // remembered for Alice
	s2Switch(m, s, a)                 // the same room and person: kept
	if strings.Contains(s2Draw(m), "Shared question?") {
		t.Fatal("the same room and person lost the dismissal")
	}
	s2Switch(m, s, b) // another person: that person's list alone
	s2Ask(m, "for-bob", "bob", "Bob's question?")
	if out := s2Draw(m); strings.Contains(out, "Bob's question?") || !strings.Contains(out, "Shared question?") {
		t.Fatalf("another person's list did not replace the first one:\n%s", out)
	}
}

// What a first Dismiss creates is the owner's alone, whatever the umask.
func TestChatDismissedCreatesOwnerOnly(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	defer syscall.Umask(syscall.Umask(0o022))
	room := managedchat.NewID()
	if _, err := addChatDismissed(room, "mh", "#space", "m1"); err != nil {
		t.Fatal(err)
	}
	path, _ := layout.ChatDismissedPath(room)
	for p, want := range map[string]os.FileMode{path: 0o600, path + ".lock": 0o600, filepath.Dir(path): 0o700, filepath.Dir(filepath.Dir(path)): 0o700} {
		st, err := os.Lstat(p)
		if err != nil || st.Mode().Perm() != want {
			t.Errorf("%s: mode %v (%v), want %04o", p, st.Mode().Perm(), err, want)
		}
	}
}

// The lock is opened without following a link: a link there refuses the
// Dismiss and creates nothing where it points.
func TestChatDismissedLockIsNoLink(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	room := managedchat.NewID()
	path, _ := layout.ChatDismissedPath(room)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	elsewhere := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.Symlink(elsewhere, path+".lock"); err != nil {
		t.Fatal(err)
	}
	if _, err := addChatDismissed(room, "mh", "#space", "m1"); err == nil {
		t.Fatal("a Dismiss went through a linked lock")
	}
	if _, err := os.Lstat(elsewhere); err == nil {
		t.Fatal("the link's target was created")
	}
}

// Offered with the S2 r3 review (archyFable): after the room changed, a later
// ordinary reconnect in the new room (the same room and person again) does
// not bring the earlier room's question back into Your call. The messages
// marked at the change of room are carried from one session message to the
// next.
func TestChatDismissedEarlierRoomStaysOutAfterAReconnect(t *testing.T) {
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
