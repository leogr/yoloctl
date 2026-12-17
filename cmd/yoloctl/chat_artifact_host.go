package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"strings"

	"github.com/leogr/yoloctl/internal/chatimage"
	"github.com/leogr/yoloctl/internal/config"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/tui"
)

func init() {
	tui.ReadChatArtifact = readChatArtifactForPreview
	tui.WriteChatArtifact = writeChatArtifactForSave
}

// readChatArtifactForPreview is the TUI broker's artifact reader. It routes to
// the space's host controller (space "" resolves like the CLI) and accepts
// only exactly the requested size and hash.
func readChatArtifactForPreview(ctx context.Context, space string, f chatimage.Frame) ([]byte, error) {
	req := chatArtifactReadRequest{RoomID: f.RoomID, DiskID: f.DiskID, HumanID: f.HumanID, ChannelID: f.ChannelID,
		Channel: f.Channel, MessageID: f.MessageID, Artifact: f.Artifact, Bytes: f.Bytes, SHA256: f.SHA256}
	if err := req.validate(); err != nil {
		return nil, err
	}
	resolved, _, err := config.ResolveSpace(space, space != "")
	if err != nil {
		return nil, err
	}
	boot, err := checkControllerSpace(ctx, resolved)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	err = callHostController(ctx, boot, controller.Request{ID: rand.Text(), Method: "chat.artifact.read", Space: resolved, Dash: -1,
		Payload: chatArtifactReadPayload(req)}, controller.ClientIO{
		In:  strings.NewReader(""),
		Out: &boundedChatWriter{Out: &out, Remaining: int(req.Bytes)},
		Err: &boundedChatWriter{Out: io.Discard, Remaining: chatImageReplyLimit},
	})
	if err != nil {
		return nil, err
	}
	if int64(out.Len()) != req.Bytes || chatImageHash(out.Bytes()) != req.SHA256 {
		return nil, errors.New("artifact read returned other bytes than the message names")
	}
	return out.Bytes(), nil
}

func writeChatArtifactForSave(ctx context.Context, space string, f chatimage.Frame, out io.Writer) error {
	resolved, _, err := config.ResolveSpace(space, space != "")
	if err != nil {
		return err
	}
	target, err := hostTarget(ctx, resolved)
	if err != nil {
		return err
	}
	return writeChatArtifactFromExport(ctx, target, f, out)
}

func writeChatArtifactFromExport(ctx context.Context, target controllerTarget, f chatimage.Frame, out io.Writer) error {
	req := chatArtifactReadRequest{RoomID: f.RoomID, DiskID: f.DiskID, HumanID: f.HumanID, ChannelID: f.ChannelID,
		Channel: f.Channel, MessageID: f.MessageID, Artifact: f.Artifact, Bytes: f.Bytes, SHA256: f.SHA256, Export: true}
	data, err := fetchChatExportArtifact(ctx, target, req)
	if err != nil {
		return err
	}
	if data == nil {
		return errors.New("this attachment is no longer available. Ask the sender to post it again.") //nolint:staticcheck // shown to the person as written
	}
	_, err = io.Copy(out, bytes.NewReader(data))
	return err
}
