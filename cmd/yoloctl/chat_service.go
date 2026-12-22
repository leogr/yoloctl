package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/legacychat"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/vmservice"
	"github.com/leogr/yoloctl/internal/vmwire"
)

var (
	errChatServiceStopped = errors.New("managed chat service is stopped; run chat ensure explicitly")
	errChatServiceFailed  = errors.New("managed chat service state is failed; inspect it or run chat ensure explicitly")
)

var portableChatSupported = vmservice.ChatPortable

// requireServiceChatRoom refuses ordinary use of a room still on its old
// server box, or one whose move is in progress, with the one remedy. It runs
// after authorization and identity checks and writes nothing.
func requireServiceChatRoom(space string, store managedchat.Store, room *managedchat.Room) error {
	if room == nil {
		return nil
	}
	if legacychat.Is(room) {
		return legacychat.Error(space)
	}
	err := agentbox.CheckChatMigration(store, room)
	if errors.Is(err, agentbox.ErrMigrationPending) {
		return legacychat.Error(space)
	}
	return err
}

// ensureServiceRoom reserves or prepares the room on its selected service.
// The controller never creates or publishes a room without one; the shared
// store keeps reading the rooms earlier releases wrote.
func ensureServiceRoom(store managedchat.Store, server, human string, inventory managedchat.Inventory, backend managedchat.ServerBackend, newRoomMaxBytes int) (*managedchat.Room, error) {
	if !backend.IsService() {
		return nil, errors.New("a managed chat room needs a selected VM service")
	}
	return store.EnsureBackendWithArtifactLimit(server, human, inventory, backend, newRoomMaxBytes)
}

// selectChatRoomBackend returns the room's recorded service spelling, or
// selects one for a new room on either adapter: vm-service for portable
// media, the older Firecracker spelling for its launcher. Media without the
// service get the existing VM replacement diagnosis.
func selectChatRoomBackend(ctx context.Context, space string, store managedchat.Store) (managedchat.ServerBackend, error) {
	room, err := store.Load()
	if err == nil {
		if err := requireServiceChatRoom(space, store, room); err != nil {
			return "", err
		}
		portable, err := portableChatSupported(ctx, container.New(space))
		if err != nil {
			return "", err
		}
		if room.Backend == managedchat.ServerBackendVM && !portable {
			// Only the older Firecracker launcher answers nonportable.
			return "", fmt.Errorf("%w. Recreate the Firecracker space with --update-vm-image", vmservice.ErrChatServiceUnsupported)
		}
		return room.Backend, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	portable, err := portableChatSupported(ctx, container.New(space))
	if err != nil {
		return "", err
	}
	if portable {
		return managedchat.ServerBackendVM, nil
	}
	return managedchat.ServerBackendFirecracker, nil
}

// chatServiceSpelling is the service marker a room selects on this VM:
// vm-service for portable media, the older Firecracker spelling for its
// launcher. Media without the service still get vm-service; their first
// start names the VM replacement.
func chatServiceSpelling(ctx context.Context, c *container.Client) (managedchat.ServerBackend, error) {
	portable, err := portableChatSupported(ctx, c)
	if errors.Is(err, vmservice.ErrChatServiceUnsupported) {
		return managedchat.ServerBackendVM, nil
	}
	if err != nil {
		return "", err
	}
	if portable {
		return managedchat.ServerBackendVM, nil
	}
	return managedchat.ServerBackendFirecracker, nil
}

func observeChatServiceUnit(ctx context.Context, c *container.Client, r *managedchat.Room) (vmwire.UnitProcess, error) {
	if err := vmservice.RequireChatRoomSupport(ctx, c, r.Backend == managedchat.ServerBackendVM); err != nil {
		return vmwire.UnitProcess{}, err
	}
	unit, err := vmwire.ChatServiceUnit(r.DiskID, r.ID)
	if err != nil {
		return vmwire.UnitProcess{}, err
	}
	return vmservice.Process(ctx, c, unit.Name)
}

func chatServiceControl(ctx context.Context, space string, r *managedchat.Room) (managedchat.Control, error) {
	native := spaceenv.Current()
	if native == nil || native.DiskID != r.DiskID || native.Space != space {
		return managedchat.Control{}, errors.New("chat service requires the selected native controller")
	}
	c := container.New(space)
	observed, err := observeEnsureChatService(ctx, c, r)
	if err != nil {
		return managedchat.Control{}, err
	}
	return chatServiceControlForProcess(native, r, observed)
}

func chatServiceControlForProcess(native *spaceenv.Context, r *managedchat.Room, observed vmwire.UnitProcess) (managedchat.Control, error) {
	switch observed.State {
	case "active":
	case "inactive":
		return managedchat.Control{}, errChatServiceStopped
	case "failed":
		return managedchat.Control{}, errChatServiceFailed
	default:
		return managedchat.Control{}, fmt.Errorf("managed chat service state is %s; inspect it or run chat ensure explicitly", observed.State)
	}
	dir, err := layout.ChatControlDir(r.ID)
	if err != nil {
		return managedchat.Control{}, err
	}
	return managedchat.Control{
		Socket: filepath.Join(dir, "control.sock"),
		VerifyPeer: func(conn *net.UnixConn) error {
			return verifyChatServicePeer(conn, observed.PID, native.UID, native.GID, vmwire.GuestAIRCServer)
		},
	}, nil
}

var (
	observeEnsureChatService = observeChatServiceUnit
	ensureChatServiceControl = chatServiceControl
)

// A continuing room can settle work with its existing writer. A cold room
// needs upgrade admission before ensure can publish roles or change its limit.
func guardContinuingChatEnsure(ctx context.Context, space string, room *managedchat.Room, changesLimit bool) error {
	if room == nil || !room.RuntimeEnabled || !room.Backend.IsService() {
		return nil
	}
	upgradeErr := requireChatBackupBeforeStart(ctx, space, room)
	// Changing the limit itself requires a stopped writer. That path
	// cannot preserve the legacy publication unless upgrade runs first.
	if upgradeErr == nil || changesLimit {
		return upgradeErr
	}
	observed, err := observeEnsureChatService(ctx, container.New(space), room)
	if err != nil {
		return err
	}
	if observed.State != "active" {
		return upgradeErr
	}
	return nil
}

func ensureManagedChatService(ctx context.Context, space string, store managedchat.Store, r *managedchat.Room, boxes []boxstate.Box) error {
	for _, box := range boxes {
		if box.Name == r.Server.Name {
			return errors.New("managed chat service reservation conflicts with a box; inspect the native declarations")
		}
	}
	c := container.New(space)
	observed, err := observeEnsureChatService(ctx, c, r)
	if err != nil {
		return err
	}
	var control managedchat.Control
	var before managedchat.Applied
	switch observed.State {
	case "inactive", "failed":
	case "active":
		control, err = ensureChatServiceControl(ctx, space, r)
		if err != nil {
			return err
		}
		before, err = waitManagedServer(ctx, control)
		if err != nil {
			return err
		}
	default:
		return fmt.Errorf("managed chat service state is %s; inspect it before retrying", observed.State)
	}
	if observed.State != "active" {
		_, err := startManagedChatService(ctx, c, space, store, r)
		return err
	}
	proof, err := store.Render(r)
	if err != nil {
		return err
	}
	if r.ChannelLifecyclePending {
		return reconcileChatChannelLifecycle(ctx, store, r, control, before, proof, true)
	}
	if before.Matches(proof) == nil {
		return recordAppliedChoiceOperators(ctx, control, store, r, proof, nil)
	}
	return recordAppliedChoiceOperators(ctx, control, store, r, proof, applyChatChannelProof(ctx, control, before, proof))
}

// startManagedChatService is the cold start of a stopped unit: render, start
// the fixed unit once, wait for its control and settle the room on it.
// requested reports whether the start reached the guest supervisor.
func startManagedChatService(ctx context.Context, c *container.Client, space string, store managedchat.Store, r *managedchat.Room) (requested bool, _ error) {
	if err := requireChatBackupBeforeStart(ctx, space, r); err != nil {
		return false, err
	}
	if r.ArtifactMaxBytes != 0 {
		if err := requireChatServiceArtifact8(ctx, c); err != nil {
			return false, err
		}
	}
	proof, err := store.Render(r)
	if err != nil {
		return false, err
	}
	if err := managedchat.PrepareEndpoints(spaceenv.RunRoot, &managedchat.Projection{RoomID: r.ID}, store.UID, store.GID); err != nil {
		return false, err
	}
	unit, err := vmwire.ChatServiceUnit(r.DiskID, r.ID)
	if err != nil {
		return false, err
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if err := vmservice.Start(ctx, c, unit); err != nil {
		return true, err
	}
	control, err := chatServiceControl(ctx, space, r)
	if err != nil {
		return true, err
	}
	applied, err := waitManagedServer(ctx, control)
	if err != nil {
		return true, err
	}
	if r.ChannelLifecyclePending {
		return true, reconcileChatChannelLifecycle(ctx, store, r, control, applied, proof, true)
	}
	return true, recordAppliedChoiceOperators(ctx, control, store, r, proof, applied.Matches(proof))
}

func reloadChatService(ctx context.Context, space string, store managedchat.Store, r *managedchat.Room, want managedchat.Rendered) error {
	control, err := chatServiceControl(ctx, space, r)
	if err != nil {
		return err
	}
	before, err := waitManagedServer(ctx, control)
	if err != nil {
		return err
	}
	if r.ChannelLifecyclePending {
		return reconcileChatChannelLifecycle(ctx, store, r, control, before, want, false)
	}
	return recordAppliedChoiceOperators(ctx, control, store, r, want, applyChatChannelProof(ctx, control, before, want))
}
