package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"slices"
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
	room, err := ensureManagedRoom(store, chatRuntimeRequest{Human: "alice"}, inventory)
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
	err = chatstream.RunViewChannels(deadline, io.NopCloser(&input), wire, outgoing, nil, nil, nil, s.draftWrites.loadJoined, func(event chatstream.Event) {
		if event.Kind == "connection" && event.Connected {
			connected = true
		}
	})
	if err != nil || !connected || output.Len() != 0 {
		t.Fatalf("same-view rejoin restored a channel after the last PART: %q, %v (connected %v)", &output, err, connected)
	}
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
