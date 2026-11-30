package agentbox

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/safepath"
)

func TestChatMigrationRestorePermissionIsLocalToOwner(t *testing.T) {
	room := &managedchat.Room{DiskID: managedchat.NewID(), ID: managedchat.NewID(), Server: managedchat.Box{ID: managedchat.NewID()}, Generation: 3}
	store := managedchat.Store{Disk: t.TempDir(), DiskID: room.DiskID}
	path, err := MigrationRecordPath(room.ID)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(map[string]any{
		"disk_id": room.DiskID, "room_id": room.ID, "server_id": room.Server.ID,
		"generation": room.Generation, "restoring": true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := safepath.WriteFile(store.Disk, path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	checkDenied := func(room *managedchat.Room) {
		t.Helper()
		if err := checkChatMigration(store, room, true); !errors.Is(err, ErrMigrationPending) {
			t.Fatalf("restoring flag alone authorized a legacy server launch: %v", err)
		}
	}
	checkDenied(room)
	if err := WithChatMigrationRestore(room, func() error {
		if err := checkChatMigration(store, room, true); err != nil {
			return err
		}
		other := *room
		other.Server.ID = managedchat.NewID()
		checkDenied(&other)
		if err := CheckChatMigration(store, room); !errors.Is(err, ErrMigrationPending) {
			t.Fatalf("ordinary chat operations bypassed the restoring fence: %v", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	checkDenied(room)
}
