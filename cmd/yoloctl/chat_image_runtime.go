package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"strconv"

	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
)

type chatImageConnection interface {
	Verify(context.Context) error
	Run(context.Context, []string, *os.File, io.Writer, io.Writer) error
	// ServerFeatures is the running server's feature list from the applied
	// state the last Verify checked.
	ServerFeatures() managedchat.Features
}

// This host-only operation never stages a file or opens an IRC connection.
// The existing human stream must already be joined and allowed to speak;
// AIRC enforces that permission at the artifact POST commit.
func runControllerChatImage(ctx context.Context, req controller.Request, in *os.File, out io.Writer) error {
	if !currentControllerPrincipal(ctx).Admin() {
		return errors.New("image publication requires the human host endpoint")
	}
	input, err := decodeChatImageRequest(req)
	if err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { _ = in.Close() })
	defer stop()
	if err := ctx.Err(); err != nil {
		return err
	}
	store, err := controller.NativeChatStore()
	if err != nil {
		return err
	}
	room, err := store.ReadManifestSnapshot()
	if err != nil {
		return err
	}
	if err := input.matchesRoom(room); err != nil {
		return err
	}
	png, err := readChatImage(in, input)
	if err != nil {
		return err
	}
	conn, err := openManagedChatConnection(ctx, req.Space, store)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	result, err := executeChatImageUpload(ctx, req.ID, input, png, conn.Room, conn, func() error {
		current, err := store.ReadManifestSnapshot()
		if err != nil {
			return err
		}
		return input.matchesRoom(current)
	})
	if err != nil {
		return err
	}
	if err := json.NewEncoder(out).Encode(result); err != nil {
		return &controller.EffectsUncertain{Cause: err}
	}
	return nil
}

// Everything before runChatImageCommand is read-only. A refusal before that
// boundary is a typed result or an error, never "uncertain". After it, only a
// verified reply or AIRC's verified failure report is a result.
func executeChatImageUpload(ctx context.Context, requestID string, input chatImageRequest, png []byte, room *managedchat.Room, conn chatImageConnection, authorize func() error) (chatImageResult, error) {
	var result chatImageResult
	if err := input.validate(); err != nil {
		return result, err
	}
	if err := validateChatImage(png); err != nil {
		return result, err
	}
	if int64(len(png)) != input.Bytes || chatImageHash(png) != input.SHA256 {
		return result, errors.New("image staging bytes changed before launch")
	}
	if err := input.matchesRoom(room); err != nil {
		return result, err
	}
	var probe bytes.Buffer
	if err := conn.Run(ctx, []string{"/usr/local/bin/airc", "features"}, nil, &boundedChatWriter{Out: &probe, Remaining: managedchat.ControlLimit}, &boundedChatWriter{Out: io.Discard, Remaining: chatImageReplyLimit}); err != nil {
		return result, errors.New("could not inspect the confined artifact client")
	}
	var features managedchat.Features
	if json.Unmarshal(probe.Bytes(), &features) != nil {
		return result, errors.New("invalid artifact client feature response")
	}
	if err := conn.Verify(ctx); err != nil {
		return result, err
	}
	// Uploads need the artifact client and upload IDs on both sides of the
	// running pair. A pair mixed by a controller-only update, or an older
	// client, is refused here, before any effect.
	client := []string{"artifact-cli", "artifact-metadata", chatImageUploadIDFeature, chatstream.AttachmentsFeature}
	if slices.ContainsFunc(client, func(name string) bool { return !features.Has(name) }) || !conn.ServerFeatures().Has(chatImageUploadIDFeature) {
		return chatImageResult{RequestID: requestID, PublicationToken: input.PublicationToken, chatImageFailure: chatImageFailure{Kind: chatImageNeedsUpgrade}}, nil
	}
	if err := authorize(); err != nil {
		return result, err
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if err := controller.BeginScopedEffects(ctx, chatIntent("")); err != nil {
		return result, err
	}
	raw, err := runChatImageCommand(ctx, conn, input, png)
	switch {
	case err == nil:
		result, err = decodeChatImageStageReply(raw, input, requestID)
	case chatClientExitStatus(err) == 1:
		// AIRC exits with status 1 for a handled failure and then wrote
		// its report on stdout.
		var failure chatImageFailure
		if failure, err = decodeChatImageFailure(raw); err == nil {
			result = chatImageResult{RequestID: requestID, PublicationToken: input.PublicationToken, chatImageFailure: failure}
			if failure.Kind == "no_answer" {
				result.Backend, result.Server = chatImageBackend(room)
			}
		}
	}
	if err != nil {
		return chatImageResult{}, &controller.EffectsUncertain{Cause: errors.New("image staging did not return a verified reply; staging itself makes no announcement")}
	}
	return result, nil
}

// chatImageUploadIDFeature is AIRC's upload-ID route with its typed report.
const chatImageUploadIDFeature = managedchat.UploadIDFeature

// chatImageBackend names the room's backend for the action after no_answer.
func chatImageBackend(room *managedchat.Room) (string, string) {
	if room.Backend.IsService() {
		return chatImageBackendService, ""
	}
	return chatImageBackendBox, room.Server.Name
}

// chatClientExitStatus is the confined client's own exit status, or -1 when
// the error is anything else. The box transport runs the client itself; the
// VM service carries only its handled-failure status.
func chatClientExitStatus(err error) int {
	// *ssh.ExitError on the box transport, vmwire.ChatClientExit on the VM
	// service.
	var exit interface{ ExitStatus() int }
	if errors.As(err, &exit) {
		return exit.ExitStatus()
	}
	return -1
}

// runChatImageCommand keeps bounded stdout also when the client exits
// nonzero: its failure report is there.
func runChatImageCommand(ctx context.Context, conn chatImageConnection, input chatImageRequest, png []byte) ([]byte, error) {
	reader, writer, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer func() { _ = reader.Close(); _ = writer.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = reader.Close(); _ = writer.Close() })
	defer stop()
	written := make(chan error, 1)
	go func() {
		_, err := writer.Write(png)
		_ = writer.Close()
		written <- err
	}()
	var raw bytes.Buffer
	err = conn.Run(ctx, chatImageUploadArgv(input), reader, &boundedChatWriter{Out: &raw, Remaining: chatImageReplyLimit}, &boundedChatWriter{Out: io.Discard, Remaining: chatImageReplyLimit})
	_ = reader.Close() // unblock a writer if the confined process refused early
	writeErr := <-written
	if err != nil {
		return raw.Bytes(), err
	}
	return raw.Bytes(), writeErr
}

// chatImageUploadArgv stages the image, checked against its size and digest
// before AIRC sends it, with a typed report on failure. The VM service
// accepts only this shape (chatServiceClientOperation).
func chatImageUploadArgv(input chatImageRequest) []string {
	return []string{"/usr/local/bin/airc", "artifact", "upload", "--config", managedchat.HumanMount + "/client.toml",
		"--channel", input.Channel, "--name", input.filename(), "--stdin", "--stage",
		"--expect-bytes", strconv.FormatInt(input.Bytes, 10), "--expect-sha256", input.SHA256, "--report-failure"}
}
