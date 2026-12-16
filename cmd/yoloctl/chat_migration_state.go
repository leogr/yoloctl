package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/atomicfile"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/spacearchive"
	"github.com/leogr/yoloctl/internal/spaceconfig"
)

const (
	chatMigrationBackupFile = "pre-service-backup.tar"
	chatMigrationBoxFile    = "pre-service-box.yaml"
)

type chatMigrationRecord struct {
	DiskID           string          `json:"disk_id"`
	RoomID           string          `json:"room_id"`
	ServerID         string          `json:"server_id"`
	Generation       uint64          `json:"generation"`
	ContainerID      string          `json:"container_id,omitempty"`
	WasRunning       bool            `json:"was_running"`
	ServiceMayRun    bool            `json:"service_may_run"`
	Restoring        bool            `json:"restoring,omitempty"`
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
		promoteMigratedRoom(original)
	}
	if !reflect.DeepEqual(room, original) {
		return nil, errors.New("managed chat declaration changed during migration")
	}
	return &record, nil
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

func backupMigrationChat(ctx context.Context, store managedchat.Store, room *managedchat.Room) error {
	return backupStoppedChat(ctx, store, room, chatMigrationBackupFile, false)
}

func backupStoppedChat(ctx context.Context, store managedchat.Store, room *managedchat.Room, name string, keep bool) error {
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
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	database, err := os.Lstat(filepath.Join(dir, "server", "data", "airc.sqlite3"))
	if err != nil {
		return err
	}
	if !database.Mode().IsRegular() {
		return errors.New("managed chat database is not a regular file")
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
func promoteMigratedRoom(room *managedchat.Room) {
	if room.Schema == 1 {
		room.Channels = room.ChannelCatalog()
		room.Schema = 2
	}
	room.Backend = managedchat.ServerBackendFirecracker
}
