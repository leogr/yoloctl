package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/chatdrafts"

	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/chatui"
	"github.com/leogr/yoloctl/internal/managedchat"
)

func saveChatJoinedFixture(header chatstream.Header, change chatstream.MembershipChange) error {
	return (chatJoinedEdit{scope: joinedScope(header), change: change}).save()
}

func TestChatJoinedChannelsKeepDraftsAndKnownEmpty(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("YOLOCTL_HOME", "")
	h := chatstream.Header{Bootstrap: managedchat.Bootstrap{RoomID: managedchat.NewID(), DiskID: managedchat.NewID(), SelfAccount: "alice"}}
	channel := managedchat.NewID()
	var writer chatDraftWriter
	draft := chatui.Draft{Text: "draft"}
	if err := setChatDraft(h.RoomID, h.SelfAccount, "#space", draft); err != nil {
		t.Fatal(err)
	}
	if ids, err := writer.loadJoined(h); err != nil || ids != nil {
		t.Fatalf("old drafts have no membership preference: %v, %v", ids, err)
	}
	for _, change := range []chatstream.MembershipChange{
		{ChannelID: channel, Joined: true, Seed: true},
		{ChannelID: channel},
		{ChannelID: channel, Joined: true, Seed: true},
	} {
		if err := saveChatJoinedFixture(h, change); err != nil {
			t.Fatal(err)
		}
	}
	if ids, err := writer.loadJoined(h); err != nil || ids == nil || len(ids) != 0 {
		t.Fatalf("a stale first-use seed replaced the known empty choice: %v, %v", ids, err)
	}
	drafts, err := loadChatDrafts(h.RoomID, h.SelfAccount)
	if err != nil || drafts["#space"] != draft {
		t.Fatalf("changing membership affected the draft: %v, %v", drafts, err)
	}
	if err := setChatDraft(h.RoomID, h.SelfAccount, "#space", chatui.Draft{}); err != nil {
		t.Fatal(err)
	}
	if ids, err := writer.loadJoined(h); err != nil || ids == nil || len(ids) != 0 {
		t.Fatalf("clearing the final draft removed a known empty choice: %v, %v", ids, err)
	}
	account, disk := h, h
	account.SelfAccount = "another"
	disk.DiskID = managedchat.NewID()
	for _, other := range []chatstream.Header{account, disk} {
		if ids, err := writer.loadJoined(other); err != nil || ids != nil {
			t.Fatalf("choice followed a different identity: %v, %v", ids, err)
		}
	}
}

func TestChatJoinedChannelsMergeTwoViews(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("YOLOCTL_HOME", "")
	h := chatstream.Header{Bootstrap: managedchat.Bootstrap{RoomID: managedchat.NewID(), DiskID: managedchat.NewID(), SelfAccount: "alice"}}
	var writer chatDraftWriter
	old, first, second := managedchat.NewID(), managedchat.NewID(), managedchat.NewID()
	if err := saveChatJoinedFixture(h, chatstream.MembershipChange{ChannelID: old, Joined: true}); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	var writers sync.WaitGroup
	for _, change := range []chatstream.MembershipChange{
		{ChannelID: first, Joined: true},
		{ChannelID: second, Joined: true},
		{ChannelID: old},
	} {
		writers.Go(func() {
			<-start
			if err := saveChatJoinedFixture(h, change); err != nil {
				t.Error(err)
			}
		})
	}
	close(start)
	writers.Wait()
	ids, err := writer.loadJoined(h)
	if err != nil || len(ids) != 2 || !slices.Contains(ids, first) || !slices.Contains(ids, second) {
		t.Fatalf("joined choices did not merge: %v, %v", ids, err)
	}
}

func TestChatJoinedCallbackDoesNotWaitForDraftLock(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("YOLOCTL_HOME", "")
	store, inventory := roomRuntimeFixture(t)
	room, err := ensureManagedRoom(store, chatRuntimeRequest{backend: managedchat.ServerBackendVM, Human: "alice"}, inventory)
	if err != nil {
		t.Fatal(err)
	}
	h, err := chatstream.RoomHeader(room)
	if err != nil {
		t.Fatal(err)
	}
	h.NoInitialJoin = true
	channel := room.ChannelCatalog()[0].ID
	if err := saveChatJoinedFixture(h, chatstream.MembershipChange{ChannelID: channel, Joined: true}); err != nil {
		t.Fatal(err)
	}
	if err := setChatDraft(h.RoomID, h.SelfAccount, "#space", chatui.Draft{Text: "unsent"}); err != nil {
		t.Fatal(err)
	}
	path, err := chatdrafts.Path(h.RoomID)
	if err != nil {
		t.Fatal(err)
	}
	unlock, err := lockChatFile(path + ".lock")
	if err != nil {
		t.Fatal(err)
	}
	release := sync.OnceFunc(unlock)
	ctx, cancel := context.WithCancel(t.Context())
	link := &chatLink{ctx: ctx, cancel: cancel, done: make(chan struct{})}
	s := &chatSession{ctx: t.Context(), link: link, header: h}
	defer func() {
		release()
		cancel()
		<-link.done
		s.finishDraftWrites(t.Context(), &bytes.Buffer{})
	}()
	s.draftWrites.enqueue(h.RoomID, h.SelfAccount, "#build", chatui.Draft{Text: "another draft"})
	live := make(chan tea.Msg, 1)
	go func() {
		defer close(link.done)
		other := managedchat.NewID()
		for _, change := range []chatstream.MembershipChange{
			{ChannelID: other, Joined: true},
			{ChannelID: other},
			{ChannelID: channel},
			{ChannelID: channel, Joined: true, Seed: true},
		} {
			if msg := s.viewEvent(link, chatstream.Event{Kind: "membership-preference", MembershipChange: &change}); msg != nil {
				live <- msg
				return
			}
		}
		live <- s.viewEvent(link, chatstream.Event{Kind: "message", Message: chatstream.Message{Text: "still live"}})
		<-ctx.Done()
	}()
	deadline, stopWaiting := context.WithTimeout(t.Context(), 5*time.Second)
	defer stopWaiting()
	select {
	case msg := <-live:
		if got, ok := msg.(chatui.IncomingMsg); !ok || got.Message.Text != "still live" {
			t.Fatalf("live event after PART = %#v", msg)
		}
	case <-deadline.Done():
		t.Fatal("confirmed PART blocked the live event while another view held the draft lock")
	}
	stopped := make(chan struct{})
	go func() { s.stop(); close(stopped) }()
	select {
	case <-stopped:
	case <-deadline.Done():
		t.Fatal("stream stop waited for the draft lock")
	}
	assertChatReconnectStaysEmpty(t, deadline, h, &s.draftWrites)
	var otherWriter chatDraftWriter
	if ids, err := otherWriter.loadJoined(h); err != nil || !slices.Equal(ids, []string{channel}) {
		t.Fatalf("a pending edit changed the file before unlock: %v, %v", ids, err)
	}
	release()
	var diagnostics bytes.Buffer
	s.finishDraftWrites(t.Context(), &diagnostics)
	if diagnostics.Len() != 0 {
		t.Fatal(diagnostics.String())
	}
	if ids, err := otherWriter.loadJoined(h); err != nil || ids == nil || len(ids) != 0 {
		t.Fatalf("drain did not save the empty choice: %v, %v", ids, err)
	}
	drafts, err := loadChatDrafts(h.RoomID, h.SelfAccount)
	if err != nil || drafts["#space"].Text != "unsent" || drafts["#build"].Text != "another draft" {
		t.Fatalf("drain did not preserve the drafts: %v, %v", drafts, err)
	}
}

func assertChatReconnectStaysEmpty(t *testing.T, ctx context.Context, h chatstream.Header, writer *chatDraftWriter) {
	t.Helper()
	// The new link reaches ready while the saved choice still has the default.
	// Close the outgoing UI queue after startup to inspect only automatic JOINs.
	var input, output bytes.Buffer
	encoder := json.NewEncoder(&input)
	if err := encoder.Encode(h); err != nil {
		t.Fatal(err)
	}
	ready := map[string]any{"event": "ready", "version": 2, "epoch": "reconnect", "account": h.SelfAccount, "nick": h.Nick,
		"multiline": map[string]int{"max_bytes": 4096, "max_lines": 32}}
	if err := encoder.Encode(ready); err != nil {
		t.Fatal(err)
	}
	outgoing := make(chan chatstream.Send)
	close(outgoing)
	wire := struct {
		io.Writer
		io.Closer
	}{Writer: &output, Closer: io.NopCloser(&output)}
	connected := false
	err := chatstream.RunViewChannels(ctx, io.NopCloser(&input), wire, outgoing, nil, nil, nil, writer.loadJoined, func(event chatstream.Event) {
		if event.Kind == "connection" && event.Connected {
			connected = true
		}
	})
	if err != nil || !connected || output.Len() != 0 {
		t.Fatalf("same-view rejoin restored a channel after the last PART: %q, %v (connected %v)", &output, err, connected)
	}
}

func TestChatJoinedFailedPartSurvivesReconnect(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("YOLOCTL_HOME", "")
	store, inventory := roomRuntimeFixture(t)
	room, err := ensureManagedRoom(store, chatRuntimeRequest{backend: managedchat.ServerBackendVM, Human: "alice"}, inventory)
	if err != nil {
		t.Fatal(err)
	}
	h, err := chatstream.RoomHeader(room)
	if err != nil {
		t.Fatal(err)
	}
	h.NoInitialJoin = true
	channel := room.ChannelCatalog()[0].ID
	if err := saveChatJoinedFixture(h, chatstream.MembershipChange{ChannelID: channel, Joined: true}); err != nil {
		t.Fatal(err)
	}
	path, err := chatdrafts.Path(h.RoomID)
	if err != nil {
		t.Fatal(err)
	}
	lock := path + ".lock"
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path, lock); err != nil {
		t.Fatal(err)
	}
	link := &chatLink{}
	s := &chatSession{link: link, header: h}
	defer s.finishDraftWrites(t.Context(), io.Discard)
	reports := make(chan error, 2)
	s.draftWrites.reportJoinedFailure = func(err error) { reports <- err }
	deadline, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	confirm := func(joined bool) {
		t.Helper()
		change := chatstream.MembershipChange{ChannelID: channel, Joined: joined}
		if msg := s.viewEvent(link, chatstream.Event{Kind: "membership-preference", MembershipChange: &change}); msg != nil {
			t.Fatalf("confirmed membership was not queued: %#v", msg)
		}
	}
	awaitFailure := func() {
		t.Helper()
		select {
		case err := <-reports:
			if !strings.Contains(err.Error(), "joined chat channels were not saved") {
				t.Fatal(err)
			}
		case <-deadline.Done():
			t.Fatal("open view did not receive the membership save failure")
		}
	}
	confirm(false)
	awaitFailure()
	assertChatReconnectStaysEmpty(t, deadline, h, &s.draftWrites)
	var otherWriter chatDraftWriter
	if ids, err := otherWriter.loadJoined(h); err != nil || !slices.Equal(ids, []string{channel}) {
		t.Fatalf("the failed PART changed the saved choice: %v, %v", ids, err)
	}
	confirm(true)
	awaitFailure()
	if ids, err := s.draftWrites.loadJoined(h); err != nil || !slices.Equal(ids, []string{channel}) {
		t.Fatalf("a later explicit JOIN did not supersede the failed PART: %v, %v", ids, err)
	}

	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	confirm(false)
	var diagnostics bytes.Buffer
	s.finishDraftWrites(deadline, &diagnostics)
	if diagnostics.Len() != 0 {
		t.Fatalf("the successful PART left a stale save warning: %s", diagnostics.String())
	}
	for _, writer := range []*chatDraftWriter{&s.draftWrites, &otherWriter} {
		if ids, err := writer.loadJoined(h); err != nil || ids == nil || len(ids) != 0 {
			t.Fatalf("the successful PART did not clear the earlier failed JOIN: %v, %v", ids, err)
		}
	}
}
