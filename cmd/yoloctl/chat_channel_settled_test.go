package main

import (
	"context"
	"slices"
	"testing"

	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/managedchat"
)

// liveBuildRoom is a live-access room with #build active and one enrolled
// box, served by the fake AIRC control.
func liveBuildRoom(t *testing.T) (*fakeChatControl, managedchat.Store, managedchat.Inventory, *managedchat.Room, managedchat.Control, managedchat.ChannelMember) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	const buildUUID = "5828f45c-8d70-4ecd-83e4-73a24efd1c23"
	fake := &fakeChatControl{schema: managedchat.InviteAccessSchema, channelID: buildUUID, channelState: "active",
		features: append(slices.Clone(deleteFeatures), "channel-archive-reload", "invite-access", "control-invite-access")}
	store, room := liveAccessRoomFixture(t, true)
	inventory := managedchat.Inventory{Complete: true, Declarations: map[string]string{"worker": managedchat.NewID()}, Runtime: map[string]bool{}}
	room, err := store.CreateChannel(room.ID, "#build", room.Generation, inventory)
	if err != nil {
		t.Fatal(err)
	}
	room.Channels[1].AIRCID = buildUUID
	writeLiveAccessFixture(t, store, room)
	room, err = store.Enroll(managedchat.Box{Name: "worker", ID: inventory.Declarations["worker"]}, room.Generation, inventory)
	if err != nil {
		t.Fatal(err)
	}
	if fake.applied, err = store.Render(room); err != nil {
		t.Fatal(err)
	}
	worker, _ := activeChatMember(room, "worker")
	control := fake.serve(t, store)
	old := openGroupChannelAccessControl
	t.Cleanup(func() { openGroupChannelAccessControl = old })
	openGroupChannelAccessControl = func(context.Context, string, *managedchat.Room, []boxstate.Box) (managedchat.Control, error) {
		return control, nil
	}
	return fake, store, inventory, room, control, managedchat.ChannelMember{MemberID: worker.ID, BoxID: worker.BoxID}
}

func buildRequest(room *managedchat.Room) chatChannelRequest {
	build := room.Channels[1]
	return chatChannelRequest{DiskID: room.DiskID, AIRCID: build.AIRCID, RoomID: room.ID, ChannelID: build.ID, Generation: room.Generation}
}

func loadSettled(t *testing.T, store managedchat.Store) *managedchat.Room {
	t.Helper()
	room, err := store.Load()
	if err != nil || room.ChannelLifecyclePending {
		t.Fatalf("channel lifecycle did not settle: %+v, %v", room, err)
	}
	return room
}

// The steps after a settled change compare the room with the saved one, so
// each command must go on with the room as it was settled.
func TestLiveArchiveRestoreAndPurgeReportSuccess(t *testing.T) {
	fake, store, inventory, room, control, worker := liveBuildRoom(t)
	input := buildRequest(room)
	if _, err := mutateChatChannels(t.Context(), "chat.channel.archive", input, store, inventory, room, control); err != nil {
		t.Fatalf("archive was applied, but the command failed: %v", err)
	}
	archived := loadSettled(t, store)
	if len(archived.ArchivedChannels) != 1 || fake.channelState != "archived" {
		t.Fatalf("archive: server %s, room %+v", fake.channelState, archived)
	}

	restore := input
	restore.Generation, restore.Members = archived.Generation, []managedchat.ChannelMember{worker}
	snapshot, err := applyLiveChannelGroup(t.Context(), store, archived, "chat.channel.restore", restore, inventory, nil)
	account, _ := managedchat.AuthAccount(worker.MemberID)
	if err != nil || fake.invitedAccount != account {
		t.Fatalf("restore --member worker: %v, invited %q, group %+v", err, fake.invitedAccount, snapshot.AccessGroup)
	}
	restored := loadSettled(t, store)
	if len(restored.ArchivedChannels) != 0 || fake.channelState != "active" {
		t.Fatalf("restore: server %s, room %+v", fake.channelState, restored)
	}

	fake.invitedAccount = "" // aircd drops the grants of an archived channel
	input.Generation = restored.Generation
	if _, err := mutateChatChannels(t.Context(), "chat.channel.archive", input, store, inventory, restored, control); err != nil {
		t.Fatal(err)
	}
	archived = loadSettled(t, store)
	input.Generation, input.Confirm = archived.Generation, true
	if _, err := mutateChatChannels(t.Context(), "chat.channel.purge", input, store, inventory, archived, control); err != nil {
		t.Fatalf("purge was applied, but the command failed: %v", err)
	}
	if purged := loadSettled(t, store); len(purged.DeletedChannels) != 1 || fake.channelState != "purged" {
		t.Fatalf("purge: server %s, room %+v", fake.channelState, purged)
	}
}

// chat ensure is the remedy after a lost archive acknowledgment.
func TestLiveEnsureSettlesAPendingArchive(t *testing.T) {
	fake, store, inventory, room, control, _ := liveBuildRoom(t)
	fake.loseAppliedAck = true
	if _, err := mutateChatChannels(t.Context(), "chat.channel.archive", buildRequest(room), store, inventory, room, control); err == nil {
		t.Fatal("lost acknowledgment was reported as applied")
	}
	pending, err := store.Load()
	if err != nil || !pending.ChannelLifecyclePending {
		t.Fatalf("archive is not pending: %+v, %v", pending, err)
	}
	before, err := control.Call(t.Context(), "status")
	if err != nil {
		t.Fatal(err)
	}
	proof, err := store.Render(pending)
	if err != nil {
		t.Fatal(err)
	}
	if err := reconcileChatChannelLifecycle(t.Context(), store, pending, control, before, proof, true); err != nil {
		t.Fatalf("chat ensure settled the archive, but failed: %v", err)
	}
	if settled := loadSettled(t, store); len(settled.ArchivedChannels) != 1 {
		t.Fatalf("settled room: %+v", settled)
	}
}
