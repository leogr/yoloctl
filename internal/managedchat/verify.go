package managedchat

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/safepath"
)

// Verify never creates missing storage or credentials. Once preparation has
// committed, losing a leaf is an explicit recovery error, not a new identity.
func (s Store) Verify(r *Room) error {
	if err := s.verifyRoom(r); err != nil {
		return err
	}
	for _, m := range append([]Member{r.Human}, r.Members...) {
		if m.Revoked {
			continue
		}
		if err := s.verifyMember(r, m); err != nil {
			if m.ID == r.Human.ID {
				return err
			}
			return &MemberStorageError{Member: m, Space: s.Space, Err: err}
		}
	}
	return nil
}

// VerifyRetainedRoom establishes the room source before reviewing participant
// destinations on the VM being retained.
func (s Store) VerifyRetainedRoom(r *Room) error {
	if err := s.verifyRoom(r); err != nil {
		return err
	}
	return s.verifyMember(r, r.Human)
}

// VerifyRetainedParticipant establishes the exact participant source. The
// native destination is owned only when it has a valid member marker.
func (s Store) VerifyRetainedParticipant(r *Room, m Member) (bool, error) {
	relative, err := s.memberRelative(r, m)
	if err == nil {
		err = s.verifyMemberAt(relative)
	}
	if err != nil {
		return false, &MemberStorageError{Member: m, Space: s.Space, Err: err}
	}
	native, err := layout.BoxDataLeafRelative(m.Name, MemberDataFolder)
	return relative == native, err
}

// verifyRoom is the immutable storage proof. Exact-ID repair uses it before
// saving a revoke and verifies the remaining credentials before publication.
func (s Store) verifyRoom(r *Room) error {
	if err := s.validate(); err != nil {
		return err
	}
	if err := r.Validate(); err != nil {
		return err
	}
	if r.DiskID != s.DiskID {
		return errors.New("managed chat disk identity mismatch")
	}
	base, _ := layout.ChatRoomRelative(r.ID)
	for _, rel := range []string{layout.ChatState, base, filepath.Join(base, "members"), filepath.Join(base, "server")} {
		if err := safepath.VerifyPrivateDirectory(s.Disk, rel, os.Geteuid(), os.Getegid()); err != nil {
			return err
		}
	}
	raw, err := privateFile(s.Disk, filepath.Join(base, "owner.json"), 4096, os.Geteuid(), os.Getegid())
	if err != nil {
		return err
	}
	want, _ := json.Marshal(struct{ Room, Disk string }{r.ID, r.DiskID})
	if string(raw) != string(want) {
		return errors.New("managed chat native ownership marker mismatch")
	}
	for _, name := range []string{"config", "data"} {
		if err := safepath.VerifyPrivateDirectory(s.Disk, filepath.Join(base, "server", name), s.UID, s.GID); err != nil {
			return err
		}
	}
	return nil
}

func (s Store) verifyMember(r *Room, m Member) error {
	rel, err := s.memberRelative(r, m)
	if err != nil {
		return err
	}
	return s.verifyMemberAt(rel)
}

func (s Store) verifyMemberAt(rel string) error {
	if err := safepath.VerifyPrivateDirectory(s.Disk, rel, s.UID, s.GID); err != nil {
		return err
	}
	raw, err := privateFile(s.Disk, filepath.Join(rel, "token"), 128, s.UID, s.GID)
	if err != nil {
		return err
	}
	if decoded, err := hex.DecodeString(string(raw)); err != nil || len(decoded) != 32 {
		return errors.New("invalid managed chat credential file")
	}
	return nil
}

type MemberStorageError struct {
	Member Member
	Space  string
	Err    error
}

func (e *MemberStorageError) Error() string {
	space := e.Space
	if space == "" {
		space = "SPACE"
	}
	return fmt.Sprintf("chat member %s (%s) cannot be verified (%v); run yoloctl chat revoke %s --space %s, then enroll the box again if needed", e.Member.Name, e.Member.ID, e.Err, e.Member.ID, space)
}

func (e *MemberStorageError) Unwrap() error { return e.Err }
