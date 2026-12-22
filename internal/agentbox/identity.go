package agentbox

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"reflect"

	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/manifestio"
	"gopkg.in/yaml.v3"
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
// publishing a new store, without going through Save. Return the parsed prior
// declaration for identity assignment and release of old controller state.
func (c *Config) preserveIdentity(path string) (*Config, error) {
	raw, err := manifestio.Read(path)
	creating := errors.Is(err, os.ErrNotExist)
	var old *Config
	if err == nil {
		old, err = ParseManifest(raw)
		if err != nil {
			return nil, err
		}
		if old.ID != "" {
			if c.ID != "" && c.ID != old.ID {
				return nil, errors.New("box declaration identity cannot be changed")
			}
			c.ID = old.ID
		}
	} else if !creating {
		return nil, err
	}
	if c.ID == "" && (creating || len(c.Triggers) > 0 && !reflect.DeepEqual(old.Triggers, c.Triggers)) {
		c.ID = NewIdentity()
	}
	if c.ID == "" {
		return old, nil // Ordinary legacy saves must not introduce a new manifest field.
	}
	return old, layout.ValidateIdentity(c.ID)
}

// UpgradeIdentity is the subset of a saved declaration that corrective host
// edits and explicit upgrade must preserve even if other fields cannot decode.
var errConflictingUpgradeIdentity = errors.New("conflicting declaration identities")

type UpgradeIdentity struct {
	Space, Name, ID, Agent string
}

// ReadUpgradeIdentity allows repair of one identifiable document. A merge
// may supply ordinary settings but never establish a declaration identity.
func ReadUpgradeIdentity(raw []byte, space, name string) (UpgradeIdentity, error) {
	node, err := singleUpgradeDocument(raw)
	if err != nil {
		return UpgradeIdentity{}, err
	}
	fields := map[string]*string{}
	var identity UpgradeIdentity
	fields["space"], fields["name"], fields["id"], fields["agent"] = &identity.Space, &identity.Name, &identity.ID, &identity.Agent
	seen := map[string]bool{}
	for i := 0; i < len(node.Content); i += 2 {
		key, value := node.Content[i], node.Content[i+1]
		if key.ShortTag() == "!!merge" {
			if err := checkUpgradeIdentityMerge(value, fields, map[*yaml.Node]bool{}); err != nil {
				return UpgradeIdentity{}, err
			}
			continue
		}
		target, ok := fields[key.Value]
		if !ok || key.Kind != yaml.ScalarNode || key.ShortTag() != "!!str" {
			continue
		}
		if seen[key.Value] {
			return UpgradeIdentity{}, fmt.Errorf("%w: duplicate %s", errConflictingUpgradeIdentity, key.Value)
		}
		seen[key.Value] = true
		if value.Kind != yaml.ScalarNode || value.ShortTag() != "!!str" {
			return UpgradeIdentity{}, fmt.Errorf("declaration identity %s must be a literal string", key.Value)
		}
		*target = value.Value
	}
	if identity.Space != space || identity.Name != name {
		return UpgradeIdentity{}, fmt.Errorf("box manifest identity does not match %s/%s", space, name)
	}
	if identity.ID != "" {
		if err := layout.ValidateIdentity(identity.ID); err != nil {
			return UpgradeIdentity{}, err
		}
	}
	return identity, nil
}

func checkUpgradeIdentityMerge(n *yaml.Node, fields map[string]*string, seen map[*yaml.Node]bool) error {
	if n == nil || seen[n] {
		return fmt.Errorf("%w: ambiguous merge", errConflictingUpgradeIdentity)
	}
	seen[n] = true
	defer delete(seen, n)
	switch n.Kind {
	case yaml.AliasNode:
		return checkUpgradeIdentityMerge(n.Alias, fields, seen)
	case yaml.SequenceNode:
		for _, child := range n.Content {
			if err := checkUpgradeIdentityMerge(child, fields, seen); err != nil {
				return err
			}
		}
	case yaml.MappingNode:
		for i := 0; i < len(n.Content); i += 2 {
			k, v := n.Content[i], n.Content[i+1]
			if k.ShortTag() == "!!merge" {
				if err := checkUpgradeIdentityMerge(v, fields, seen); err != nil {
					return err
				}
			} else if _, ok := fields[k.Value]; ok && k.ShortTag() == "!!str" {
				return fmt.Errorf("%w: ambiguous merge", errConflictingUpgradeIdentity)
			}
		}
	default:
		return fmt.Errorf("%w: ambiguous merge", errConflictingUpgradeIdentity)
	}
	return nil
}

// UpgradeManifestIdentity uses the strict manifest's normal identity semantics
// when it can be read, and the corrective identity proof for an incompatible
// original.
func UpgradeManifestIdentity(raw []byte, space, name string) (UpgradeIdentity, error) {
	cfg, err := ParseUpgradeManifest(raw)
	if err != nil {
		return ReadUpgradeIdentity(raw, space, name)
	}
	if cfg.Space != space || cfg.Name != name {
		return UpgradeIdentity{}, fmt.Errorf("box manifest identity does not match %s/%s", space, name)
	}
	if cfg.ID != "" {
		if err := layout.ValidateIdentity(cfg.ID); err != nil {
			return UpgradeIdentity{}, err
		}
	}
	return UpgradeIdentity{Space: cfg.Space, Name: cfg.Name, ID: cfg.ID, Agent: cfg.Agent}, nil
}

// UpgradeIdentityRepair names the only remedy when the stored declaration
// cannot establish one original identity.
type UpgradeIdentityFailure struct {
	message string
	Cause   error
}

func (e *UpgradeIdentityFailure) Error() string { return e.message }
func (e *UpgradeIdentityFailure) Unwrap() error { return e.Cause }

func UpgradeIdentityRepair(space, name, path string, cause error) error {
	message := fmt.Sprintf("Box %s has an unreadable declaration identity in %s (%v). Restore its original declaration and matching data from a known-good backup of this space before running yoloctl space upgrade %s.", name, path, cause, space)
	if errors.Is(cause, errConflictingUpgradeIdentity) {
		message = fmt.Sprintf("Box %s has conflicting declaration identities in %s. Restore its original declaration and matching data from a known-good backup of this space before running yoloctl space upgrade %s.", name, path, space)
	}
	return &UpgradeIdentityFailure{message: message, Cause: cause}
}
