package managedchat

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/layout"
)

func TestUpgradeInviteAccessRetainsChannelIDsAndMarksOnlyContinuingMembers(t *testing.T) {
	for _, continuing := range []bool{true, false} {
		name := "independent import"
		if continuing {
			name = "retained room"
		}
		t.Run(name, func(t *testing.T) {
			store, inventory := fixture(t)
			room := ensure(t, store, inventory)
			var err error
			room, err = store.EnableRuntime(room.Generation, inventory)
			if err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"worker", "former"} {
				box := Box{Name: name, ID: NewID()}
				inventory.Declarations[name] = box.ID
				room, err = store.Enroll(box, room.Generation, inventory)
				if err != nil {
					t.Fatal(err)
				}
			}
			room, err = store.Revoke("former", room.Generation, inventory)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := store.Render(room); err != nil {
				t.Fatal(err)
			}
			base, _ := layout.ChatRoomRelative(room.ID)
			config := filepath.Join(store.Disk, base, "server", "config", ServerConfigFile)
			before, err := os.ReadFile(config)
			if err != nil || !bytes.Contains(before, []byte("members = ")) {
				t.Fatalf("legacy roster absent: %v", err)
			}
			mode := ChannelClosed
			uuid := "865b5771-fc77-43f6-8ca6-146aec047692"
			oldChannel := room.ChannelCatalog()[0]
			wrong := ChannelStatus{ID: uuid, Channel: "#other", State: "active", Mode: &mode, Generation: room.Generation}
			if _, err := store.UpgradeInviteAccess(room, []ChannelStatus{wrong}, continuing); err == nil {
				t.Fatal("accepted a different channel as the saved default")
			}
			wrong.Channel = oldChannel.Name
			next, err := store.UpgradeInviteAccess(room, []ChannelStatus{wrong}, continuing)
			if err != nil {
				t.Fatal(err)
			}
			if next.Generation != room.Generation+1 || next.ID != room.ID || next.DiskID != room.DiskID ||
				next.Channels[0].ID != oldChannel.ID || next.Channels[0].AIRCID != uuid ||
				(next.AccessSourceGeneration == room.Generation) != continuing {
				t.Fatalf("lost room or channel identity: %+v", next)
			}
			for _, member := range next.Members {
				if member.PreviousSpaceSeed != (continuing && !member.Revoked) {
					t.Errorf("wrong seed for %s", member.Name)
				}
			}
			if _, err := store.Render(next); err != nil {
				t.Fatal(err)
			}
			after, err := os.ReadFile(config)
			if err != nil || bytes.Contains(after, []byte("members = ")) {
				t.Fatalf("published roster after migration: %v", err)
			}
			if _, err := store.UpgradeInviteAccess(room, []ChannelStatus{wrong}, continuing); err == nil {
				t.Fatal("replayed the access migration")
			}
		})
	}
}

func TestFreshInviteRoomRendersWithoutLegacyMembers(t *testing.T) {
	store, inventory := fixture(t)
	room, err := store.EnsureBackend("", "person", inventory, ServerBackendVM)
	if err != nil {
		t.Fatal(err)
	}
	room, err = store.StartRoomWithInvites(room)
	if err != nil {
		t.Fatal(err)
	}
	room, err = store.EnableRuntime(room.Generation, inventory)
	if err != nil {
		t.Fatal(err)
	}
	render, err := store.buildRender(room)
	if err != nil {
		t.Fatal(err)
	}
	if room.Schema != LiveAccessRoomSchema || room.AccessSourceGeneration != 0 ||
		room.Channels[0].Name != DefaultChannel || strings.Contains(string(render.Server), "members = ") {
		t.Fatalf("fresh room rendered a legacy roster")
	}
}
