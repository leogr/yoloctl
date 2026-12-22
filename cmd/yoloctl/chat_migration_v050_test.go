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
