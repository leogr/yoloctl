package main

import (
	"context"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/chatimage"
	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/chatui"
	"github.com/leogr/yoloctl/internal/markdownview"
)

func TestPostedPictureLookupAndPreviewPreserveIdentity(t *testing.T) {
	_, image, room := chatImageFixture(t)
	header, err := chatstream.RoomHeader(room)
	if err != nil {
		t.Fatal(err)
	}
	post := chatstream.Message{
		ID: "00000000-0000-4000-8000-000000000001", Channel: room.Channel,
		Attachments: []chatstream.Attachment{{Artifact: chatstream.Artifact{
			ID: "00000000-0000-4000-8000-000000000002", Name: "flow.png", Bytes: image.Bytes, SHA256: image.SHA256,
		}}},
	}
	event := chatstream.Event{Kind: "history-lookup", Channel: post.Channel, ID: "lookup", Message: post}
	s := &chatSession{header: header, link: &chatLink{}}
	got := s.viewEvent(s.link, event).(chatui.ReferenceLookupMsg)
	if got.Message.RoomID != room.ID || got.Message.ChannelID != image.ChannelID || got.Message.Delivery != chatui.Confirmed ||
		len(got.Message.Attachments) != 1 || got.Message.Attachments[0].ID != post.Attachments[0].ID {
		t.Fatalf("lookup lost publication metadata: %+v", got)
	}
	if s.viewEvent(&chatLink{}, event) != nil {
		t.Fatal("lookup from ended link was delivered")
	}
	ref := markdownview.ArtifactLocator{Room: room.ID, Channel: image.ChannelID, Message: post.ID, Artifact: post.Attachments[0].ID}
	req := chatui.PreviewRequest{Request: 1, Generation: 1, Posted: &ref, MessageID: post.ID, Channel: post.Channel,
		Artifact: got.Message.Attachments[0].ArtifactRef, Chip: "flow.png", Cols: 10, Rows: 10}
	frame, err := chatPreviewFrame(header, req)
	frame.V = chatimage.ProtocolVersion // Conn.Send adds the wire version.
	if err != nil || frame.Source != chatimage.SourcePosted || frame.Validate() != nil {
		t.Fatalf("frame %+v, err %v, validation %v", frame, err, frame.Validate())
	}
	req.Posted.Channel = room.ID
	if _, err := chatPreviewFrame(header, req); err == nil {
		t.Fatal("preview rebuilt its scope after the source identity changed")
	}
}

func TestStandalonePostedPictureBypassesOtherReadAndCache(t *testing.T) {
	data := standalonePNG(t)
	read := make(chan chatimage.Frame, 2)
	unblock := make(chan struct{})
	img, sent := probedImages(t, func(ctx context.Context, _ string, f chatimage.Frame) ([]byte, error) {
		read <- f
		select {
		case <-unblock:
			return data, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	awaitRead := func() chatimage.Frame {
		t.Helper()
		select {
		case f := <-read:
			return f
		case <-time.After(10 * time.Second):
			t.Fatal("no read")
			return chatimage.Frame{}
		}
	}
	ordinary := standaloneRequest(1)
	posted := standaloneRequest(2)
	posted.frame.Source = chatimage.SourcePosted
	img.answer(ordinary)
	awaitRead()
	_, replies := runStandalone(img.answer(posted))
	if len(replies) != 1 || replies[0] != (chatui.PreviewErrorMsg{Request: 2, Code: "busy"}) ||
		img.job == nil || len(img.job.followers) != 0 {
		t.Fatalf("linked request joined ordinary read: %v", replies)
	}
	close(unblock)
	finish := func() []tea.Msg {
		t.Helper()
		select {
		case msg := <-sent:
			cmd, _ := img.update(msg)
			_, replies := runStandalone(cmd)
			return replies
		case <-time.After(10 * time.Second):
			t.Fatal("read never finished")
			return nil
		}
	}
	ordinaryReplies := finish() // fills the ordinary cache
	if len(ordinaryReplies) != 1 {
		t.Fatalf("ordinary read replies: %v", ordinaryReplies)
	}
	ordinaryReady, ok := ordinaryReplies[0].(chatui.PreviewReadyMsg)
	if !ok {
		t.Fatalf("ordinary reply: %v", ordinaryReplies)
	}
	if cmd := img.answer(posted); cmd != nil || img.job == nil {
		t.Fatal("linked request used the cache instead of starting a read")
	}
	if source := awaitRead().Source; source != chatimage.SourcePosted {
		t.Fatalf("read source %q", source)
	}
	postedReplies := finish()
	want := chatui.PreviewErrorMsg{Request: ordinaryReady.Request, Code: "evicted", Token: ordinaryReady.Token}
	if len(postedReplies) != 2 || postedReplies[0] != want {
		t.Fatalf("posted picture did not report eviction of the ordinary preview: %v", postedReplies)
	}
}
