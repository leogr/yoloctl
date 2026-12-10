package managedchat

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/leogr/yoloctl/internal/boxdata"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/pelletier/go-toml/v2"
)

const (
	MemberDataFolder = "chat-member"
	ClientDataFolder = "airc"
	MemberDataMount  = layout.BoxDataGuestRoot + "/" + MemberDataFolder
	ClientDataMount  = layout.BoxDataGuestRoot + "/" + ClientDataFolder
	memberOwnerFile  = "owner.json"
)

func memberOwner(r *Room, m Member) []byte {
	raw, _ := json.Marshal(struct{ Room, Disk, Member, Box string }{r.ID, r.DiskID, m.ID, m.BoxID})
	return raw
}

func (s Store) boxData() boxdata.Storage {
	return boxdata.Storage{Disk: s.Disk, UID: s.UID, GID: s.GID}
}

// UsesBoxData reports the active membership's verified storage selection.
func (s Store) UsesBoxData(r *Room, m Member) (bool, error) {
	rel, err := s.memberRelative(r, m)
	return strings.HasPrefix(rel, layout.BoxDataRoot+"/"), err
}

func (s Store) memberRelative(r *Room, m Member) (string, error) {
	legacy, err := layout.ChatMemberRelative(r.ID, m.ID)
	if err != nil || m.ID == r.Human.ID {
		return legacy, err
	}
	native, err := layout.BoxDataLeafRelative(m.Name, MemberDataFolder)
	if err != nil {
		return "", err
	}
	raw, err := s.memberOwnerFile(m.Name, native)
	if errors.Is(err, os.ErrNotExist) {
		return legacy, nil
	}
	if err != nil {
		return "", err
	}
	legacyErr := safepath.VerifyPrivateDirectory(s.Disk, legacy, s.UID, s.GID)
	if !errors.Is(legacyErr, os.ErrNotExist) || !bytes.Equal(raw, memberOwner(r, m)) {
		return "", fmt.Errorf("chat projection ownership differs between %s and %s", filepath.Join(s.Disk, legacy), filepath.Join(s.Disk, native))
	}
	return native, nil
}

func (s Store) memberOwnerFile(box, rel string) ([]byte, error) {
	if err := s.boxData().Verify(box, []string{MemberDataFolder}); err != nil {
		return nil, err
	}
	return privateFile(s.Disk, filepath.Join(rel, memberOwnerFile), 4096, os.Geteuid(), os.Getegid())
}

func (s Store) prepareNewMember(r *Room, m Member) error {
	rel, err := layout.BoxDataLeafRelative(m.Name, MemberDataFolder)
	if err != nil {
		return err
	}
	if err := s.boxData().Reset(m.Name, []string{MemberDataFolder, ClientDataFolder}); err != nil {
		return err
	}
	if err := s.put(filepath.Join(rel, memberOwnerFile), memberOwner(r, m), os.Geteuid(), os.Getegid()); err != nil {
		return err
	}
	if err := s.prepareMemberToken(rel); err != nil {
		return err
	}
	account, err := AuthAccount(m.ID)
	if err != nil {
		return err
	}
	nicks, err := RoomNicknames(r)
	if err != nil {
		return err
	}
	raw, err := toml.Marshal(clientDocument{Unix: EndpointMount + "/irc.sock", ArtifactUnix: EndpointMount + "/artifacts.sock", Account: account, Nick: nicks[m.ID], TokenFile: "token", Channels: []string{r.Channel}})
	if err != nil {
		return err
	}
	return s.put(filepath.Join(rel, ClientConfigFile), raw, s.UID, s.GID)
}

// ClearRevokedProjections runs after verified live publication. A stale
// ledger row cannot clear a later member's files even if the box name matches.
func (s Store) ClearRevokedProjections(r *Room) error {
	current, err := s.Load()
	if err != nil {
		return err
	}
	if current.ID != r.ID || current.Generation != r.Generation {
		return errors.New("managed chat generation changed before revoked projection cleanup")
	}
	for _, m := range current.Members {
		if !m.Revoked {
			continue
		}
		if err := s.clearRevokedProjection(current, m); err != nil {
			return err
		}
	}
	return nil
}

func (s Store) clearRevokedProjection(r *Room, m Member) error {
	legacy, err := layout.ChatMemberRelative(r.ID, m.ID)
	if err != nil {
		return err
	}
	if err := s.clearLegacyMember(legacy, false); err != nil {
		return err
	}
	native, err := layout.BoxDataLeafRelative(m.Name, MemberDataFolder)
	if err != nil {
		return err
	}
	raw, err := s.memberOwnerFile(m.Name, native)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !bytes.Equal(raw, memberOwner(r, m)) {
		return nil
	}
	return s.boxData().Clear(m.Name, MemberDataFolder, memberOwnerFile)
}

// RemoveLegacyBoxMember applies only to the pre-existing ledger identity
// of the exact box being destroyed. Caller holds the native lifecycle guard.
func (s Store) RemoveLegacyBoxMember(r *Room, m Member) error {
	if m.BoxID == "" || m.ID == r.Human.ID {
		return errors.New("a legacy box projection requires a box member")
	}
	if err := s.verifyRoom(r); err != nil {
		return err
	}
	legacy, err := layout.ChatMemberRelative(r.ID, m.ID)
	if err != nil {
		return err
	}
	return s.clearLegacyMember(legacy, true)
}

func (s Store) clearLegacyMember(rel string, remove bool) error {
	err := safepath.VerifyPrivateDirectory(s.Disk, rel, s.UID, s.GID)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(s.Disk)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	if remove {
		return root.RemoveAll(rel)
	}
	leaf, err := root.OpenRoot(rel)
	if err != nil {
		return err
	}
	defer func() { _ = leaf.Close() }()
	return boxdata.ClearDirectory(leaf, "")
}
