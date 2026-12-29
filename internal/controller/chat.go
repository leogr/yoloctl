package controller

import (
	"errors"
	"fmt"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/legacychat"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/strictyaml"
	"github.com/leogr/yoloctl/internal/vmapi"
)

// NativeChatStore is only available after LoadRuntime has verified the native
// disk. It deliberately has no host/bootstrap fallback. Mutations additionally
// require admission/receipts and the native space lock in the worker dispatcher.
func NativeChatStore() (managedchat.Store, error) {
	c := spaceenv.Current()
	if c == nil {
		return managedchat.Store{}, errors.New("managed chat requires the native controller")
	}
	if err := VerifyStoreDirectories(c.DiskMount); err != nil {
		return managedchat.Store{}, err
	}
	return managedchat.Store{Space: c.Space, Disk: c.DiskMount, DiskID: c.DiskID, UID: c.UID, GID: c.GID}, nil
}

// ReidentifyImportedChat changes public declaration identities before publishing
// a new store. Secrets are generated inside the destination VM by Prepare, never
// placed in the host seed, argv or receipts. Existing archive account behavior
// is unchanged. Call only for a fresh disk before saving the recovery seed.
func (b *StoreBundle) ReidentifyImportedChat(diskID, vmBackend string) error {
	if len(b.Chat) == 0 {
		return nil
	}
	room, err := managedchat.Parse(b.Chat)
	if err != nil {
		return err
	}
	next, err := ImportedChatRoom(room, diskID, vmBackend)
	if err != nil {
		return err
	}
	// The restored room runs as a VM service: its old server declaration is
	// not restored. Filter it before box identities change.
	server, err := ArchivedChatServer(room, b.Boxes)
	if err != nil {
		return err
	}
	if server {
		delete(b.Boxes, room.Server.Name)
	}
	for name, raw := range b.Boxes {
		box, err := agentbox.ParseManifest(raw)
		if err != nil {
			return err
		}
		if box.ID != "" {
			box.ID = managedchat.ImportedID(diskID, box.ID)
		}
		b.Boxes[name], err = strictyaml.Marshal(box)
		if err != nil {
			return err
		}
	}
	b.Chat, err = next.Marshal()
	return err
}

// ArchivedChatServer reports whether an archive's declarations hold the
// verified server declaration of its box-backed room. Any other box under the
// reserved name collides with the restored service and is refused.
func ArchivedChatServer(room *managedchat.Room, boxes map[string][]byte) (bool, error) {
	raw, ok := boxes[room.Server.Name]
	if !ok {
		return false, nil
	}
	cfg, err := agentbox.ParseManifest(raw)
	if err != nil {
		return false, err
	}
	if !legacychat.Is(room) || agentbox.ValidateChatServer(cfg, room.Server) != nil {
		return false, fmt.Errorf("box %s uses the name the restored chat service reserves; rename or remove it before importing", room.Server.Name)
	}
	return true, nil
}

// ImportedChatRoom is shared by the host seed and the native payload restore.
// A room from either backend is restored as a VM service on either newly
// provisioned VM. The input archive is never changed.
func ImportedChatRoom(room *managedchat.Room, diskID, vmBackend string) (*managedchat.Room, error) {
	if err := room.Validate(); err != nil {
		return nil, err
	}
	if !vmapi.KnownBackend(vmBackend) {
		return nil, errors.New("chat import requires a selected VM backend")
	}
	source := *room
	source.Backend = ""
	next, err := source.Reidentify(diskID)
	if err != nil {
		return nil, err
	}
	// Schema 1 derives its default channel. Materialize it for the service.
	if next.Schema == 1 {
		next.Channels = next.ChannelCatalog()
		next.Schema = 2
	}
	next.Backend = managedchat.ServerBackendVM
	return next, next.Validate()
}
