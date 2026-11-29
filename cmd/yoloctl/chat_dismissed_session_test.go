package main

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/chatui"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
)

// Remembered Dismiss across a reconnect and on close (the S2 review's
// controls): a click writes for the room and person shown, a late answer
// stays in its scope, a reconnect switches the account and list together
// (also when the new list cannot be read), the file is one document, and an
// accepted Dismiss reaches its file when the chat closes normally.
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
	m := chatui.New(chatui.Options{Channel: h.Channel, Nick: h.Nick, Account: h.SelfAccount, Identities: ids, YourCall: chatYourCall(s, h)})
	t.Cleanup(m.CloseLinks)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	m.OpenView("on-you")
	return m
}

func s2Ask(m *chatui.Model, id, nick, prompt string) {
	m.Update(chatui.IncomingMsg{Message: chatui.Message{ID: id, Channel: "#space", Nick: "poster", Account: "poster-id", Time: time.Now(), Text: "Thanks @" + nick + "\n```choices\n" + prompt + "\n- Yes\n- No\n```"}})
}

func s2Draw(m *chatui.Model) string { return ansi.Strip(m.View().Content) }

func s2SelectDismiss(t *testing.T, m *chatui.Model) tea.Cmd {
	t.Helper()
	for i := 0; i < 4; i++ {
		m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyRight}))
	}
	_, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if cmd == nil {
		t.Fatal("no Dismiss command issued")
	}
	return cmd
}

// s2Switch is a reconnect as reconnect does it: the header first, then one
// session message with the account and its remembered dismissals.
func s2Switch(m *chatui.Model, s *chatSession, next chatstream.Header) {
	s.mu.Lock()
	s.header = next
	s.mu.Unlock()
	ids, _ := chatIdentities(next)
	m.Update(s.sessionUpdate(next, ids))
}

func TestChatDismissedReconnectSwitchesTheAccount(t *testing.T) {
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

func TestChatDismissedLateWriteStaysInItsScope(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	a := s2Header(managedchat.NewID(), managedchat.NewID(), "alice")
	b := s2Header(a.RoomID, managedchat.NewID(), "bob")
	s := &chatSession{header: a}
	m := s2View(t, s)
	// Earlier chat messages retain the sender identity after reconnect.
	m.Update(chatui.IncomingMsg{Message: chatui.Message{ID: "hello", Channel: "#space", Account: a.SelfAccount, Nick: a.Nick, Text: "Morning", Time: time.Now()}})
	// Both people are named on one question with the same message ID.
	s2Ask(m, "question", "alice and @bob", "Choose a build?")
	if !strings.Contains(s2Draw(m), "Choose a build?") {
		t.Fatal("setup: question missing")
	}
	pending := s2SelectDismiss(t, m)
	s2Switch(m, s, b)
	if !strings.Contains(s2Draw(m), "Choose a build?") {
		t.Fatal("setup: Bob must see it before Alice's write completes")
	}
	result := pending()
	if _, ok := result.(chatui.DismissSavedMsg); !ok {
		t.Fatalf("setup: unexpected result %T", result)
	}
	m.Update(result)
	fresh := s2View(t, s)
	s2Ask(fresh, "question", "alice and @bob", "Choose a build?")
	if !strings.Contains(s2Draw(fresh), "Choose a build?") {
		t.Fatal("setup: missing on Bob's fresh view too")
	}
	if !strings.Contains(s2Draw(m), "Choose a build?") {
		t.Fatal("Alice's late write hid the shared question on Bob's current view; reopening as Bob shows it")
	}
}

func TestChatDismissedFailedLoadDropsTheOldList(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	a := s2Header(managedchat.NewID(), managedchat.NewID(), "alice")
	b := s2Header(managedchat.NewID(), a.Identities[0].ID, "alice")
	if _, err := addChatDismissed(a.RoomID, a.SelfAccount, "#space", "question"); err != nil {
		t.Fatal(err)
	}
	path, _ := layout.ChatDismissedPath(b.RoomID)
	if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	s := &chatSession{header: a}
	m := s2View(t, s)
	s2Switch(m, s, b)
	s2Ask(m, "question", "alice", "Choose a build?")
	fresh := s2View(t, s)
	s2Ask(fresh, "question", "alice", "Choose a build?")
	if !strings.Contains(s2Draw(fresh), "Choose a build?") {
		t.Fatal("setup: fresh new room should show the question")
	}
	if !strings.Contains(s2Draw(m), "Choose a build?") {
		t.Fatal("failed new room load retained the previous room's dismissal; a fresh window shows the question")
	}
}

func TestChatDismissedOneDocumentOnly(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	room := managedchat.NewID()
	path, _ := layout.ChatDismissedPath(room)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"\n{}", "\nunfinished"} {
		before := []byte("{\"version\":1,\"room\":\"" + room + "\",\"entries\":[]}" + suffix)
		if err := os.WriteFile(path, before, 0600); err != nil {
			t.Fatal(err)
		}
		_, readErr := loadChatDismissed(room, "alice")
		_, writeErr := addChatDismissed(room, "alice", "#space", "q")
		after, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if readErr == nil || writeErr == nil || !bytes.Equal(before, after) {
			t.Errorf("trailing %q: load err=%v, write err=%v, original bytes preserved=%v", suffix, readErr, writeErr, bytes.Equal(before, after))
		}
	}
}

func TestChatDismissedClickWritesForTheShownScope(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	a := s2Header(managedchat.NewID(), managedchat.NewID(), "alice")
	b := s2Header(managedchat.NewID(), managedchat.NewID(), "bob")
	s := &chatSession{header: a}
	m := s2View(t, s)
	s2Ask(m, "old-message", "alice", "From the earlier room?")
	if !strings.Contains(s2Draw(m), "From the earlier room?") {
		t.Fatal("setup: old question absent")
	}
	// reconnect has published the header under s.mu and has not updated the model yet.
	s.mu.Lock()
	s.header = b
	s.mu.Unlock()
	pending := s2SelectDismiss(t, m)
	m.Update(pending())
	got, err := loadChatDismissed(b.RoomID, b.SelfAccount)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("click in Alice's displayed room saved to Bob's file: %v", got)
	}
}

// A local Bubble Tea process with the production model and store. The stream is
// represented by one confirmed incoming message. No controller is needed.
func TestChatDismissedWriteFinishesOnCloseChild(t *testing.T) {
	room, home := os.Getenv("YOURCALL_DISMISS_ROOM"), os.Getenv("YOURCALL_DISMISS_HOME")
	if room == "" || home == "" {
		t.Skip("subprocess for the ordinary-close control")
	}
	// A test binary drops an inherited YOLOCTL_HOME (layout's test home
	// rule); the parent's temporary home comes under another name.
	t.Setenv("YOLOCTL_HOME", home)
	h := s2Header(room, os.Getenv("YOURCALL_DISMISS_MEMBER"), "alice")
	s := &chatSession{header: h}
	store := chatYourCall(s, h)
	base := store.Dismiss
	started := make(chan struct{})
	store.Dismiss = func(channel, id string) tea.Cmd {
		cmd := base(channel, id)
		return func() tea.Msg { close(started); return cmd() }
	}
	ids, _ := chatIdentities(h)
	model := chatui.New(chatui.Options{Channel: h.Channel, Nick: h.Nick, Account: h.SelfAccount, Identities: ids, YourCall: store})
	defer model.CloseLinks()
	model.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	model.OpenView("on-you")
	s2Ask(model, "last", h.Nick, "Dismiss before close?")
	if !strings.Contains(s2Draw(model), "Dismiss before close?") {
		t.Fatal("setup: missing question")
	}
	pending := s2SelectDismiss(t, model)
	s.program = tea.NewProgram(model, tea.WithInput(nil), tea.WithoutRenderer(), tea.WithOutput(io.Discard), tea.WithoutSignals())
	go func() {
		s.program.Send(tea.BatchMsg{pending})
		<-started
		fmt.Println("closing with a pending Dismiss")
		s.program.Quit()
	}()
	if err := s.run(context.Background(), os.Stderr); err != nil { // as runChatView runs it
		t.Fatal(err)
	}
}

func TestChatDismissedWriteFinishesOnClose(t *testing.T) {
	home := t.TempDir()
	t.Setenv("YOLOCTL_HOME", home)
	room, member := managedchat.NewID(), managedchat.NewID()
	h := s2Header(room, member, "alice")
	path, _ := layout.ChatDismissedPath(room)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	unlock, err := lockChatDismissed(path + ".lock")
	if err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	release := func() { once.Do(unlock) }
	defer release()
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestChatDismissedWriteFinishesOnCloseChild$", "-test.timeout=10s")
	cmd.Env = append(os.Environ(), "YOURCALL_DISMISS_ROOM="+room, "YOURCALL_DISMISS_MEMBER="+member, "YOURCALL_DISMISS_HOME="+home)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	seen := false
	scan := bufio.NewScanner(stdout)
	for scan.Scan() {
		if strings.Contains(scan.Text(), "closing with a pending Dismiss") {
			seen = true
			time.AfterFunc(250*time.Millisecond, release)
		}
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("child: %v: %s", err, stderr.String())
	}
	if !seen {
		t.Fatal("child did not reach Dismiss")
	}
	release()
	got, err := loadChatDismissed(room, h.SelfAccount)
	if err != nil || len(got) != 1 || got[0].ID != "last" {
		t.Fatalf("after normal window close during lock contention: remembered=%v err=%v", got, err)
	}
}

// The S2 r2 review's controls: after a change of room, a question loaded
// under the earlier room is no request (so nothing of it is dismissed into
// the new room), and a write that fails after the window closed is said.
func TestChatDismissedEarlierRoomQuestionIsNoRequest(t *testing.T) {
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
		m.Update(s2SelectDismiss(t, m)())
		saved, err := loadChatDismissed(b.RoomID, b.SelfAccount)
		if err != nil {
			t.Fatal(err)
		}
		if len(saved) > 0 {
			t.Errorf("after joining B an old question from A was actionable; B saved %v before receiving any question", saved)
		}
	}
	s2Ask(m, "only-in-B", "alice", "Question only in room B?")
	if !strings.Contains(s2Draw(m), "Question only in room B?") {
		t.Error("fresh question from B missing")
	}
}

func TestChatDismissedFailureAfterCloseIsSaid(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	h := s2Header(managedchat.NewID(), managedchat.NewID(), "alice")
	s := &chatSession{header: h}
	m := s2View(t, s)
	s2Ask(m, "last", "alice", "Dismiss before closing?")
	if !strings.Contains(s2Draw(m), "Dismiss before closing?") {
		t.Fatal("setup: question missing")
	}
	path, err := layout.ChatDismissedPath(h.RoomID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	unlock, err := lockChatDismissed(path + ".lock")
	if err != nil {
		t.Fatal(err)
	}
	release := sync.OnceFunc(unlock)
	defer release()
	pending := s2SelectDismiss(t, m)
	if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}

	s.program = tea.NewProgram(m, tea.WithInput(nil), tea.WithoutRenderer(), tea.WithOutput(io.Discard), tea.WithoutSignals())
	go func() {
		s.program.Send(tea.BatchMsg{pending})
		s.program.Quit()
		s.program.Wait()
		release()
	}()
	var diagnostics bytes.Buffer
	err = s.run(t.Context(), &diagnostics)
	raw, readErr := os.ReadFile(path)
	if readErr != nil || string(raw) != "{" {
		t.Fatalf("setup: expected rejected write to leave original; got %q err=%v", raw, readErr)
	}
	if err == nil && diagnostics.Len() == 0 {
		t.Fatal("Dismiss failed after the window closed; chat returned success and stderr was empty")
	}
}
