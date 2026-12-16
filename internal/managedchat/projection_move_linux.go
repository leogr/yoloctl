package managedchat

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/leogr/yoloctl/internal/atomicfile"
	"github.com/leogr/yoloctl/internal/safepath"
	"golang.org/x/sys/unix"
)

// MoveLegacyProjection moves an active member only after the caller has
// retired its exact old runtime or proved authoritative runtime absence under
// the native lifecycle guard. Its token and other files stay in the same inode.
func (s Store) MoveLegacyProjection(r *Room, m Member) error {
	if err := s.Verify(r); err != nil {
		return err
	}
	current, err := s.Load()
	if err != nil {
		return err
	}
	found, err := current.RevokeTarget(m.ID)
	if err != nil || current.ID != r.ID || current.Generation != r.Generation || found != m || found.Revoked || m.BoxID == "" {
		return errors.New("managed chat membership changed before moving its projection")
	}
	source, dest, err := s.legacyProjectionMovePaths(current, m)
	if err != nil {
		return err
	}
	box := Box{Name: m.Name, ID: m.BoxID}
	if source == dest {
		return s.finishLegacyProjectionMove(current, m, box)
	}
	if _, err := s.boxData().LeafIdentity(m.Name, ClientDataFolder); err == nil {
		return errors.New("the existing AIRC folder must be preserved before moving the legacy projection")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	to := filepath.Join(s.Disk, dest)
	from := filepath.Join(s.Disk, source)
	marker := filepath.Join(source, memberOwnerFile)
	want := memberOwner(r, m)
	raw, err := privateFile(s.Disk, marker, 4096, os.Geteuid(), os.Getegid())
	if errors.Is(err, os.ErrNotExist) {
		if err := s.put(marker, want, os.Geteuid(), os.Getegid()); err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else if !bytes.Equal(raw, want) {
		return fmt.Errorf("legacy chat projection has another ownership marker at %s; revoke member %s and enroll the box again", from, m.ID)
	}
	oldParent := filepath.Dir(source)
	newParent := filepath.Dir(dest)
	if err := safepath.VerifyPrivateDirectory(s.Disk, oldParent, os.Geteuid(), os.Getegid()); err != nil {
		return err
	}
	if err := safepath.PrivateDirectory(s.Disk, newParent, os.Geteuid(), os.Getegid()); err != nil {
		return err
	}
	oldFD, err := unix.Open(filepath.Dir(from), unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(oldFD) }()
	newFD, err := unix.Open(filepath.Dir(to), unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(newFD) }()
	if err := unix.Renameat2(oldFD, filepath.Base(from), newFD, filepath.Base(to), unix.RENAME_NOREPLACE); err != nil {
		return err
	}
	if err := errors.Join(unix.Fsync(oldFD), unix.Fsync(newFD)); err != nil {
		return &atomicfile.CommitError{Err: err}
	}
	if err := s.verifyMember(current, m); err != nil {
		return err
	}
	return s.finishLegacyProjectionMove(current, m, box)
}

func (s Store) finishLegacyProjectionMove(r *Room, m Member, box Box) error {
	if _, err := s.participantClientStore(r, m, true, true); err != nil {
		return &MemberStorageError{Member: m, Space: s.Space, Err: err}
	}
	if _, err := s.PrepareParticipantFolders(box, true, false); err != nil {
		return err
	}
	leaf, err := s.memberRelative(r, m)
	if err != nil {
		return err
	}
	return s.put(filepath.Join(leaf, ClientUploadRoute), s.clientUploadRoute(r), s.UID, s.GID)
}
