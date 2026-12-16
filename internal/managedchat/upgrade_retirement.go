package managedchat

import (
	"encoding/json"
	"errors"
	"os"

	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/safepath"
)

// UpgradeRetirement records the exact runtime an approved chat data migration
// retired. It lives in the controller's private VM run directory, so an
// independent VM recreation cannot carry over permission to start a box.
type UpgradeRetirement struct {
	DiskID, RoomID, MemberID, BoxID string
	Run                             container.Run
	Running                         bool
	ChatFolders                     ParticipantFolderMoves
}

type UpgradeRetirements struct {
	Dir string
}

func retirementFile(boxID string) (string, error) {
	if err := layout.ValidateIdentity(boxID); err != nil {
		return "", err
	}
	return "chat-data-retired-" + boxID + ".json", nil
}

func (s UpgradeRetirements) Read(boxID string) *UpgradeRetirement {
	file, err := retirementFile(boxID)
	if err != nil {
		return nil
	}
	raw, err := safepath.ReadFile(s.Dir, file, MaxDocument)
	if err != nil {
		return nil
	}
	var record UpgradeRetirement
	if json.Unmarshal(raw, &record) != nil || record.BoxID != boxID || container.ValidateContainerID(record.Run.ID) != nil {
		return nil
	}
	return &record
}

func (s UpgradeRetirements) Record(record UpgradeRetirement) error {
	file, err := retirementFile(record.BoxID)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(record)
	if err != nil {
		return err
	}
	return safepath.WriteFile(s.Dir, file, raw, 0600)
}

func (s UpgradeRetirements) Forget(boxID string) error {
	file, err := retirementFile(boxID)
	if err != nil {
		return err
	}
	err = safepath.RemoveFile(s.Dir, file)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
