package main

import (
	"context"
	"errors"
	"io"
	"os"
	"reflect"

	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/vmservice"
	"github.com/leogr/yoloctl/internal/vmwire"
)

var openManagedChatConnectionFn = openManagedChatConnection

// A connection pins one verified VM chat service launch. Every client
// operation is a typed request for that launch; the controller never selects
// an executable, path, credential or argument.
type managedChatConnection struct {
	Room    *managedchat.Room
	store   managedchat.Store
	applied managedchat.Applied
	live    map[string]managedchat.Connections // last verified status, per AIRC account
	service *vmwire.UnitProcess
	space   string
}

func openManagedChatConnection(ctx context.Context, space string, store managedchat.Store) (*managedChatConnection, error) {
	room, err := store.ReadManifestSnapshot()
	if err != nil {
		return nil, err
	}
	if err := requireServiceChatRoom(space, store, room); err != nil {
		return nil, err
	}
	return openChatServiceConnection(ctx, space, store, room)
}

// Verify detects native or service replacement around setup and probing. A
// later service stop can end this connection, but cannot redirect it.
func (c *managedChatConnection) Verify(ctx context.Context) error {
	room, err := c.store.ReadManifestSnapshot()
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(c.Room, room) {
		return errors.New("managed chat identity or desired generation changed during setup")
	}
	return verifyChatServiceConnectionFn(c, ctx, room)
}

// verifyChatServiceConnectionFn is Verify's check of the pinned launch.
var verifyChatServiceConnectionFn = (*managedChatConnection).verifyChatServiceConnection

// ServerFeatures is the running server's feature list from the applied
// state the last Verify checked.
func (c *managedChatConnection) ServerFeatures() managedchat.Features {
	return c.applied.Features
}

// Connected reports whether the last verified server status counted a live
// connection of account. It is an observation, not a reservation.
func (c *managedChatConnection) Connected(account string) bool {
	return c.live[account].Connections > 0
}

// chatClientSystemMessagesFn and runChatClientFn are the guest seams of
// Client.
var (
	chatClientSystemMessagesFn = vmservice.ChatClientSystemMessages
	runChatClientFn            = vmservice.RunChatClient
)

// Client runs one fixed AIRC operation for the human of this connection's
// pinned service launch.
func (c *managedChatConnection) Client(ctx context.Context, req vmwire.ChatClientRequest, in *os.File, out, notice io.Writer) error {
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

// Close keeps the connection's API; a service connection holds no transport.
func (c *managedChatConnection) Close() error { return nil }
