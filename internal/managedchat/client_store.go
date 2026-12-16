package managedchat

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"

	"github.com/leogr/yoloctl/internal/layout"
)

const ClientStoreFile = "store"

// MemberClientStore is one private child of the writable client mount. The
// compact component keeps even a 32-byte named client's socket below 100 bytes.
func MemberClientStore(id string) (string, error) {
	if err := layout.ValidateIdentity(id); err != nil {
		return "", err
	}
	raw, _ := hex.DecodeString(id)
	return "." + base64.RawURLEncoding.EncodeToString(raw), nil
}

func (s Store) readClientStore(relative, id string) (string, error) {
	raw, err := privateFile(s.Disk, filepath.Join(relative, ClientStoreFile), 24, s.UID, s.GID)
	if err != nil {
		return "", err
	}
	component, err := MemberClientStore(id)
	if err != nil {
		return "", err
	}
	switch string(raw) {
	case "root\n":
		return ClientDataMount, nil
	case component + "\n":
		return filepath.Join(ClientDataMount, component), nil
	default:
		return "", errors.New("managed chat client store selection does not match the active member")
	}
}

func (s Store) writeClientStore(relative, selection string) error {
	return s.put(filepath.Join(relative, ClientStoreFile), []byte(selection+"\n"), s.UID, s.GID)
}

// participantClientStore reads the active member's selection. During
// allocation only, a verified pre-layout member may retain its old root.
func (s Store) participantClientStore(r *Room, m Member, allowConversion, write bool) (string, error) {
	relative, err := layout.BoxDataLeafRelative(m.Name, MemberDataFolder)
	if err != nil {
		return "", err
	}
	state, err := s.readClientStore(relative, m.ID)
	if err != nil && (!errors.Is(err, os.ErrNotExist) || !allowConversion) {
		return "", err
	}
	if err == nil && state != ClientDataMount {
		return state, nil
	}
	raw, ownerErr := s.memberOwnerFile(m.Name, relative)
	if ownerErr != nil {
		return "", ownerErr
	}
	if !bytes.Equal(raw, memberOwner(r, m)) {
		return "", errors.New("managed chat member requires its own client store selection")
	}
	if err == nil {
		return state, nil
	}
	box := Box{Name: m.Name, ID: m.BoxID}
	claim, claimErr := s.readParticipantLayout(box)
	switch {
	case claimErr == nil && !claim.Preparing:
		return "", err
	case claimErr != nil && !errors.Is(claimErr, os.ErrNotExist):
		return "", claimErr
	}
	if write {
		if err := s.writeClientStore(relative, "root"); err != nil {
			return "", err
		}
	}
	return ClientDataMount, nil
}
