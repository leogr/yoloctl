package agentbox

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/safepath"
)

// A move record fences ordinary chat traffic, whatever it records: only the
// host's space upgrade finishes the move.
func TestChatMigrationRecordFencesOrdinaryTraffic(t *testing.T) {
	room := &managedchat.Room{DiskID: managedchat.NewID(), ID: managedchat.NewID(), Server: managedchat.Box{ID: managedchat.NewID()}, Generation: 3}
	store := managedchat.Store{Disk: t.TempDir(), DiskID: room.DiskID}
	if err := CheckChatMigration(store, room); err != nil {
		t.Fatalf("no record fenced traffic: %v", err)
	}
	path, err := MigrationRecordPath(room.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, restoring := range []bool{false, true} {
		raw, err := json.Marshal(map[string]any{
			"disk_id": room.DiskID, "room_id": room.ID, "server_id": room.Server.ID,
			"generation": room.Generation, "restoring": restoring,
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := safepath.WriteFile(store.Disk, path, raw, 0600); err != nil {
			t.Fatal(err)
		}
		if err := CheckChatMigration(store, room); !errors.Is(err, ErrMigrationPending) {
			t.Fatalf("restoring=%v record did not fence traffic: %v", restoring, err)
		}
	}
}
