package main

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/leogr/yoloctl/internal/managedchat"
)

// A channel whose creation was interrupted has no server ID yet. A change to it
// names chat ensure for that space, and works once ensure recorded the ID.
func TestInterruptedChannelCreationNamesEnsure(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	fake := &fakeChatControl{schema: managedchat.InviteAccessSchema, channelID: "5828f45c-8d70-4ecd-83e4-73a24efd1c23", channelState: "active",
		features: append(slices.Clone(deleteFeatures), "channel-archive-reload", "invite-access", "control-invite-access")}
	store, room := liveAccessRoomFixture(t, true)
	inventory := managedchat.Inventory{Complete: true, Declarations: map[string]string{"worker": managedchat.NewID()}, Runtime: map[string]bool{}}
	room, err := store.CreateChannel(room.ID, "#build", room.Generation, inventory)
	if err != nil {
		t.Fatal(err)
	}
	room, err = store.Enroll(managedchat.Box{Name: "worker", ID: inventory.Declarations["worker"]}, room.Generation, inventory)
	if err != nil {
		t.Fatal(err)
	}
	if fake.applied, err = store.Render(room); err != nil {
		t.Fatal(err)
	}
	control := fake.serve(t, store)
	const want = "Channel #build is not completely set up. Run yoloctl chat ensure --space work, then try again."
	actions := map[string][]string{
		"add": {"worker", "build"}, "remove": {"worker", "build"}, "open": {"build"}, "close": {"build"},
		"archive": {"build"}, "delete": {"build"},
	}
	check := func(room *managedchat.Room, live bool, wantErr string) {
		t.Helper()
		snapshot, err := channelSnapshot(managedchat.Status{Room: room, RuntimeApplied: true})
		if err != nil {
			t.Fatal(err)
		}
		snapshot.LiveAccess = live
		for action, args := range actions {
			if !live && (action == "open" || action == "close") {
				continue // these need live access and say so
			}
			input, err := channelRequestFromSnapshot(snapshot, action, args, 0)
			if err != nil {
				t.Fatalf("%s: %v", action, err)
			}
			err = requireSettledChannel("work", snapshot, input)
			if wantErr != "" {
				if err == nil || err.Error() != wantErr {
					t.Errorf("%s: %v, want %q", action, err, wantErr)
				}
				continue
			}
			if err != nil {
				t.Errorf("%s: %v", action, err)
				continue
			}
			input.Confirm = input.Confirm || action == "open" || action == "close"
			raw, err := json.Marshal(input)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := decodeChatChannelRequest("chat.channel."+action, raw); err != nil {
				t.Errorf("%s request: %v", action, err)
			}
		}
		create, err := channelRequestFromSnapshot(snapshot, "create", []string{"later"}, 0)
		if err != nil {
			t.Fatal(err)
		}
		if err := requireSettledChannel("work", snapshot, create); err != nil {
			t.Errorf("create of another channel: %v", err)
		}
	}
	check(room, true, want)
	check(room, false, "") // a room without live access has no server IDs

	settled, _, err := proveLiveChannelPublication(t.Context(), store, room, control) // what chat ensure does
	if err != nil {
		t.Fatal(err)
	}
	check(settled, true, "")
}
