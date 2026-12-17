package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"testing"

	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/chatui"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/vmwire"
)

func chatStageReply(input chatImageRequest, extra map[string]any) []byte {
	reply := map[string]any{"id": "616fd98a-70e3-470a-b182-bd6e44f99e83", "bytes": input.Bytes, "sha256": input.SHA256, "staged": true}
	for k, v := range extra {
		reply[k] = v
	}
	raw, _ := json.Marshal(reply)
	return raw
}

// Every image is staged, checked against its size and digest, with AIRC's
// typed report on failure.
func TestChatImageStagesEveryImage(t *testing.T) {
	p, input, room := chatImageFixture(t)
	gates := 0
	ctx := controller.WithEffectGate(t.Context(), func(context.Context, controller.EffectIntent) error { gates++; return nil })
	conn := &imageTestConnection{run: func(req vmwire.ChatClientRequest, in *os.File, out, _ io.Writer) error {
		if req != chatImageUploadRequest(input) && (req.Operation != vmwire.ChatClientUpload || !req.Stage || req.Bytes == nil || *req.Bytes != input.Bytes || req.SHA256 != input.SHA256) {
			t.Fatalf("%+v", req)
		}
		_, _ = io.ReadAll(in)
		_, err := out.Write(chatStageReply(input, nil))
		return err
	}}
	result, err := executeChatImageUpload(ctx, "request1", input, p, room, conn, func() error { return nil })
	if err != nil || !result.Staged || result.ID == "" || result.Kind != "" || gates != 1 {
		t.Fatal(result, err, gates)
	}
	if _, err := decodeChatImageResult(mustJSON(t, result), input, "request1"); err != nil {
		t.Fatal("the host accepts a staged result", err)
	}
}

func TestChatImageStagingRepliesThatAreNotStagesAreUncertain(t *testing.T) {
	p, input, room := chatImageFixture(t)
	announced, _ := json.Marshal(map[string]any{"id": "616fd98a-70e3-470a-b182-bd6e44f99e83", "url": "http://airc.local/v1/artifacts/616fd98a-70e3-470a-b182-bd6e44f99e83",
		"bytes": input.Bytes, "sha256": input.SHA256, "msgid": "66eb4b77-cfbd-4b90-aec6-538014c4108d"})
	for name, reply := range map[string][]byte{
		"announced":   announced,
		"not staged":  chatStageReply(input, map[string]any{"staged": false}),
		"with msgid":  chatStageReply(input, map[string]any{"msgid": "66eb4b77-cfbd-4b90-aec6-538014c4108d"}),
		"other bytes": chatStageReply(input, map[string]any{"bytes": input.Bytes + 1}),
	} {
		conn := &imageTestConnection{
			run: func(_ vmwire.ChatClientRequest, in *os.File, out, _ io.Writer) error {
				_, _ = io.ReadAll(in)
				_, err := out.Write(reply)
				return err
			}}
		ctx := controller.WithEffectGate(t.Context(), func(context.Context, controller.EffectIntent) error { return nil })
		_, err := executeChatImageUpload(ctx, "request1", input, p, room, conn, func() error { return nil })
		var uncertain *controller.EffectsUncertain
		if !errors.As(err, &uncertain) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestStreamHeaderAdvertisesAttachmentsOnlyFromTheProbe(t *testing.T) {
	for probe, want := range map[string]bool{
		`{"protocol":1,"features":["client-unix","message-attachments"]}`: true,
		`{"protocol":1,"features":["client-unix"]}`:                       false,
		`{"protocol":2,"features":["message-attachments"]}`:               false,
		`not json`: false,
	} {
		if got := managedChatAttachments([]byte(probe)); got != want {
			t.Errorf("%s: %v", probe, got)
		}
	}
}

func TestChatViewCarriesAttachmentsAndRefusals(t *testing.T) {
	connected := chatViewEvent(chatstream.Event{Kind: "connection", Connected: true, Attachments: true}).(chatui.ConnectionMsg)
	if !connected.Attachments {
		t.Fatal("the view learns that the connection sends one message")
	}
	refusal := &chatstream.AttachmentRefusal{Reason: "consumed", Index: 1, MessageID: "m1"}
	d := chatViewEvent(chatstream.Event{Kind: "delivery", ID: "x", State: "rejected", Refusal: refusal}).(chatui.DeliveryMsg)
	if d.Refusal == nil || *d.Refusal != (chatui.AttachmentRefusal{Reason: "consumed", Index: 1, MessageID: "m1"}) {
		t.Fatal(d)
	}
	m := chatViewEvent(chatstream.Event{Kind: "message", Message: chatstream.Message{ID: "p", Text: "[Image #1]",
		Attachments: []chatstream.Attachment{{Artifact: chatstream.Artifact{ID: "a", Name: "n.png", SHA256: "s", Bytes: 3}, At: 0}}}}).(chatui.IncomingMsg)
	if len(m.Message.Attachments) != 1 || m.Message.Attachments[0].ID != "a" || m.Message.Attachments[0].At != 0 {
		t.Fatal(m)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
