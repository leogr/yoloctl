package managedchat

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/leogr/yoloctl/internal/boxdata"
	"github.com/leogr/yoloctl/internal/layout"
)

// ParticipantFolderMoves is comparable so the approved target and a recheck
// must name the same two originals and the same two backup names.
type ParticipantFolderMoves [2]boxdata.FolderMove

func (s Store) PreviewParticipantFolderMoves(box Box, nativeMember, declaredChat bool) (ParticipantFolderMoves, error) {
	var moves ParticipantFolderMoves
	if claim, err := s.readParticipantLayout(box); err == nil {
		if claim.Preparing {
			return moves, s.CheckParticipantFolders(box, nativeMember, declaredChat)
		}
		_, err := s.verifyParticipantFolders(box.Name, claim.ParticipantFolders)
		if errors.Is(err, boxdata.ErrLeafMode) {
			return moves, nil
		}
		return moves, err
	} else if !errors.Is(err, os.ErrNotExist) {
		return moves, err
	}
	for i, folder := range []string{MemberDataFolder, ClientDataFolder} {
		if declaredChat || nativeMember && folder == MemberDataFolder {
			continue
		}
		if folder == MemberDataFolder {
			rel, err := layout.BoxDataLeafRelative(box.Name, folder)
			if err != nil {
				return moves, err
			}
			_, err = privateFile(s.Disk, filepath.Join(rel, memberOwnerFile), 4096, os.Geteuid(), os.Getegid())
			if err == nil {
				return moves, errors.New("unselected chat folder has a managed owner")
			}
			if !errors.Is(err, os.ErrNotExist) {
				return moves, err
			}
		}
		move, err := s.boxData().PreviewFolderMove(box.Name, folder)
		if err != nil {
			return moves, err
		}
		moves[i] = move
	}
	return moves, nil
}

func (s Store) CheckParticipantFolderMoves(box string, moves ParticipantFolderMoves) error {
	for i, move := range moves {
		if move == (boxdata.FolderMove{}) {
			continue
		}
		folder := [2]string{MemberDataFolder, ClientDataFolder}[i]
		if move.Folder != folder {
			return errors.New("approved preservation refers to a different chat folder")
		}
		if _, err := s.boxData().CheckFolderMove(box, move); err != nil {
			return fmt.Errorf("check %s for preservation: %w", folder, err)
		}
	}
	return nil
}

// PreserveParticipantFolders runs only after the caller has retired the exact
// old container or proved absence. Check both reviewed moves before either.
func (s Store) PreserveParticipantFolders(box string, moves ParticipantFolderMoves) error {
	if err := s.CheckParticipantFolderMoves(box, moves); err != nil {
		return err
	}
	for _, move := range moves {
		if move == (boxdata.FolderMove{}) {
			continue
		}
		if err := s.boxData().PreserveFolder(box, move); err != nil {
			return err
		}
	}
	return nil
}

// LegacyFolderMovesStarted reports whether an approved sibling already
// exists. Its presence does not prove ownership; the exact resume check
// still verifies both identities before accepting it.
func (s Store) LegacyFolderMovesStarted(box string, moves ParticipantFolderMoves) (bool, error) {
	for _, move := range moves {
		if move.Inode == 0 {
			continue
		}
		if _, err := s.boxData().LeafIdentity(box, move.Saved); err == nil {
			return true, nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return false, err
		}
	}
	return false, nil
}

// VerifyLegacyFolderMoves checks the two approved destinations before retirement.
// The credential move can have completed already with the same member's inode.
func (s Store) VerifyLegacyFolderMoves(room *Room, member Member, moves ParticipantFolderMoves) error {
	if err := s.CheckParticipantFolderMoves(member.Name, moves); err != nil {
		return err
	}
	native, err := s.UsesBoxData(room, member)
	if err != nil || native {
		return err
	}
	for i, folder := range []string{MemberDataFolder, ClientDataFolder} {
		inode, err := s.boxData().LeafIdentity(member.Name, folder)
		if errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return err
		}
		if inode == moves[i].Inode {
			continue
		}
		return fmt.Errorf("unapproved %s folder appeared before chat data migration", folder)
	}
	return nil
}
