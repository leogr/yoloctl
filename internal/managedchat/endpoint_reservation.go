package managedchat

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/safepath"
)

// EndpointRoom selects the identity for the public sockets. The native space
// lock covers the first admitted allocation and the first room publication.
// Inspections pass reserve=false and an empty ID means that neither exists.
func (s Store) EndpointRoom(reserve bool) (string, error) {
	room, err := s.Load()
	if err == nil {
		return room.ID, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if _, err := os.Lstat(filepath.Join(s.Disk, layout.ChatState)); !errors.Is(err, os.ErrNotExist) {
		if err != nil {
			return "", err
		}
		return "", errors.New("native chat state exists without an ownership declaration; recovery required")
	}
	id, err := s.readEndpointReservation()
	if err != nil || id != "" || !reserve {
		return id, err
	}
	id = NewID()
	raw := []byte(s.DiskID + "\n" + id + "\n")
	if err := s.put(layout.ChatEndpointReservation, raw, os.Geteuid(), os.Getegid()); err != nil {
		return "", err
	}
	return id, nil
}

func (s Store) readEndpointReservation() (string, error) {
	// Two canonical 32-byte identities, each terminated by a newline.
	raw, err := privateFile(s.Disk, layout.ChatEndpointReservation, 66, os.Geteuid(), os.Getegid())
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	disk, room, ok := strings.Cut(string(raw), "\n")
	id, newline := strings.CutSuffix(room, "\n")
	if !ok || !newline || disk != s.DiskID || layout.ValidateIdentity(id) != nil {
		return "", errors.New("managed chat endpoint reservation does not match this native disk")
	}
	return id, nil
}

// PreparePublicEndpoint prepares only the leaf that a personal box binds.
// In particular, it does not prepare the server's control directory.
func PreparePublicEndpoint(root, room string, uid, gid int) error {
	return prepareEndpoint(root, "chat", room, uid, gid)
}

func prepareEndpoint(root, parent, room string, uid, gid int) error {
	if err := layout.ValidateIdentity(room); err != nil {
		return err
	}
	if err := safepath.PrivateDirectory(root, parent, os.Geteuid(), os.Getegid()); err != nil {
		return err
	}
	return safepath.PrivateDirectory(root, filepath.Join(parent, room), uid, gid)
}
