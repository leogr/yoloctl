package agentbox

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/safepath"
)

var ErrMigrationPending = errors.New("managed chat migration is pending; resume with space upgrade")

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
	path, err := MigrationRecordPath(room.ID)
	if err != nil {
		return err
	}
	_, err = safepath.ReadFile(s.Disk, path, managedchat.MaxDocument+4096)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return ErrMigrationPending
}
