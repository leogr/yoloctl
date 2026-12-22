package main

import (
	"archive/tar"
	"context"
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/vmwire"
)

// backedUpChat returns the files in the move's backup.
func backedUpChat(t *testing.T, store managedchat.Store, room *managedchat.Room) map[string]string {
	t.Helper()
	base, _ := layout.ChatRoomRelative(room.ID)
	file, err := os.Open(filepath.Join(store.Disk, base, chatMigrationBackupFile))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	files := map[string]string{}
	for r := tar.NewReader(file); ; {
		h, err := r.Next()
		if errors.Is(err, io.EOF) {
			return files
		}
		if err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			raw, err := io.ReadAll(r)
			if err != nil {
				t.Fatal(err)
			}
			files[strings.TrimPrefix(h.Name, "chat/"+room.ID+"/")] = string(raw)
		}
	}
}

// v0.5.0 let a person delete the server box and keep the room: its next chat
// open made the box again. The upgrade moves such a room too, also after an
// interruption at any step, and leaves alone what it can't prove to be the
// server's.
func TestChatUpgradeMovesARoomWhoseServerBoxWasDeleted(t *testing.T) {
	lost := errors.New("interrupted")
	for _, tc := range []struct {
		name string
		// interrupt makes the first run fail and returns the repair.
		interrupt func(*testing.T, *chatMoveSeams, string) func()
	}{
		{"in one run", nil},
		{"interrupted after the first record", func(t *testing.T, _ *chatMoveSeams, dir string) func() {
			blocked := filepath.Join(dir, chatMigrationBackupFile)
			if err := os.Mkdir(blocked, 0o700); err != nil {
				t.Fatal(err)
			}
			return func() {
				if err := os.Remove(blocked); err != nil {
					t.Fatal(err)
				}
			}
		}},
		{"interrupted after the service marker", func(_ *testing.T, seams *chatMoveSeams, _ string) func() {
			seams.ensureErr = lost
			return func() { seams.ensureErr = nil }
		}},
		{"interrupted at the end", func(t *testing.T, _ *chatMoveSeams, _ string) func() {
			remove := removeMigratedChatBoxFn
			t.Cleanup(func() { removeMigratedChatBoxFn = remove })
			removeMigratedChatBoxFn = func(context.Context, *container.Client, *managedchat.Room, *chatMigrationRecord) error { return lost }
			return func() {
				removeMigratedChatBoxFn = remove
				observeEnsureChatService = func(context.Context, *container.Client, *managedchat.Room) (vmwire.UnitProcess, error) {
					return vmwire.UnitProcess{State: "active", PID: 42}, nil
				}
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, before, active := stoppedChatMigrationFixture(t)
			original, err := store.VerifiedManifest()
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(active); err != nil {
				t.Fatal(err)
			}
			base, _ := layout.ChatRoomRelative(before.ID)
			dir := filepath.Join(store.Disk, base)
			seams := installChatMoveSeams(t, true)
			if tc.interrupt != nil {
				repair := tc.interrupt(t, seams, dir)
				if move, err := migrateChatRoom(effectCtx(t), "work", store, io.Discard); err == nil || move != chatNotMoved || errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("the interrupted move = %v, %v", move, err)
				}
				if record, err := readChatMigration(store, loadRoom(t, store)); err != nil || record == nil || !record.NoDeclaration {
					t.Fatalf("record %+v, %v", record, err)
				}
				repair()
			}
			if move, err := migrateChatRoom(effectCtx(t), "work", store, io.Discard); err != nil || move != chatMovedRoom {
				t.Fatalf("move = %v, %v", move, err)
			}
			room := loadRoom(t, store)
			if room.Backend != managedchat.ServerBackendVM || room.ID != before.ID || room.Generation != before.Generation || seams.verified == 0 {
				t.Fatalf("moved room %+v, %d readiness checks", room, seams.verified)
			}
			if record, err := readChatMigration(store, room); err != nil || record != nil {
				t.Fatalf("a completed move kept its record: %+v, %v", record, err)
			}
			if got, want := backedUpChat(t, store, room), map[string]string{"chat.json": string(original), "data/airc.sqlite3": "fixture database"}; !maps.Equal(got, want) {
				t.Errorf("backup %q, want %q", got, want)
			}
			if _, err := os.Lstat(filepath.Join(dir, chatMigrationBoxFile)); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("the move invented a declaration: %v", err)
			}
			data, _ := layout.BoxDataRelative(room.Server.Name)
			if raw, err := os.ReadFile(filepath.Join(store.Disk, data, "airc", "state")); err != nil || string(raw) != "old server client state" {
				t.Errorf("the move took box data without proof of its owner: %q, %v", raw, err)
			}
			tree := diskTree(t, store.Disk)
			if move, err := migrateChatRoom(effectCtx(t), "work", store, io.Discard); err != nil || move != chatNotMoved {
				t.Fatalf("a repeat = %v, %v", move, err)
			}
			if !maps.Equal(tree, diskTree(t, store.Disk)) {
				t.Error("a repeat changed the disk")
			}
		})
	}
}

// A missing declaration is accepted only for a new move without a container.
func TestChatUpgradeStillRequiresTheDeclarationItExpects(t *testing.T) {
	record := func(t *testing.T, store managedchat.Store, room *managedchat.Room, edit func(*chatMigrationRecord)) {
		t.Helper()
		original, err := store.VerifiedManifest()
		if err != nil {
			t.Fatal(err)
		}
		r := &chatMigrationRecord{DiskID: room.DiskID, RoomID: room.ID, ServerID: room.Server.ID, Generation: room.Generation, OriginalManifest: original}
		edit(r)
		if err := writeChatMigration(store, room, r); err != nil {
			t.Fatal(err)
		}
	}
	remove := func(t *testing.T, path string) {
		t.Helper()
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name, want string
		prepare    func(*testing.T, managedchat.Store, *managedchat.Room, string)
	}{
		{"the record expected it", "no such file", func(t *testing.T, store managedchat.Store, room *managedchat.Room, active string) {
			record(t, store, room, func(*chatMigrationRecord) {})
			remove(t, active)
		}},
		{"an old container exists", "no such file", func(t *testing.T, _ managedchat.Store, room *managedchat.Room, active string) {
			observe, admit := observeMigrationBox, admitChatBoxRemoval
			t.Cleanup(func() { observeMigrationBox, admitChatBoxRemoval = observe, admit })
			observeMigrationBox = func(context.Context, *container.Client, *managedchat.Room) (*container.Details, error) {
				return &container.Details{ID: strings.Repeat("a", 64), Name: room.Server.Name}, nil
			}
			admitChatBoxRemoval = func(context.Context, *container.Client, *managedchat.Room, string) error { return nil }
			remove(t, active)
		}},
		{"one appeared beside the service", "found a restored server declaration next to the service", func(t *testing.T, store managedchat.Store, room *managedchat.Room, _ string) {
			record(t, store, room, func(r *chatMigrationRecord) { r.NoDeclaration, r.ServiceMayRun = true, true })
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, room, active := stoppedChatMigrationFixture(t)
			seams := installChatMoveSeams(t, true)
			tc.prepare(t, store, room, active)
			tree := diskTree(t, store.Disk)
			if move, err := migrateChatRoom(effectCtx(t), "work", store, io.Discard); err == nil || move != chatNotMoved || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("move = %v, %v", move, err)
			}
			if len(seams.ensured) != 0 || !maps.Equal(tree, diskTree(t, store.Disk)) {
				t.Error("the refusal came after an effect")
			}
		})
	}
	t.Run("one appeared before the service", func(t *testing.T) {
		store, room, active := stoppedChatMigrationFixture(t)
		installChatMoveSeams(t, true)
		record(t, store, room, func(r *chatMigrationRecord) { r.NoDeclaration = true })
		if move, err := migrateChatRoom(effectCtx(t), "work", store, io.Discard); err != nil || move != chatMovedRoom {
			t.Fatalf("move = %v, %v", move, err)
		}
		checkMovedChatRoom(t, store, room, active, managedchat.ServerBackendVM)
		if err := agentbox.CheckChatMigration(store, loadRoom(t, store)); err != nil {
			t.Fatal(err)
		}
	})
}

// v0.5.0 enabled a new room before it made the server, so an interrupted first
// chat open left a room without a database, with or without the declaration.
func TestChatUpgradeMovesARoomThatNeverStarted(t *testing.T) {
	for _, tc := range []struct {
		name               string
		declared, resuming bool
	}{
		{"before the declaration", false, false},
		{"after the declaration", true, false},
		{"after an earlier upgrade failed", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, before, active := neverStartedChat(t)
			original, err := store.VerifiedManifest()
			if err != nil {
				t.Fatal(err)
			}
			if !tc.declared {
				if err := os.Remove(active); err != nil {
					t.Fatal(err)
				}
			}
			if tc.resuming {
				if err := writeChatMigration(store, before, &chatMigrationRecord{DiskID: before.DiskID, RoomID: before.ID, ServerID: before.Server.ID, Generation: before.Generation, OriginalManifest: original}); err != nil {
					t.Fatal(err)
				}
			}
			seams := installChatMoveSeams(t, true)
			seams.ensureErr = errors.New("guest unit did not start")
			if _, err := migrateChatRoom(effectCtx(t), "work", store, io.Discard); !errors.Is(err, seams.ensureErr) {
				t.Fatalf("the move didn't reach the service: %v", err)
			}
			want := map[string]string{"chat.json": string(original)}
			if got := backedUpChat(t, store, before); !maps.Equal(got, want) {
				t.Errorf("backup %q, want %q", got, want)
			}
			seams.ensureErr = nil
			if move, err := migrateChatRoom(effectCtx(t), "work", store, io.Discard); err != nil || move != chatMovedRoom || seams.verified != 1 {
				t.Fatalf("move = %v, %v, %d readiness checks", move, err, seams.verified)
			}
			if got := backedUpChat(t, store, before); !maps.Equal(got, want) {
				t.Errorf("backup after the retry %q, want %q", got, want)
			}
			if tc.declared {
				checkMovedChatRoom(t, store, before, active, managedchat.ServerBackendVM)
			}
			if move, err := migrateChatRoom(effectCtx(t), "work", store, io.Discard); err != nil || move != chatNotMoved {
				t.Fatalf("a repeat = %v, %v", move, err)
			}
		})
	}
}

// A repeated backup of an empty room keeps the first file.
func TestChatUpgradeKeepsTheBackupOfAnEmptyRoom(t *testing.T) {
	store, room, _ := neverStartedChat(t)
	base, _ := layout.ChatRoomRelative(room.ID)
	var files [2]os.FileInfo
	for i := range files {
		err := backupMigrationChat(t.Context(), store, room, true)
		if err == nil {
			files[i], err = os.Stat(filepath.Join(store.Disk, base, chatMigrationBackupFile))
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if !os.SameFile(files[0], files[1]) {
		t.Error("the repeat replaced the backup")
	}
}

// Any sign that the server ran, or that a backup exists, keeps the refusal.
func TestChatUpgradeStillRequiresTheDatabaseOfAStartedRoom(t *testing.T) {
	put := func(t *testing.T, store managedchat.Store, room *managedchat.Room, name, text string) {
		t.Helper()
		base, _ := layout.ChatRoomRelative(room.ID)
		if err := safepath.WriteFile(store.Disk, filepath.Join(base, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name     string
		noServer bool
		prepare  func(*testing.T, managedchat.Store, *managedchat.Room)
	}{
		{"a container was seen or recorded", false, func(*testing.T, managedchat.Store, *managedchat.Room) {}},
		{"the write-ahead log is left", true, func(t *testing.T, store managedchat.Store, room *managedchat.Room) {
			put(t, store, room, "server/data/airc.sqlite3-wal", "rows")
		}},
		{"attachments are left", true, func(t *testing.T, store managedchat.Store, room *managedchat.Room) {
			put(t, store, room, "server/data/artifacts/item", "attachment")
		}},
		{"the room changed later", true, func(t *testing.T, store managedchat.Store, room *managedchat.Room) {
			room.Generation++
			rewriteLegacyRoom(t, store, room)
		}},
		{"another backup exists", true, func(t *testing.T, store managedchat.Store, room *managedchat.Room) {
			put(t, store, room, "server/data/airc.sqlite3", "fixture database")
			if err := backupMigrationChat(t.Context(), store, room, true); err != nil {
				t.Fatal(err)
			}
			base, _ := layout.ChatRoomRelative(room.ID)
			if err := os.Remove(filepath.Join(store.Disk, base, "server/data/airc.sqlite3")); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, room, _ := neverStartedChat(t)
			tc.prepare(t, store, room)
			room = loadRoom(t, store)
			tree := diskTree(t, store.Disk)
			if err := backupMigrationChat(t.Context(), store, room, tc.noServer); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("backup without a database: %v", err)
			}
			if !maps.Equal(tree, diskTree(t, store.Disk)) {
				t.Error("the refusal changed the disk")
			}
		})
	}
}

// neverStartedChat is the room v0.5.0 left when its first chat open ended
// between enabling the room and starting the server.
func neverStartedChat(t *testing.T) (managedchat.Store, *managedchat.Room, string) {
	t.Helper()
	store, room, active := stoppedChatMigrationFixture(t)
	if room.Schema != 1 || room.Generation != 2 || len(room.Members) != 0 {
		t.Fatalf("not the first room: %+v", room)
	}
	base, _ := layout.ChatRoomRelative(room.ID)
	if err := os.Remove(filepath.Join(store.Disk, base, "server/data/airc.sqlite3")); err != nil {
		t.Fatal(err)
	}
	return store, room, active
}
