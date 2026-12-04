package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/chatdrafts"
	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/chatui"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/termio"
	"github.com/leogr/yoloctl/internal/tui/panes"
	"github.com/leogr/yoloctl/internal/tui/tabs"
	"github.com/leogr/yoloctl/internal/tui/term"
)

func TestChatDraftsStoreRoundTripPermsAndClear(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("YOLOCTL_HOME", "")

	room := "0123456789abcdef0123456789abcdef"
	reply := chatui.Draft{Text: "/help", ReplyTo: "question", Literal: true}
	if err := setChatDraft(room, "alice", "#space", reply); err != nil {
		t.Fatalf("set #space: %v", err)
	}
	if err := setChatDraft(room, "alice", "#dev", chatui.Draft{Text: "draft for dev"}); err != nil {
		t.Fatalf("set #dev: %v", err)
	}
	if err := setChatDraft(room, "bob", "#space", chatui.Draft{Text: "bob private draft"}); err != nil {
		t.Fatalf("set bob: %v", err)
	}

	path, err := chatdrafts.Path(room)
	if err != nil {
		t.Fatalf("path: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("file perm = %04o, want 0600", perm)
	}
	dirInfo, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatalf("stat dir: %v", err)
	}
	if perm := dirInfo.Mode().Perm(); perm != 0o700 {
		t.Fatalf("dir perm = %04o, want 0700", perm)
	}

	alice, err := loadChatDrafts(room, "alice")
	if err != nil {
		t.Fatalf("load alice: %v", err)
	}
	if alice["#space"] != reply || alice["#dev"].Text != "draft for dev" || len(alice) != 2 {
		t.Fatalf("alice = %+v", alice)
	}
	bob, err := loadChatDrafts(room, "bob")
	if err != nil {
		t.Fatalf("load bob: %v", err)
	}
	if bob["#space"].Text != "bob private draft" || len(bob) != 1 {
		t.Fatalf("bob = %+v", bob)
	}

	// Clearing alice's drafts leaves bob's intact; clearing bob's removes the file.
	if err := setChatDraft(room, "alice", "#space", chatui.Draft{}); err != nil {
		t.Fatalf("clear #space: %v", err)
	}
	if err := setChatDraft(room, "alice", "#dev", chatui.Draft{}); err != nil {
		t.Fatalf("clear #dev: %v", err)
	}
	alice, err = loadChatDrafts(room, "alice")
	if err != nil || len(alice) != 0 {
		t.Fatalf("alice after clear = %+v, err=%v", alice, err)
	}
	if err := setChatDraft(room, "bob", "#space", chatui.Draft{}); err != nil {
		t.Fatalf("clear bob: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("expected draft file removed once all entries cleared, stat err=%v", err)
	}
}

func TestChatDraftsSelectTheChannelIncarnation(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("YOLOCTL_HOME", "")
	room, oldID, newID := managedchat.NewID(), managedchat.NewID(), managedchat.NewID()
	const account, channel = "alice", "#build"
	header := chatstream.Header{RoomID: room, SelfAccount: account,
		Channels: []managedchat.Channel{{Name: channel, ID: oldID}}}
	s := &chatSession{}
	if err := setChatDraft(room, account, channel, chatui.Draft{Text: "legacy"}); err != nil {
		t.Fatal(err)
	}
	if got := chatDrafts(s, header).Drafts[channel]; got.Text != "legacy" || got.ChannelID != oldID {
		t.Fatalf("legacy draft in the original channel: %+v", got)
	}
	header.Channels[0].ID = newID
	header.DeletedChannels = []managedchat.DeletedChannel{{Name: channel, ID: oldID}}
	if got := chatDrafts(s, header).Drafts[channel]; got.Text != "" {
		t.Fatalf("legacy draft followed the reused name: %+v", got)
	}
	for _, draft := range []chatui.Draft{{Text: "new team", ChannelID: newID}, {Text: "old team's late write", ChannelID: oldID}} {
		if err := setChatDraft(room, account, channel, draft); err != nil {
			t.Fatal(err)
		}
	}
	if got := chatDrafts(s, header).Drafts[channel]; got.Text != "new team" || got.ChannelID != newID {
		t.Fatalf("a write from the old channel displaced the current draft: %+v", got)
	}
	s.draftWrites.enqueue(room, account, channel, chatui.Draft{ChannelID: newID})
	if got := chatDrafts(s, header).Drafts[channel]; got.Text != "" {
		t.Fatalf("draft restored while its clear was pending: %+v", got)
	}
	s.finishDraftWrites(t.Context(), io.Discard)
}

func TestChatDraftsStoreRefusesSymlinkAndCorruptFile(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("YOLOCTL_HOME", "")

	room := "0123456789abcdef0123456789abcdef"
	path, err := chatdrafts.Path(room)
	if err != nil {
		t.Fatalf("path: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "target.json")
	if err := os.WriteFile(target, []byte(`{"version":1,"room":"`+room+`","entries":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	if _, err := loadChatDrafts(room, "alice"); err == nil {
		t.Fatal("expected symlink refusal on load")
	}
	if err := setChatDraft(room, "alice", "#space", chatui.Draft{Text: "x"}); err == nil {
		t.Fatal("expected symlink refusal on save")
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"version":1,"room":"fedcba9876543210fedcba9876543210","entries":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadChatDrafts(room, "alice"); err == nil {
		t.Fatal("expected wrong-room refusal")
	}
}

func TestChatDraftWriterCoalescesAndNeverLogsDraftText(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("YOLOCTL_HOME", "")

	room := "0123456789abcdef0123456789abcdef"
	var w chatDraftWriter
	for _, s := range []string{"h", "he", "hel", "hell", "hello final"} {
		w.enqueue(room, "alice", "#space", chatui.Draft{Text: s})
	}
	var errBuf bytes.Buffer
	w.finish(context.Background(), &errBuf)
	if errBuf.Len() != 0 {
		t.Fatalf("unexpected stderr: %q", errBuf.String())
	}
	got, err := loadChatDrafts(room, "alice")
	if err != nil || got["#space"].Text != "hello final" {
		t.Fatalf("coalesced draft = %+v, err=%v", got, err)
	}

	// On write error (invalid room identity), stderr must never contain the draft text.
	var w2 chatDraftWriter
	secretDraft := "TOP-SECRET-DRAFT-TOKEN-999"
	w2.enqueue("../bad-room", "alice", "#space", chatui.Draft{Text: secretDraft})
	var errBuf2 bytes.Buffer
	w2.finish(context.Background(), &errBuf2)
	if errBuf2.Len() == 0 {
		t.Fatal("expected error notice on invalid room")
	}
	if strings.Contains(errBuf2.String(), secretDraft) {
		t.Fatalf("stderr leaked draft content: %q", errBuf2.String())
	}
}

func TestChatPaneCloseFlushesAcceptedDraft(t *testing.T) {
	const room = "0123456789abcdef0123456789abcdef"
	const latest = "latest accepted edit"
	if os.Getenv("YOLO_TEST_DRAFT_CLOSE_CHILD") == "1" {
		requests, stop := chatCloseRequests()
		defer stop()
		var writer chatDraftWriter
		writer.enqueue(room, "alice", "#space", chatui.Draft{Text: latest})
		fmt.Println("draft queued")
		<-requests
		writer.finish(t.Context(), io.Discard)
		return
	}
	if os.Getenv("YOLO_TEST_DRAFT_CLOSE_CHILD") == "reopen" {
		view, err := termio.InheritedView()
		if err != nil || view == nil {
			t.Fatalf("private view descriptor: %v", err)
		}
		defer func() { _ = view.Close() }()
		fmt.Println("waiting to reopen")
		if err := termio.WaitChatStart(view); err != nil {
			t.Fatal(err)
		}
		header := chatstream.Header{RoomID: room, SelfAccount: "alice", Channel: "#space", Nick: "Alice"}
		s := &chatSession{}
		m := chatui.New(chatui.Options{RoomID: room, Account: "alice", Channel: "#space", Nick: "Alice", Drafts: chatDrafts(s, header)})
		m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
		if m.Draft() != latest {
			t.Fatalf("reopened composer = %q, want %q", m.Draft(), latest)
		}
		m.Update(tea.KeyPressMsg{Code: '!', Text: "!"})
		s.finishDraftWrites(t.Context(), io.Discard)
		return
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("YOLOCTL_HOME", "")
	if err := setChatDraft(room, "alice", "#space", chatui.Draft{Text: "earlier edit"}); err != nil {
		t.Fatal(err)
	}
	path, err := chatdrafts.Path(room)
	if err != nil {
		t.Fatal(err)
	}
	unlock, err := lockChatFile(path + ".lock")
	if err != nil {
		t.Fatal(err)
	}
	release := sync.OnceFunc(unlock)
	defer release()

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	data := make(chan struct{}, 1)
	session, err := term.Start(term.Options{
		Argv: []string{os.Args[0], "-test.run=^TestChatPaneCloseFlushesAcceptedDraft$"},
		Env:  append(os.Environ(), "YOLO_TEST_DRAFT_CLOSE_CHILD=1"),
		Rows: 8, Cols: 48, TrustedView: true, DrainOnClose: true,
		OnData: func() {
			select {
			case data <- struct{}{}:
			default:
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		release()
		session.Close()
		_ = session.Wait(2 * time.Minute)
	}()
	for !strings.Contains(strings.Join(session.RenderLines(), ""), "draft queued") {
		select {
		case <-data:
		case <-session.Done():
			t.Fatal("child exited while setting up the draft")
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	pane := &panes.Pane{Session: session}
	tab := tabs.New(pane)
	var model tabs.Model
	model.Add(tab)
	removed := make(chan bool, 1)
	go func() { removed <- model.ClosePane(tab, pane) }()
	select {
	case closed := <-removed:
		if !closed || len(model.Tabs) != 0 {
			t.Fatal("close did not remove the pane")
		}
	case <-ctx.Done():
		t.Fatal("pane close waited on the draft file lock")
	}
	select {
	case <-session.Done():
		t.Fatal("pane close ended the child before its draft could be saved")
	default:
	}
	reopened, err := term.Start(term.Options{
		Argv: []string{os.Args[0], "-test.run=^TestChatPaneCloseFlushesAcceptedDraft$"},
		Env:  append(os.Environ(), "YOLO_TEST_DRAFT_CLOSE_CHILD=reopen"),
		Rows: 8, Cols: 80, TrustedView: true, DrainOnClose: true,
		ChatStartAfter: []<-chan struct{}{session.Done()},
		OnData: func() {
			select {
			case data <- struct{}{}:
			default:
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		release()
		reopened.Close()
		_ = reopened.Wait(2 * time.Minute)
	}()
	for !strings.Contains(strings.Join(reopened.RenderLines(), ""), "waiting to reopen") {
		select {
		case <-data:
		case <-reopened.Done():
			t.Fatalf("reopen finished before the previous chat: %v", reopened.RenderLines())
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	release()
	select {
	case <-session.Done():
	case <-ctx.Done():
		t.Fatal("child did not finish after the file lock was released")
	}
	if err := reopened.Wait(2 * time.Minute); err != nil {
		t.Fatalf("reopen: %v, screen: %v", err, reopened.RenderLines())
	}
	drafts, err := loadChatDrafts(room, "alice")
	if err != nil || drafts["#space"].Text != latest+"!" {
		t.Fatalf("reopened draft = %+v, err = %v", drafts, err)
	}
}

// The production draft writer: a submitted /quit clears this channel's saved
// draft before chat's shutdown drain, so the next chat opens with an empty
// composer; another channel's draft stays.
func TestChatSubmittedQuitLeavesNoDraft(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("YOLOCTL_HOME", "")
	room, devID := managedchat.NewID(), managedchat.NewID()
	const account = "alice"
	header := chatstream.Header{RoomID: room, SelfAccount: account, Channel: "#space", Nick: "Alice",
		Channels: []managedchat.Channel{{Name: "#dev", ID: devID}}}
	if err := setChatDraft(room, account, "#dev", chatui.Draft{Text: "dev control", ChannelID: devID}); err != nil {
		t.Fatal(err)
	}
	sends := 0
	open := func(s *chatSession) *chatui.Model {
		m := chatui.New(chatui.Options{RoomID: room, Account: account, Channel: "#space", Nick: "Alice",
			Drafts: chatDrafts(s, header),
			Send:   func(chatui.Outgoing) tea.Cmd { sends++; return nil }})
		m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
		return m
	}

	s1 := &chatSession{}
	m1 := open(s1)
	for _, r := range "/quit" {
		m1.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	m1.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	s1.finishDraftWrites(t.Context(), io.Discard)

	saved, err := loadChatDrafts(room, account)
	if err != nil {
		t.Fatal(err)
	}
	if _, kept := saved["#space"]; kept || saved["#dev"].Text != "dev control" || sends != 0 {
		t.Fatalf("after /quit: saved=%+v sends=%d", saved, sends)
	}
	s2 := &chatSession{}
	if m2 := open(s2); m2.Draft() != "" {
		t.Fatalf("reopened composer = %q", m2.Draft())
	}
	s2.finishDraftWrites(t.Context(), io.Discard)
}
