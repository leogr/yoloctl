package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/atomicfile"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/legacychat"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/spacearchive"
	"github.com/leogr/yoloctl/internal/spaceconfig"
)

const (
	chatMigrationBackupFile = "pre-service-backup.tar"
	chatMigrationBoxFile    = "pre-service-box.yaml"
	chatMigrationBoxData    = legacychat.RetiredServerData
)

// NoDeclaration says that the person had deleted the old server box: there is
// neither a declaration to withdraw nor box data proven to be the server's.
type chatMigrationRecord struct {
	DiskID           string          `json:"disk_id"`
	RoomID           string          `json:"room_id"`
	ServerID         string          `json:"server_id"`
	Generation       uint64          `json:"generation"`
	ContainerID      string          `json:"container_id,omitempty"`
	WasRunning       bool            `json:"was_running"`
	ServiceMayRun    bool            `json:"service_may_run"`
	Restoring        bool            `json:"restoring,omitempty"`
	NoDeclaration    bool            `json:"no_declaration,omitempty"`
	OriginalManifest json.RawMessage `json:"original_manifest"`
}

func readChatMigration(store managedchat.Store, room *managedchat.Room) (*chatMigrationRecord, error) {
	path, err := agentbox.MigrationRecordPath(room.ID)
	if err != nil {
		return nil, err
	}
	raw, err := safepath.ReadFile(store.Disk, path, managedchat.MaxDocument+4096)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var record chatMigrationRecord
	if err := decodeBoundedJSON(bytes.NewReader(raw), &record, int64(len(raw))); err != nil {
		return nil, err
	}
	original, err := managedchat.Parse(record.OriginalManifest)
	if err != nil {
		return nil, err
	}
	if record.DiskID != store.DiskID || record.RoomID != room.ID || record.ServerID != room.Server.ID ||
		record.Generation != room.Generation || original.DiskID != record.DiskID || original.ID != record.RoomID ||
		original.Server != room.Server || original.Generation != record.Generation || original.Backend != "" {
		return nil, errors.New("managed chat migration no longer matches the original room")
	}
	if record.Restoring && (record.ServiceMayRun || room.Backend != "") {
		return nil, errors.New("managed chat migration cannot restore a provisional service")
	}
	if room.Backend.IsService() {
		if !record.ServiceMayRun {
			return nil, errors.New("managed chat service marker precedes its migration record")
		}
		// Compare with the spelling this move actually published.
		promoteMigratedRoom(original, room.Backend)
	}
	if !reflect.DeepEqual(room, original) && !settledMigratedRoom(room, original) {
		return nil, errors.New("managed chat declaration changed during migration")
	}
	return &record, nil
}

// settledMigratedRoom accepts the one change the new service makes to a
// published move: settlement of the channel lifecycle carried across it.
func settledMigratedRoom(room, original *managedchat.Room) bool {
	if !room.Backend.IsService() || !original.ChannelLifecyclePending || room.ChannelLifecyclePending {
		return false
	}
	settled := *original
	settled.ChannelLifecyclePending = false
	if settled.ChannelLifecycle != nil && settled.ChannelLifecycle.Action == managedchat.ChannelArchive {
		settled.ChannelLifecycle = nil
	}
	return reflect.DeepEqual(room, &settled)
}

func writeChatMigration(store managedchat.Store, room *managedchat.Room, record *chatMigrationRecord) error {
	path, err := agentbox.MigrationRecordPath(room.ID)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(record)
	if err != nil {
		return err
	}
	return safepath.WriteFile(store.Disk, path, raw, 0600)
}

func finishChatMigration(store managedchat.Store, room *managedchat.Room) error {
	path, err := agentbox.MigrationRecordPath(room.ID)
	if err != nil {
		return err
	}
	path = filepath.Join(store.Disk, path)
	if err := os.Remove(path); err != nil {
		return err
	}
	return atomicfile.SyncDir(filepath.Dir(path))
}

// retireMigratedChatBoxData runs after the exact old container is gone.
// Keep its data beside the withdrawn declaration on the verified disk. A
// completed rename is safe to retry before clearing the migration record.
func retireMigratedChatBoxData(store managedchat.Store, room *managedchat.Room) error {
	source, err := layout.BoxDataRelative(room.Server.Name)
	if err != nil {
		return err
	}
	base, err := layout.ChatRoomRelative(room.ID)
	if err != nil {
		return err
	}
	saved := filepath.Join(base, chatMigrationBoxData)
	disk, err := os.OpenRoot(store.Disk)
	if err != nil {
		return err
	}
	defer func() { _ = disk.Close() }()
	owner, group := os.Geteuid(), os.Getegid()
	err = safepath.VerifyPrivateDirectory(store.Disk, source, owner, group)
	switch {
	case errors.Is(err, os.ErrNotExist):
		err := safepath.VerifyPrivateDirectory(store.Disk, saved, owner, group)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
	case err != nil:
		return err
	default:
		if err := safepath.VerifyPrivateDirectory(store.Disk, layout.BoxDataRoot, owner, group); err != nil {
			return err
		}
		if _, err := disk.Lstat(saved); err == nil {
			return fmt.Errorf("both %s and %s exist; preserve the contents of both directories and clear the recovery destination before retrying", source, saved)
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := disk.Rename(source, saved); err != nil {
			return err
		}
	}
	return errors.Join(atomicfile.SyncDir(filepath.Join(store.Disk, layout.BoxDataRoot)),
		atomicfile.SyncDir(filepath.Join(store.Disk, base)))
}

// An earlier build may have finished the room move and left the old box root.
// A fresh service room has no withdrawn declaration to establish ownership.
func retireCompletedChatBoxData(ctx context.Context, space string, store managedchat.Store, room *managedchat.Room) error {
	source, err := layout.BoxDataRelative(room.Server.Name)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(filepath.Join(store.Disk, source)); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	base, err := layout.ChatRoomRelative(room.ID)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(filepath.Join(store.Disk, base, chatMigrationBoxFile)); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if err := store.Verify(room); err != nil {
		return err
	}
	unlock, err := agentbox.LockConfig(space, room.Server.Name)
	if err != nil {
		return err
	}
	defer unlock()
	if err := checkMigrationDeclaration(space, store, room, base, true); err != nil {
		return err
	}
	old, err := observeMigrationBox(ctx, container.New(space), room)
	if err != nil {
		return err
	}
	if old != nil {
		return fmt.Errorf("retired chat server box %s still exists; remove it from space %s before running space upgrade again", room.Server.Name, space)
	}
	if err := controller.BeginScopedEffects(ctx, chatIntent("", room.Server.Name)); err != nil {
		return err
	}
	return retireMigratedChatBoxData(store, room)
}

// backupMigrationChat keeps the old room. noServer says that no container was
// seen or recorded: v0.5.0 enabled a new room before it made the server, so
// that room can still be without a database.
func backupMigrationChat(ctx context.Context, store managedchat.Store, room *managedchat.Room, noServer bool) error {
	mayBeEmpty := noServer && room.Schema == 1 && room.Generation == 2 && len(room.Members) == 0
	return backupStoppedChat(ctx, store, room, chatMigrationBackupFile, false, mayBeEmpty)
}

func backupStoppedChat(ctx context.Context, store managedchat.Store, room *managedchat.Room, name string, keep, mayBeEmpty bool) error {
	base, err := layout.ChatRoomRelative(room.ID)
	if err != nil {
		return err
	}
	dir := filepath.Join(store.Disk, base)
	boot := &spaceconfig.Bootstrap{DiskID: store.DiskID, UID: store.UID, GID: store.GID}
	path := filepath.Join(dir, name)
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() == 0 {
			return errors.New("managed chat migration backup is unavailable")
		}
		cached, err := os.Open(path)
		if err != nil {
			return err
		}
		previous, _, err := spacearchive.StateDigest(ctx, cached)
		if err := errors.Join(err, cached.Close()); err != nil {
			return err
		}
		if keep {
			return atomicfile.SyncDir(dir)
		}
		prospective := sha256.New()
		if err := spacearchive.WriteChatBackup(ctx, prospective, store.Disk, boot); err != nil {
			return err
		}
		if previous == hex.EncodeToString(prospective.Sum(nil)) {
			return atomicfile.SyncDir(dir)
		}
		mayBeEmpty = false // an empty room never replaces another backup
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	data := filepath.Join(dir, "server", "data")
	if mayBeEmpty {
		entries, err := os.ReadDir(data)
		if err != nil {
			return err
		}
		mayBeEmpty = len(entries) == 0
	}
	if !mayBeEmpty {
		database, err := os.Lstat(filepath.Join(data, "airc.sqlite3"))
		if err != nil {
			return err
		}
		if !database.Mode().IsRegular() {
			return errors.New("managed chat database is not a regular file")
		}
	}
	file, err := os.CreateTemp(dir, ".pre-service-backup-*")
	if err != nil {
		return err
	}
	defer func() {
		_ = file.Close()
		_ = os.Remove(file.Name())
	}()
	if err := spacearchive.WriteChatBackup(ctx, file, store.Disk, boot); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return err
	}
	return atomicfile.SyncDir(dir)
}

// Schema 1 derives the default channel. Materialize that identity before the
// schema change so the service sees the same channel and membership.
func promoteMigratedRoom(room *managedchat.Room, backend managedchat.ServerBackend) {
	if room.Schema == 1 {
		room.Channels = room.ChannelCatalog()
		room.Schema = 2
	}
	room.Backend = backend
}
