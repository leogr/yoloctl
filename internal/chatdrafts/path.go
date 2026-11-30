// Package chatdrafts defines the host-local path for remembered chat drafts.
package chatdrafts

import (
	"path/filepath"

	"github.com/leogr/yoloctl/internal/layout"
)

// Path returns the private draft file for a room on this computer.
func Path(room string) (string, error) {
	if err := layout.ValidateIdentity(room); err != nil {
		return "", err
	}
	root, err := layout.ConfigRoot()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "chat", "drafts", room+".json"), nil
}
