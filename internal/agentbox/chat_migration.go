package agentbox

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"

	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/safepath"
)

var ErrMigrationPending = errors.New("managed chat migration is pending; resume with space upgrade")

type chatMigrationRestoreBinding struct {
	disk, room, server string
	generation         uint64
}

// The native controller starts a separate worker process for each operation.
// This permission lives only in the worker restoring the exact old server.
var chatMigrationRestore atomic.Pointer[chatMigrationRestoreBinding]

func WithChatMigrationRestore(room *managedchat.Room, restore func() error) error {
	binding := &chatMigrationRestoreBinding{room.DiskID, room.ID, room.Server.ID, room.Generation}
	if !chatMigrationRestore.CompareAndSwap(nil, binding) {
		return errors.New("chat migration restore is already running in this worker")
	}
	defer chatMigrationRestore.Store(nil)
	return restore()
}

func MigrationRecordPath(roomID string) (string, error) {
	base, err := layout.ChatRoomRelative(roomID)
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "upgrade-migration.json"), nil
}

// CheckChatMigration fences normal controller traffic while the upgrade owns the
// backend switch. The VM supervisor reads the provisional manifest directly.
func CheckChatMigration(s managedchat.Store, room *managedchat.Room) error {
	return checkChatMigration(s, room, false)
}

func checkChatMigration(s managedchat.Store, room *managedchat.Room, allowRestore bool) error {
	path, err := MigrationRecordPath(room.ID)
	if err != nil {
		return err
	}
	raw, err := safepath.ReadFile(s.Disk, path, managedchat.MaxDocument+4096)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if binding := chatMigrationRestore.Load(); allowRestore && binding != nil && room.Backend == "" &&
		*binding == (chatMigrationRestoreBinding{s.DiskID, room.ID, room.Server.ID, room.Generation}) {
		var state struct {
			DiskID        string `json:"disk_id"`
			RoomID        string `json:"room_id"`
			ServerID      string `json:"server_id"`
			Generation    uint64 `json:"generation"`
			Restoring     bool   `json:"restoring"`
			ServiceMayRun bool   `json:"service_may_run"`
		}
		if err := json.Unmarshal(raw, &state); err != nil {
			return err
		}
		if state.Restoring && !state.ServiceMayRun && state.DiskID == s.DiskID &&
			state.RoomID == room.ID && state.ServerID == room.Server.ID && state.Generation == room.Generation {
			return nil
		}
	}
	return ErrMigrationPending
}
