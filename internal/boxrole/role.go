// Package boxrole resolves a box's role folder.
package boxrole

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/leogr/yoloctl/internal/boxskills"
)

const FileName = "ROLE.md"

const BuiltinRoot = boxskills.Skills + "/" + boxskills.TeamName + "/roles"

var builtins = []string{"architect", "coordinator", "dev", "devops", "manager", "researcher"}

func Builtins() []string { return slices.Clone(builtins) }

func Validate(role string) error {
	if role == "" || slices.Contains(builtins, role) {
		return nil
	}
	if !strings.Contains(role, "/") {
		return fmt.Errorf("unknown built-in role %q; choose %s or use an absolute path to a role folder", role, strings.Join(builtins, ", "))
	}
	if !path.IsAbs(role) || path.Clean(role) != role || !utf8.ValidString(role) || strings.ContainsFunc(role, unicode.IsControl) {
		return errors.New("role folder must be a clean absolute path inside the box")
	}
	return nil
}

func Folder(role string) string {
	if role == "" || path.IsAbs(role) {
		return role
	}
	return path.Join(BuiltinRoot, role)
}

// Snapshot decodes old box manifests and keeps their role text recoverable.
type Snapshot struct {
	Source string `json:"source" yaml:"source"`
	Digest string `json:"digest" yaml:"digest"`
	Text   string `json:"markdown" yaml:"markdown"`
}

func (s *Snapshot) Validate() error {
	if s == nil {
		return nil
	}
	if s.Source == "" || !utf8.ValidString(s.Source) || strings.ContainsFunc(s.Source, unicode.IsControl) {
		return errors.New("role source must be a nonempty printable identity")
	}
	if !utf8.ValidString(s.Text) || strings.ContainsRune(s.Text, 0) {
		return errors.New("role must be UTF-8 Markdown without NUL bytes")
	}
	if s.Digest != digest([]byte(s.Text)) {
		return errors.New("role text does not match its digest")
	}
	return nil
}

func digest(text []byte) string {
	sum := sha256.Sum256(text)
	return hex.EncodeToString(sum[:])
}
