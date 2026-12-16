package agentbox

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"

	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/manifestio"
)

// NewIdentity is independent of the box name, account and container incarnation.
// Declaration identities are compared only together with the native disk ID.
func NewIdentity() string {
	var id [16]byte
	_, _ = rand.Read(id[:]) // crypto/rand.Read cannot fail on supported Go versions.
	return hex.EncodeToString(id[:])
}

// preserveIdentity runs under the caller's declaration lock. Existing identities
// cannot be edited away or replaced. A copied box is built from create options,
// which deliberately do not include ID. Import reidentifies declarations before
// publishing a new store, without going through Save. The prior agent lets
// Save release old controller state when ownership changes.
func (c *Config) preserveIdentity(path string) (previousAgent string, err error) {
	raw, err := manifestio.Read(path)
	creating := errors.Is(err, os.ErrNotExist)
	if err == nil {
		old, err := ParseManifest(raw)
		if err != nil {
			return "", err
		}
		previousAgent = old.Agent
		if old.ID != "" {
			if c.ID != "" && c.ID != old.ID {
				return "", errors.New("box declaration identity cannot be changed")
			}
			c.ID = old.ID
		}
	} else if !creating {
		return "", err
	}
	if c.ID == "" && (creating || len(c.Triggers) > 0) {
		c.ID = NewIdentity()
	}
	if c.ID == "" {
		return previousAgent, nil // Ordinary legacy saves must not introduce a new manifest field.
	}
	return previousAgent, layout.ValidateIdentity(c.ID)
}
