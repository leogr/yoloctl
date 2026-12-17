package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/leogr/yoloctl/internal/chatimage"
	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/vmservice"
	"github.com/leogr/yoloctl/internal/vmwire"
)

// chatArtifactReadRequest names one artifact of an authenticated message by
// its validated tuple and the identities it was seen under. It carries no
// filename, URL, path or credential.
type chatArtifactReadRequest struct {
	RoomID    string `json:"room_id"`
	DiskID    string `json:"disk_id"`
	HumanID   string `json:"human_id"`
	ChannelID string `json:"channel_id"`
	Channel   string `json:"channel"`
	MessageID string `json:"message_id"`
	Artifact  string `json:"artifact"`
	Export    bool   `json:"export,omitempty"`
	Bytes     int64  `json:"bytes"`
	SHA256    string `json:"sha256"`
}

func (r chatArtifactReadRequest) validate() error {
	for _, id := range []string{r.RoomID, r.DiskID, r.HumanID, r.ChannelID} {
		if layout.ValidateIdentity(id) != nil {
			return errors.New("invalid artifact read identity")
		}
	}
	if err := managedchat.ValidateChannelName(r.Channel); err != nil {
		return err
	}
	if !chatstream.ValidArtifactID(r.MessageID) || !chatstream.ValidArtifactID(r.Artifact) ||
		!chatstream.ValidArtifactHash(r.SHA256) || r.Bytes < 0 || (r.Bytes == 0 && !r.Export) || r.Bytes > chatimage.MaxArtifactBytes {
		return errors.New("artifact read needs a valid message, artifact, SHA256 and a size of at most 8 MiB")
	}
	return nil
}

func decodeChatArtifactReadRequest(req controller.Request) (chatArtifactReadRequest, error) {
	var input chatArtifactReadRequest
	if req.Method != "chat.artifact.read" || len(req.Args) != 0 || len(req.Flags) != 0 || req.Terminal || req.View || req.Session != nil ||
		req.Cwd != "" || req.Term != "" || req.Rows != 0 || req.Cols != 0 || len(req.Payload) > 2048 {
		return input, errors.New("artifact read accepts only typed metadata")
	}
	wire := struct {
		*chatArtifactReadRequest
		Bytes *int64 `json:"bytes"`
	}{chatArtifactReadRequest: &input}
	if err := decodeBoundedJSON(bytes.NewReader(req.Payload), &wire, 2048); err != nil || wire.Bytes == nil {
		return input, errors.New("invalid artifact read metadata")
	}
	input.Bytes = *wire.Bytes
	return input, input.validate()
}

// chatArtifactReadPayload is the request payload for a validated read.
func chatArtifactReadPayload(r chatArtifactReadRequest) []byte {
	raw, _ := json.Marshal(r)
	return raw
}

// matchesRoom requires the room, disk and human the message was seen under,
// a prepared and running room, and the human's current membership of that
// channel. AIRC remains authoritative for the read itself.
func (r chatArtifactReadRequest) matchesRoom(room *managedchat.Room) error {
	if room == nil || room.ID != r.RoomID || room.DiskID != r.DiskID || room.Human.ID != r.HumanID || !room.Prepared || !room.RuntimeEnabled {
		return errors.New("chat room, disk or human identity changed; reopen the chat")
	}
	for _, channel := range room.ChannelCatalog() {
		if channel.ID != r.ChannelID || channel.Name != r.Channel {
			continue
		}
		if room.Schema == managedchat.LiveAccessRoomSchema && channel.AIRCID != "" ||
			slices.Contains(channel.Members, r.HumanID) {
			return nil
		}
	}
	return errors.New("chat channel identity or access changed")
}

// runControllerChatArtifactRead is the host-only read-only operation: it
// verifies the managed chat peer and the request's identities, runs the
// confined guest reader once, verifies its frame against the request and writes the
// bytes to out. It never stages, uploads, joins or retries.
func runControllerChatArtifactRead(ctx context.Context, req controller.Request, out io.Writer) error {
	if !currentControllerPrincipal(ctx).Admin() {
		return errors.New("artifact read requires the human host endpoint")
	}
	input, err := decodeChatArtifactReadRequest(req)
	if err != nil {
		return err
	}
	store, err := controller.NativeChatStore()
	if err != nil {
		return err
	}
	conn, err := openManagedChatConnection(ctx, req.Space, store)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	data, err := executeChatArtifactRead(ctx, req.Space, input, conn.Room, conn, func() error {
		current, err := store.ReadManifestSnapshot()
		if err != nil {
			return err
		}
		if err := input.matchesRoom(current); err != nil {
			return err
		}
		return conn.checkArtifactReader(ctx, req.Space, input.Export, input.Bytes)
	})
	if err != nil {
		return err
	}
	return writeChatArtifactResult(out, input, data)
}

func writeChatArtifactResult(out io.Writer, input chatArtifactReadRequest, data []byte) error {
	if input.Export {
		if data == nil {
			return nil // confirmed miss
		}
		if _, err := out.Write(binary.BigEndian.AppendUint32(nil, uint32(len(data)))); err != nil {
			return err
		}
	}
	_, err := out.Write(data)
	return err
}

// checkArtifactReader checks the guest reader of the verified service before
// a read: the 8 MiB reader for a large file, export support for an export.
func (c *managedChatConnection) checkArtifactReader(ctx context.Context, space string, export bool, size int64) error {
	if size > vmwire.ChatArtifactDefaultLimit {
		return requireChatServiceArtifact8(ctx, container.New(space))
	}
	if export {
		return vmservice.RequireChatExportDownload(ctx, container.New(space), c.service.Name)
	}
	return nil
}

// executeChatArtifactRead is everything after the connection: identity and
// feature checks, one guest read with a cancel-only input pipe, and strict
// verification of its single frame.
func executeChatArtifactRead(ctx context.Context, space string, input chatArtifactReadRequest, room *managedchat.Room, conn chatImageConnection, authorize func() error) ([]byte, error) {
	if err := input.validate(); err != nil {
		return nil, err
	}
	if err := input.matchesRoom(room); err != nil {
		return nil, err
	}
	var probe bytes.Buffer
	if err := conn.Client(ctx, vmwire.ChatClientRequest{Operation: vmwire.ChatClientFeatures}, nil, &boundedChatWriter{Out: &probe, Remaining: managedchat.ControlLimit}, &boundedChatWriter{Out: io.Discard, Remaining: chatImageReplyLimit}); err != nil {
		return nil, errors.New("could not inspect the confined artifact client")
	}
	var features managedchat.Features
	if json.Unmarshal(probe.Bytes(), &features) != nil {
		return nil, errors.New("invalid artifact client feature response")
	}
	if err := features.Require("artifact-cli"); err != nil {
		return nil, err
	}
	if input.Export && features.Require("artifact-download-unavailable") != nil {
		return nil, fmt.Errorf("artifact export needs a newer AIRC client in the VM chat service; use a compatible yoloctl build and run yoloctl space upgrade %s", shellQuote(space))
	}
	if err := conn.Verify(ctx); err != nil {
		return nil, err
	}
	if err := authorize(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	raw, notice, err := runChatArtifactDownload(ctx, conn, input)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		if line := artifactReadFailure(notice); line != "" {
			return nil, errors.New("artifact read failed: " + line)
		}
		return nil, errors.New("artifact read failed")
	}
	return verifyChatArtifactFrame(raw, input)
}

// runChatArtifactDownload runs the guest reader with a dedicated pipe as its
// input: the write end stays open until the run returns, and cancellation
// closes it, which the reader treats as cancel. Its output and notices are bounded.
func runChatArtifactDownload(ctx context.Context, conn chatImageConnection, input chatArtifactReadRequest) ([]byte, []byte, error) {
	reader, writer, err := os.Pipe()
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = reader.Close(); _ = writer.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = writer.Close() })
	defer stop()
	size := input.Bytes
	req := vmwire.ChatClientRequest{Operation: vmwire.ChatClientDownload, Artifact: input.Artifact, Bytes: &size, SHA256: input.SHA256}
	if input.Export {
		req.Operation = vmwire.ChatClientExportDownload
	}
	var out, notice bytes.Buffer
	err = conn.Client(ctx, req, reader,
		&boundedChatWriter{Out: &out, Remaining: 4 + int(input.Bytes)},
		&boundedChatWriter{Out: &notice, Remaining: chatImageReplyLimit})
	return out.Bytes(), notice.Bytes(), err
}

// verifyChatArtifactFrame accepts exactly one frame of the requested size
// and hash and nothing after it. Call only after a successful operation.
// Export returns nil for no frame and a non-nil empty slice for a verified empty file.
func verifyChatArtifactFrame(raw []byte, input chatArtifactReadRequest) ([]byte, error) {
	if input.Export && len(raw) == 0 {
		return nil, nil
	}
	if len(raw) < 4 || int64(binary.BigEndian.Uint32(raw)) != input.Bytes || int64(len(raw)-4) != input.Bytes {
		return nil, errors.New("artifact read returned an incomplete or oversized frame")
	}
	data := raw[4:]
	if chatImageHash(data) != input.SHA256 {
		return nil, errors.New("artifact read bytes do not match the message")
	}
	return data, nil
}

// artifactReadFailure is the guest reader's one-line reason, printable and bounded.
func artifactReadFailure(notice []byte) string {
	line, _, _ := strings.Cut(string(notice), "\n")
	var b strings.Builder
	for _, r := range line {
		if b.Len() >= 200 {
			break
		}
		if r < 0x20 || r == 0x7f || r >= 0x80 && r <= 0x9f {
			r = ' '
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}
