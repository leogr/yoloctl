package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/vmguest"
	"github.com/leogr/yoloctl/internal/vmservice"
	"github.com/leogr/yoloctl/internal/vmwire"
)

const chatAccessUpgradeBackup = "pre-invite-access-state.tar"

type chatUpgradeResult struct {
	ServiceMoved bool                    `json:"service_moved"`
	Access       *chatAccessUpgradeProof `json:"access,omitempty"`
}

func (r *chatUpgradeResult) UnmarshalJSON(raw []byte) error {
	// Earlier service-only replies carry the backend move as a boolean.
	if len(raw) != 0 && (raw[0] == 't' || raw[0] == 'f') {
		return json.Unmarshal(raw, &r.ServiceMoved)
	}
	type wire chatUpgradeResult
	return json.Unmarshal(raw, (*wire)(r))
}

type chatAccessUpgradeProof struct {
	Room, Disk string
	From, To   uint64
}

func (p chatAccessUpgradeProof) validFor(disk string) bool {
	return p.Disk == disk && layout.ValidateIdentity(p.Disk) == nil && layout.ValidateIdentity(p.Room) == nil &&
		p.From != 0 && p.To > p.From && p.To == p.From+1
}

func (p chatAccessUpgradeProof) advanceApproval(saved chatDataUpgradePlan) chatDataUpgradePlan {
	if p.validFor(saved.Disk) && saved.matchesRoom(p.Disk, p.Room, p.From) {
		saved.RoomGeneration = p.To
	}
	return saved
}

type backedUpChatAccessKey struct{}

type backedUpChatAccess struct {
	room, disk string
	generation uint64
}

func withBackedUpChatAccess(ctx context.Context, room *managedchat.Room) context.Context {
	backup := backedUpChatAccess{room: room.ID, disk: room.DiskID, generation: room.Generation}
	return context.WithValue(ctx, backedUpChatAccessKey{}, backup)
}

func requireChatBackupBeforeStart(ctx context.Context, space string, room *managedchat.Room) error {
	if room.Schema == managedchat.LiveAccessRoomSchema || room.Generation == 1 {
		return nil
	}
	backup, _ := ctx.Value(backedUpChatAccessKey{}).(backedUpChatAccess)
	if backup == (backedUpChatAccess{room: room.ID, disk: room.DiskID, generation: room.Generation}) {
		return nil
	}
	return fmt.Errorf("run yoloctl space upgrade %s to back up and upgrade chat access before starting its server", space)
}

func requireInstalledChatPair(ctx context.Context) error {
	native := spaceenv.Current()
	if native == nil {
		return errors.New("checking the paired chat distribution requires the native controller")
	}
	pair, err := vmguest.InstalledChatFeatures(ctx, native.ServiceManager != "microvm")
	if err != nil {
		return err
	}
	if !pair.Invites {
		return fmt.Errorf("the installed chat server and client need invitation support; run yoloctl space upgrade %s with the matching VM distribution", native.Space)
	}
	return nil
}

func upgradeManagedChat(ctx context.Context, store managedchat.Store, notice io.Writer) (chatUpgradeResult, error) {
	var result chatUpgradeResult
	room, err := store.ReadManifestSnapshot()
	if errors.Is(err, os.ErrNotExist) {
		return result, nil
	}
	if err != nil || !room.Prepared || !room.RuntimeEnabled {
		return result, err
	}
	native := spaceenv.Current()
	moveToService := !room.Backend.IsService() && native.ServiceManager == "microvm"
	if room.Backend.IsService() || moveToService {
		if err := requireInstalledChatPair(ctx); err != nil {
			return result, err
		}
	}
	boxes, err := newBoxStateResolver().ResolveSpace(ctx, store.Space, boxstate.RuntimeInventory)
	if err != nil {
		return result, err
	}
	if room.Schema != managedchat.LiveAccessRoomSchema {
		if err := store.Verify(room); err != nil {
			return result, err
		}
		if err := settleChatBeforeAccessUpgrade(ctx, store, room, boxes); err != nil {
			return result, err
		}
		room, err = store.Load()
		if err != nil {
			return result, err
		}
	}
	if moveToService || room.Backend.IsService() {
		result.ServiceMoved, err = migrateChatRoom(ctx, store.Space, store, notice)
		if err != nil {
			return result, err
		}
		if result.ServiceMoved {
			room, err = store.Load()
			if err != nil {
				return result, err
			}
			boxes, err = newBoxStateResolver().ResolveSpace(ctx, store.Space, boxstate.RuntimeInventory)
			if err != nil {
				return result, err
			}
		}
	}
	if room.Schema == managedchat.LiveAccessRoomSchema {
		if room.AccessSourceGeneration == 0 || room.Generation != room.AccessSourceGeneration+1 {
			return result, nil
		}
	} else if !result.ServiceMoved {
		if err := backupBeforeChatAccessUpgrade(ctx, store, room, boxes, notice); err != nil {
			return result, err
		}
		ctx = withBackedUpChatAccess(ctx, room)
	}
	result.Access, err = publishChatAccessUpgrade(ctx, store, room, boxes, notice, room.Generation != 1, !result.ServiceMoved)
	return result, err
}

func settleChatBeforeAccessUpgrade(ctx context.Context, store managedchat.Store, room *managedchat.Room, boxes []boxstate.Box) error {
	if !room.ChannelLifecyclePending {
		return nil
	}
	control, err := openChannelAccessControl(ctx, store.Space, room, boxes)
	if err != nil {
		return fmt.Errorf("settle the pending channel lifecycle with its current writer before upgrading: %w", err)
	}
	before, err := control.Call(ctx, "status")
	if err != nil {
		return err
	}
	proof, err := store.Expected(room)
	if err != nil {
		return err
	}
	if err := beginChatAccessUpgrade(ctx, room); err != nil {
		return err
	}
	return reconcileChatChannelLifecycle(ctx, store, room, control, before, proof, true)
}

func beginChatAccessUpgrade(ctx context.Context, room *managedchat.Room) error {
	var scope footprint
	scope.write(chatDomain, boxResource(room.Server.Name))
	return controller.BeginScopedEffects(ctx, scope.intent(""))
}

func backupBeforeChatAccessUpgrade(ctx context.Context, store managedchat.Store, room *managedchat.Room, boxes []boxstate.Box, notice io.Writer) error {
	base, _ := layout.ChatRoomRelative(room.ID)
	dir := filepath.Join(store.Disk, base)
	present, err := safepath.RegularFileExists(dir, chatAccessUpgradeBackup)
	if err != nil {
		return err
	}
	if present {
		return backupStoppedChat(ctx, store, room, chatAccessUpgradeBackup, true)
	}
	c := container.New(store.Space)
	if room.Backend.IsService() {
		unit, err := vmwire.ChatServiceUnit(room.DiskID, room.ID)
		if err != nil {
			return err
		}
		observed, err := vmservice.Process(ctx, c, unit.Name)
		if err != nil {
			return err
		}
		if observed.State == "active" {
			control, err := chatServiceControlForProcess(spaceenv.Current(), room, observed)
			if err != nil {
				return err
			}
			if err := verifyUpgradeSource(ctx, store, room, control); err != nil {
				return err
			}
			if err := beginChatAccessUpgrade(ctx, room); err != nil {
				return err
			}
			if err := vmservice.Stop(ctx, c, unit.Name); err != nil {
				return err
			}
			observed, err = vmservice.Process(ctx, c, unit.Name)
			if err != nil {
				return err
			}
		}
		if observed.PID != 0 || observed.State != "inactive" && observed.State != "failed" {
			return errors.New("could not prove the retained chat service stopped; run space upgrade after the writer settles")
		}
	} else {
		_, cfg, running, err := verifyChatServerBox(ctx, store.Space, room, boxes)
		if err != nil {
			return err
		}
		if !running {
			return fmt.Errorf("run yoloctl chat ensure --space %s with the matched chat server image, then run space upgrade again", store.Space)
		}
		control, current, err := managedServerControl(ctx, room, cfg)
		if err != nil {
			return err
		}
		details, err := observeMigrationBox(ctx, c, room)
		if err != nil {
			return err
		}
		if details == nil || container.RunOf(current) != container.RunOf(details) {
			return errors.New("retained chat server box changed before backup")
		}
		if err := verifyUpgradeSource(ctx, store, room, control); err != nil {
			return err
		}
		if err := beginChatAccessUpgrade(ctx, room); err != nil {
			return err
		}
		if err := stopAgentboxRuntimePartsObserved(ctx, c, store.Space, room.Server.Name, notice, true, false, false); err != nil {
			return err
		}
		stopped, err := observeMigrationBox(ctx, c, room)
		if err != nil {
			return err
		}
		if stopped == nil || stopped.ID != details.ID || stopped.Running || !agentbox.NativeTaskInactive(stopped) {
			return errors.New("could not prove the same retained chat server box stopped")
		}
	}
	if err := beginChatAccessUpgrade(ctx, room); err != nil {
		return err
	}
	return backupStoppedChat(ctx, store, room, chatAccessUpgradeBackup, true)
}

func verifyUpgradeSource(ctx context.Context, store managedchat.Store, room *managedchat.Room, control managedchat.Control) error {
	status, err := control.Call(ctx, "status")
	if err != nil {
		return err
	}
	if err := status.RequireInviteAccess(); err != nil {
		return err
	}
	expected, err := store.Expected(room)
	if err != nil {
		return err
	}
	return status.Matches(expected)
}

func publishChatAccessUpgrade(ctx context.Context, store managedchat.Store, room *managedchat.Room, boxes []boxstate.Box, notice io.Writer, continuing, mayStart bool) (*chatAccessUpgradeProof, error) {
	if err := beginChatAccessUpgrade(ctx, room); err != nil {
		return nil, err
	}
	control, err := openChannelAccessControl(ctx, store.Space, room, boxes)
	if err != nil && mayStart {
		if err := ensureManagedServer(ctx, store.Space, store, room, boxes, notice); err != nil {
			return nil, err
		}
		control, err = openChannelAccessControl(ctx, store.Space, room, boxes)
	}
	if err != nil {
		return nil, err
	}
	if room.Schema == managedchat.LiveAccessRoomSchema && room.AccessSourceGeneration > 0 {
		// After a save interrupted before application, continue at the same
		// verified writer. No old roster is rendered and no run is restarted.
		before, err := control.Call(ctx, "status")
		if err != nil {
			return nil, err
		}
		if err := before.RequireInviteAccess(); err != nil {
			return nil, err
		}
		want, err := store.Expected(room)
		if err != nil {
			return nil, err
		}
		if before.Matches(want) != nil {
			if before.Generation != room.AccessSourceGeneration {
				return nil, errors.New("the chat writer has a different generation; run chat ensure before resuming the upgrade")
			}
			proof, err := store.Render(room)
			if err != nil {
				return nil, err
			}
			if err := recordAppliedChoiceOperators(ctx, control, store, room, proof, applyChatChannelProof(ctx, control, before, proof)); err != nil {
				return nil, err
			}
		}
	}
	applied, err := proveChatAccessUpgrade(ctx, store, room, control, notice)
	if err != nil {
		return nil, err
	}
	if room.Schema != managedchat.LiveAccessRoomSchema {
		var observed []managedchat.ChannelStatus
		for _, channel := range room.ChannelCatalog() {
			status, err := control.ChannelStatus(ctx, channel.Name, applied)
			if err != nil {
				return nil, err
			}
			observed = append(observed, status)
		}
		next, err := store.UpgradeInviteAccess(room, observed, continuing)
		if err != nil {
			return nil, err
		}
		proof, err := store.Render(next)
		if err != nil {
			return nil, err
		}
		if err := recordAppliedChoiceOperators(ctx, control, store, next, proof, applyChatChannelProof(ctx, control, applied, proof)); err != nil {
			return nil, err
		}
		room = next
		applied, err = proveChatAccessUpgrade(ctx, store, room, control, notice)
		if err != nil {
			return nil, err
		}
	}
	for _, channel := range room.ChannelCatalog() {
		if _, err := observeChannelAccess(ctx, control, applied, channel); err != nil {
			return nil, err
		}
	}
	for _, archived := range room.ArchivedChannels {
		observed, err := control.ChannelStatus(ctx, archived.Name, applied)
		if err != nil {
			return nil, err
		}
		if observed.State != "archived" || observed.ID != archived.AIRCID {
			return nil, errors.New("an archived channel changed identity during the chat access upgrade")
		}
	}
	if !continuing {
		return nil, nil
	}
	return &chatAccessUpgradeProof{Room: room.ID, Disk: room.DiskID, From: room.AccessSourceGeneration, To: room.Generation}, nil
}

func proveChatAccessUpgrade(ctx context.Context, store managedchat.Store, room *managedchat.Room, control managedchat.Control, notice io.Writer) (managedchat.Applied, error) {
	var status managedchat.Applied
	connection, err := openManagedChatConnection(ctx, store.Space, store)
	if err != nil {
		return status, err
	}
	if err := verifyChatAuthenticated(ctx, store.Space, room, connection, notice); err != nil {
		return status, err
	}
	status, err = control.Call(ctx, "status")
	if err != nil {
		return status, err
	}
	if err := status.RequireInviteAccess(); err != nil {
		return status, err
	}
	if err := status.Require(managedchat.UploadIDFeature, "channel-add-reload"); err != nil {
		return status, err
	}
	expected, err := store.Expected(room)
	if err != nil {
		return status, err
	}
	return status, status.MatchesIncarnation(expected, connection.applied)
}
