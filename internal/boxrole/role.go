// Package boxrole describes frozen instructions for one box or channel member.
package boxrole

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

const FileName = "role.md"

// Snapshot carries the exact selected Markdown and its catalog provenance.
// It contains no capability, membership or launch settings.
type Snapshot struct {
	Source string `json:"source" yaml:"source"`
	Digest string `json:"digest" yaml:"digest"`
	Text   string `json:"markdown" yaml:"markdown"`
}

func New(source string, text []byte) (*Snapshot, error) {
	snapshot := &Snapshot{Source: source, Digest: digest(text), Text: string(text)}
	if err := snapshot.Validate(); err != nil {
		return nil, err
	}
	return snapshot, nil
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
