package spacearchive

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/pelletier/go-toml/v2"
)

const chatImportFile = "chat-import.json"

type chatImportCommand func(context.Context, *managedchat.Room, []byte) ([]byte, error)

// chatImport is private restore state outside the archived data tree. The
// aircd mapping contains only its room UUIDs and the canonical account pairs.
type chatImport struct {
	PayloadSHA256   string   `json:"payload_sha256"`
	SourceDisk      string   `json:"source_disk"`
	DestinationDisk string   `json:"destination_disk"`
	SourceRoom      string   `json:"source_room"`
	DestinationRoom string   `json:"destination_room"`
	HasDatabase     bool     `json:"has_database"`
	Finished        bool     `json:"finished,omitempty"`
	InviteAgain     bool     `json:"invite_again,omitempty"`
	SourceHuman     string   `json:"source_human,omitempty"`
	SourceMembers   []string `json:"source_members,omitempty"`
}

func saveChatImport(meta, sum string, source, destination *managedchat.Room, hasDatabase bool) error {
	pending := chatImport{
		PayloadSHA256: sum,
		SourceDisk:    source.DiskID, DestinationDisk: destination.DiskID,
		SourceRoom: source.ID, DestinationRoom: destination.ID,
		SourceHuman: source.Human.ID, HasDatabase: hasDatabase,
	}
	if len(source.Members) != len(destination.Members) {
		return errors.New("chat import ledgers have different membership counts")
	}
	for i, old := range source.Members {
		next := destination.Members[i]
		if next.ID != managedchat.ImportedID(destination.DiskID, old.ID) || old.Revoked != next.Revoked {
			return errors.New("chat import account identity differs from its verified destination")
		}
		if !old.Revoked {
			pending.SourceMembers = append(pending.SourceMembers, old.ID)
		}
	}
	if err := pending.validate(sum, destination); err != nil {
		return err
	}
	if _, err := pending.accountMap(destination); err != nil {
		return err
	}
	raw, err := json.Marshal(pending)
	if err != nil {
		return err
	}
	old, err := readChatImport(meta)
	if !errors.Is(err, os.ErrNotExist) {
		if err != nil {
			return err
		}
		if !bytes.Equal(raw, old) {
			return errors.New("pending chat import differs from the verified archive")
		}
		return nil
	}
	return safepath.WriteFile(meta, chatImportFile, raw, 0600)
}

func readChatImport(meta string) ([]byte, error) {
	raw, info, err := safepath.ReadFileInfo(meta, chatImportFile, managedchat.MaxDocument)
	if err != nil {
		return nil, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || info.Mode().Perm() != 0600 || stat.Uid != uint32(os.Geteuid()) || stat.Nlink != 1 {
		return nil, errors.New("chat import metadata is not private")
	}
	return raw, nil
}

func loadChatImport(meta string) (chatImport, error) {
	var pending chatImport
	raw, err := readChatImport(meta)
	if err != nil {
		return pending, err
	}
	if err := decodeChatImportJSON(raw, &pending); err != nil {
		return pending, fmt.Errorf("invalid pending chat import: %w", err)
	}
	canonical, err := json.Marshal(pending)
	if err != nil || !bytes.Equal(raw, canonical) || (pending.Finished && (pending.SourceHuman != "" || pending.SourceMembers != nil)) {
		return pending, errors.New("noncanonical chat import metadata")
	}
	return pending, nil
}

func (p chatImport) validate(sum string, r *managedchat.Room) error {
	digest, err := hex.DecodeString(p.PayloadSHA256)
	if err != nil || len(digest) != 32 || hex.EncodeToString(digest) != p.PayloadSHA256 || p.PayloadSHA256 != sum {
		return errors.New("chat import does not match the completed archive copy")
	}
	if layout.ValidateIdentity(p.SourceDisk) != nil || layout.ValidateIdentity(p.SourceRoom) != nil ||
		p.DestinationDisk != r.DiskID || p.SourceDisk == r.DiskID || p.DestinationRoom != r.ID ||
		p.SourceRoom == r.ID || managedchat.ImportedID(r.DiskID, p.SourceRoom) != r.ID {
		return errors.New("chat import room or disk identity differs from the native destination")
	}
	return nil
}

// accountMap binds every source identity to its own derived destination on
// recovery. The source human must still derive to the destination human.
func (p chatImport) accountMap(room *managedchat.Room) (map[string]string, error) {
	if managedchat.ImportedID(room.DiskID, p.SourceHuman) != room.Human.ID {
		return nil, errors.New("chat import human identity differs from the native destination")
	}
	remaining := make(map[string]bool)
	for _, member := range room.Members {
		if !member.Revoked {
			remaining[member.ID] = true
		}
	}
	sources := append([]string{p.SourceHuman}, p.SourceMembers...)
	accounts := make(map[string]string, len(sources))
	destinations := make(map[string]bool, len(sources))
	for i, source := range sources {
		old, err := managedchat.AuthAccount(source)
		if err != nil {
			return nil, err
		}
		id := managedchat.ImportedID(room.DiskID, source)
		if i != 0 && !remaining[id] {
			return nil, errors.New("chat import account identity differs from the active destination membership")
		}
		delete(remaining, id)
		next, err := managedchat.AuthAccount(id)
		if err != nil {
			return nil, err
		}
		if _, exists := accounts[old]; exists || old == next || destinations[next] {
			return nil, errors.New("chat import has duplicate or unchanged account identities")
		}
		accounts[old] = next
		destinations[next] = true
	}
	if len(remaining) != 0 {
		return nil, errors.New("chat import source identities do not cover the active destination membership")
	}
	return accounts, nil
}

func chatRoomUUID(id string) string {
	return id[:8] + "-" + id[8:12] + "-" + id[12:16] + "-" + id[16:20] + "-" + id[20:]
}

// FinishChatImport runs under the verified destination's native space lock,
// before activation starts the controller or any chat writer. offline starts
// a fixed, confined aircd command against this room's verified database.
// A nonempty mapping is the one authorized remap; otherwise offline is a query.
func FinishChatImport(ctx context.Context, store managedchat.Store, offline chatImportCommand) error {
	meta := filepath.Join(store.Disk, ".controller")
	pending, err := loadChatImport(meta)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if pending.Finished {
		return nil
	}
	native, err := controller.InspectStore(store.Disk)
	if err != nil {
		return err
	}
	if native.Activated {
		return errors.New("pending chat import belongs to an activated space; restore the verified archive into a fresh space")
	}
	sum, err := safepath.ReadFile(meta, "imported", 128)
	if err != nil {
		return fmt.Errorf("chat import archive copy is incomplete: %w", err)
	}
	room, err := store.ReadManifestSnapshot()
	if err != nil {
		return err
	}
	if err := pending.validate(string(sum), room); err != nil {
		return err
	}
	if err := store.Verify(room); err != nil {
		return err
	}
	accounts, err := pending.accountMap(room)
	if err != nil {
		return err
	}
	if pending.HasDatabase {
		state, err := readChatRemapStatus(ctx, room, offline)
		if err != nil {
			return err
		}
		if state.Schema == 12 {
			if err := pending.remap(ctx, room, state, accounts, offline); err != nil {
				return err
			}
			pending.InviteAgain = true
		}
	}
	// Retire the source identities atomically. Keep the copy and destination
	// proof so a second export can include the room before its first start.
	pending.Finished, pending.SourceHuman, pending.SourceMembers = true, "", nil
	return pending.write(meta)
}

func (p chatImport) write(meta string) error {
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return safepath.WriteFile(meta, chatImportFile, raw, 0600)
}

// InviteAfterChatImport runs invite once for an import that moved channel
// grants. The remap clears open invitations and an imported box starts with
// an empty client store, so no client joins by itself. A failed invite is
// tried again on the next call.
func InviteAfterChatImport(store managedchat.Store, invite func() error) error {
	meta := filepath.Join(store.Disk, ".controller")
	state, err := loadChatImport(meta)
	if errors.Is(err, os.ErrNotExist) || err == nil && !state.InviteAgain {
		return nil
	}
	if err != nil {
		return err
	}
	if err := invite(); err != nil {
		return err
	}
	state.InviteAgain = false
	return state.write(meta)
}

func (p chatImport) remap(ctx context.Context, room *managedchat.Room, state chatRemapStatus, accounts map[string]string, offline chatImportCommand) error {
	source, destination := chatRoomUUID(p.SourceRoom), chatRoomUUID(p.DestinationRoom)
	if state.Room != nil && *state.Room == destination {
		return nil
	}
	if state.Room != nil && *state.Room != source {
		return errors.New("chat history belongs to a different room; restore the verified archive into a fresh space")
	}
	mapping, err := toml.Marshal(struct {
		Source      string            `toml:"source_room"`
		Destination string            `toml:"destination_room"`
		Accounts    map[string]string `toml:"accounts"`
	}{source, destination, accounts})
	if err != nil {
		return err
	}
	_, remapErr := offline(ctx, room, mapping)
	result, err := readChatRemapStatus(ctx, room, offline)
	if err != nil {
		return errors.Join(remapErr, err)
	}
	if result.Schema != 12 || result.Room == nil || *result.Room != destination {
		if remapErr != nil {
			return remapErr
		}
		return errors.New("chat account remap did not record the destination; restore the verified archive into a fresh space")
	}
	return nil
}

type chatRemapStatus struct {
	Schema int
	Room   *string
}

func readChatRemapStatus(ctx context.Context, room *managedchat.Room, offline chatImportCommand) (chatRemapStatus, error) {
	var state chatRemapStatus
	raw, err := offline(ctx, room, nil)
	if err != nil {
		return state, err
	}
	var wire struct {
		Schema *int            `json:"schema"`
		Room   json.RawMessage `json:"room"`
	}
	if err := decodeChatImportJSON(raw, &wire); err != nil || wire.Schema == nil || len(wire.Room) == 0 ||
		json.Unmarshal(wire.Room, &state.Room) != nil || *wire.Schema < 0 || *wire.Schema > 12 || (*wire.Schema < 12 && state.Room != nil) {
		return state, errors.New("invalid offline AIRC remap status")
	}
	state.Schema = *wire.Schema
	return state, nil
}

func decodeChatImportJSON(raw []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if err := decoder.Decode(new(json.RawMessage)); !errors.Is(err, io.EOF) {
		return errors.New("extra data after the JSON object")
	}
	return nil
}
