package layout

import (
	"path/filepath"
)

// BoxDataRoot names the native disk section holding per-box persistent data.
const BoxDataRoot = "box-data"

// BoxDataGuestRoot is the reserved guest parent for individually bound leaves.
const BoxDataGuestRoot = "/var/lib/yoloctl/box-data"

func BoxDataRelative(box string) (string, error) {
	if err := ValidateName("agentbox", box); err != nil {
		return "", err
	}
	return filepath.Join(BoxDataRoot, box), nil
}

func BoxDataLeafRelative(box, folder string) (string, error) {
	root, err := BoxDataRelative(box)
	if err != nil {
		return "", err
	}
	if err := ValidateName("data mount folder", folder); err != nil {
		return "", err
	}
	return filepath.Join(root, folder), nil
}
