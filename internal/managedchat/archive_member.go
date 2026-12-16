package managedchat

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/safepath"
)

const legacyRoleProjectionFile = "channel-roles.json"

// GeneratedMemberFile reports which directly provisioned files an independent
// import replaces. Additional files and directories remain box data.
func GeneratedMemberFile(name string) bool {
	switch name {
	case memberOwnerFile, "token", ClientConfigFile, ClientStoreFile, ClientUploadRoute, "identity.json", legacyRoleProjectionFile:
		return true
	}
	return false
}

// StripImportedProjection authenticates the archived owner against the room
// and removes generated files from a private extraction staging leaf.
func StripImportedProjection(dir string, room *Room, member Member) (bool, error) {
	raw, err := safepath.ReadFile(dir, memberOwnerFile, 4096)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !memberOwnerMatches(raw, room, member) {
		return false, errors.New("archived chat projection does not match the box membership")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return false, err
	}
	defer func() { _ = root.Close() }()
	for _, name := range []string{memberOwnerFile, "token", ClientConfigFile, ClientStoreFile, ClientUploadRoute, "identity.json", legacyRoleProjectionFile} {
		if err := root.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
			return false, fmt.Errorf("remove archived generated chat file %s: %w", name, err)
		}
	}
	return true, nil
}

func (s Store) PrepareImportedProjection(room *Room, source Member) error {
	member, err := room.RevokeTarget(ImportedID(s.DiskID, source.ID))
	if err != nil {
		return err
	}
	if member.Revoked || member.Name != source.Name || member.BoxID != ImportedID(s.DiskID, source.BoxID) {
		return errors.New("restored chat membership differs from the archived projection")
	}
	if err := s.boxData().Verify(member.Name, []string{MemberDataFolder}); err != nil {
		return err
	}
	rel, err := layout.BoxDataLeafRelative(member.Name, MemberDataFolder)
	if err != nil {
		return err
	}
	marker := filepath.Join(rel, memberOwnerFile)
	raw, err := privateFile(s.Disk, marker, 4096, os.Geteuid(), os.Getegid())
	want := encodeMemberOwner(room, member, true)
	if errors.Is(err, os.ErrNotExist) {
		if err := s.put(marker, want, os.Geteuid(), os.Getegid()); err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else if !memberOwnerMatches(raw, room, member) {
		return errors.New("restore destination has another chat member owner")
	}
	if err := s.prepareMemberToken(rel); err != nil {
		return err
	}
	selection, err := MemberClientStore(member.ID)
	if err != nil {
		return err
	}
	if err := s.writeClientStore(rel, selection); err != nil {
		return err
	}
	if err := s.boxData().Ensure(member.Name, []string{ClientDataFolder}); err != nil {
		return err
	}
	box := Box{Name: member.Name, ID: member.BoxID}
	if _, err := s.ReadParticipantFolders(box); err == nil || !errors.Is(err, os.ErrNotExist) {
		return err
	}
	_, err = s.recordParticipantFolders(box)
	return err
}

// RemoveLegacyRoleProjections cleans up authoring data from older controllers.
// Active member ownership and the disk are verified before unlinking the exact
// generated file. Other files in the projection remain untouched.
func (s Store) RemoveLegacyRoleProjections(room *Room) error {
	if room == nil || !room.Prepared || room.DiskID != s.DiskID {
		return nil
	}
	var failures []error
	for _, member := range room.Members {
		if member.Revoked {
			continue
		}
		rel, err := s.memberRelative(room, member)
		if err == nil {
			name := filepath.Join(rel, legacyRoleProjectionFile)
			_, err = privateFile(s.Disk, name, MaxDocument, s.UID, s.GID)
			if err == nil {
				err = s.verifyMember(room, member)
				if err == nil {
					err = safepath.RemoveFile(s.Disk, name)
				}
			}
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			failures = append(failures, fmt.Errorf("member %s: %w", member.Name, err))
		}
	}
	return errors.Join(failures...)
}
