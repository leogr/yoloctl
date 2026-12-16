package main

import (
	"context"
	"errors"
	"io"
	"os"
	"reflect"
	"slices"
	"strconv"

	"github.com/leogr/yoloctl/internal/browserbridge"
	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/vmservice"
	"github.com/leogr/yoloctl/internal/vmwire"
)

func openChatServiceConnection(ctx context.Context, space string, store managedchat.Store, room *managedchat.Room) (*managedChatConnection, error) {
	native := spaceenv.Current()
	if native == nil || native.DiskID != room.DiskID || native.Space != space {
		return nil, errors.New("chat service requires the selected native controller")
	}
	observed, err := observeChatServiceUnit(ctx, container.New(space), room)
	if err != nil {
		return nil, err
	}
	c := &managedChatConnection{Room: room, store: store, service: &observed, space: space}
	if err := c.Verify(ctx); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *managedChatConnection) verifyChatServiceConnection(ctx context.Context, room *managedchat.Room) error {
	native := spaceenv.Current()
	if native == nil || native.DiskID != room.DiskID || native.Space != c.space {
		return errors.New("chat service requires the selected native controller")
	}
	observed, err := vmservice.Process(ctx, container.New(c.space), c.service.Name)
	if err != nil {
		return err
	}
	if observed != *c.service {
		return errors.New("managed chat service changed during verification")
	}
	control, err := chatServiceControlForProcess(native, room, observed)
	if err != nil {
		return err
	}
	if err := layout.ValidateIdentity(observed.LaunchID); err != nil {
		return errors.New("guest supervisor cannot pin the chat client to a service launch")
	}
	proof, err := c.store.Expected(room)
	if err != nil {
		return err
	}
	applied, err := control.Call(ctx, "status")
	if err != nil {
		return err
	}
	if c.applied.Incarnation == "" {
		err = applied.Matches(proof)
	} else {
		err = applied.MatchesIncarnation(proof, c.applied)
	}
	if err != nil {
		return err
	}
	latest, err := c.store.ReadManifestSnapshot()
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(room, latest) {
		return errors.New("managed chat changed during service verification")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	c.applied, c.live = applied, applied.Accounts
	return nil
}

// The box path uses these fixed arguments. Translate its operations at this
// boundary, without carrying argv into the guest.
func chatServiceClientOperation(argv []string) (vmwire.ChatClientRequest, error) {
	const client = "/usr/local/bin/airc"
	const config = managedchat.HumanMount + "/client.toml"
	if slices.Equal(argv, []string{client, "features"}) {
		return vmwire.ChatClientRequest{Operation: vmwire.ChatClientFeatures}, nil
	}
	if (len(argv) == 5 || len(argv) == 6) && argv[0] == browserbridge.ChatClientLaunchCommand {
		// The sixth argument is the SYSTEM opt-in; runChatServiceClient keeps
		// it only for a guest that accepts it.
		nick, takeOver, system := argv[3], argv[4] == "take-over", len(argv) == 6
		if slices.Equal(argv, chatstream.ClientArgv(browserbridge.ChatClientLaunchCommand, client, config, nick, takeOver, system)) {
			return vmwire.ChatClientRequest{Operation: vmwire.ChatClientStream, Nick: nick, TakeOver: takeOver, SystemMessages: system}, nil
		}
	}
	export := len(argv) == 6 && argv[5] == "--report-unavailable"
	if (len(argv) == 5 || export) && argv[0] == browserbridge.RelayCommand && argv[1] == config {
		size, err := strconv.ParseInt(argv[3], 10, 64)
		if err != nil || size < 0 || (size == 0 && !export) || strconv.FormatInt(size, 10) != argv[3] {
			return vmwire.ChatClientRequest{}, errors.New("invalid chat artifact size")
		}
		operation := vmwire.ChatClientDownload
		if export {
			operation = vmwire.ChatClientExportDownload
		}
		return vmwire.ChatClientRequest{Operation: operation, Artifact: argv[2], Bytes: &size, SHA256: argv[4]}, nil
	}
	if len(argv) == 16 && slices.Equal(argv[:6], []string{client, "artifact", "upload", "--config", config, "--channel"}) && argv[7] == "--name" &&
		slices.Equal(argv[9:12], []string{"--stdin", "--stage", "--expect-bytes"}) && argv[13] == "--expect-sha256" && argv[15] == "--report-failure" {
		size, err := strconv.ParseInt(argv[12], 10, 64)
		if err != nil || size < 1 || strconv.FormatInt(size, 10) != argv[12] {
			return vmwire.ChatClientRequest{}, errors.New("invalid chat artifact size")
		}
		return vmwire.ChatClientRequest{Operation: vmwire.ChatClientUpload, Channel: argv[6], Name: argv[8], Stage: true, Bytes: &size, SHA256: argv[14]}, nil
	}
	return vmwire.ChatClientRequest{}, errors.New("unsupported managed chat client operation")
}

// chatClientSystemMessagesFn and runChatClientFn are the guest seams of
// runChatServiceClient.
var (
	chatClientSystemMessagesFn = vmservice.ChatClientSystemMessages
	runChatClientFn            = vmservice.RunChatClient
)

func (c *managedChatConnection) runChatServiceClient(ctx context.Context, argv []string, in *os.File, out, notice io.Writer) error {
	req, err := chatServiceClientOperation(argv)
	if err != nil {
		return err
	}
	req.DiskID, req.RoomID, req.LaunchID = c.Room.DiskID, c.Room.ID, c.service.LaunchID
	if req.SystemMessages {
		// An older guest refuses the field, so it gets the stream without it.
		supported, err := chatClientSystemMessagesFn(ctx, container.New(c.space), c.service.Name)
		if err != nil {
			return err
		}
		req.SystemMessages = supported
	}
	return runChatClientFn(ctx, container.New(c.space), req, in, out, notice)
}
