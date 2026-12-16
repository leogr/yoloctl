package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"

	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/vmservice"
	"github.com/leogr/yoloctl/internal/vmwire"
)

var errChatServiceStopped = errors.New("managed chat service is stopped; run chat ensure explicitly")

// The controller selects this backend only on an explicit human open and
// only when the running Firecracker image supports the complete service.
var newChatServiceRoomsEnabled = true

var chatServiceSupported = vmservice.ChatSupported
var portableChatSupported = vmservice.ChatPortable

func selectChatRoomBackend(ctx context.Context, space string, store managedchat.Store, explicitOpen bool) (managedchat.ServerBackend, error) {
	room, err := store.Load()
	persisted := err == nil
	if persisted {
		if room.Backend == "" {
			return "", nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	} else if !newChatServiceRoomsEnabled || !explicitOpen {
		return "", nil
	}
	// A Lima profile is usable for restored service rooms. First-room routing
	// on Lima is unchanged until the service-only creation stage activates.
	if native := spaceenv.Current(); !persisted && native != nil && native.ServiceManager != "microvm" {
		return "", nil
	}
	portable, err := portableChatSupported(ctx, container.New(space))
	if errors.Is(err, vmservice.ErrChatServiceUnsupported) && !persisted {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if persisted {
		if room.Backend == managedchat.ServerBackendVM && !portable {
			return "", fmt.Errorf("%w. Recreate the Firecracker space with --update-vm-image", vmservice.ErrChatServiceUnsupported)
		}
		return room.Backend, nil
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
	observed, err := observeChatServiceUnit(ctx, c, r)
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

var observeEnsureChatService = observeChatServiceUnit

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
		control, err = chatServiceControl(ctx, space, r)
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
