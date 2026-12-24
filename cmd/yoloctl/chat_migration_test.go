package main

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/legacychat"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/openshell"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/vmwire"
	"github.com/leogr/yoloctl/pkg/prettylog"
)

// legacyManagedRoom reserves a room as an earlier release stored it: schema
// 1 with no backend. This release reads, moves and imports such a room but
// never creates one.
func legacyManagedRoom(t *testing.T, store managedchat.Store, input chatRuntimeRequest, inventory managedchat.Inventory) *managedchat.Room {
	t.Helper()
	input.backend = managedchat.ServerBackendVM
	room, err := ensureManagedRoom(store, input, inventory)
	if err != nil {
		t.Fatal(err)
	}
	return rewriteLegacyRoom(t, store, room)
}

func rewriteLegacyRoom(t *testing.T, store managedchat.Store, room *managedchat.Room) *managedchat.Room {
	t.Helper()
	room.Schema, room.Backend, room.Channels = 1, "", nil
	raw, err := room.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if err := safepath.WriteFile(store.Disk, layout.ChatManifest, raw, 0600); err != nil {
		t.Fatal(err)
	}
	return loadRoom(t, store)
}

// chatMoveSeams replaces the guest at the move's boundary: the portable
// media answer, the service start and the authenticated readiness check.
type chatMoveSeams struct {
	ensured   []managedchat.ServerBackend
	verified  int
	ensureErr error
}

func installChatMoveSeams(t *testing.T, portable bool) *chatMoveSeams {
	t.Helper()
	seams := &chatMoveSeams{}
	prevPortable, prevEnsure, prevVerify, prevUnit, prevReader := portableChatSupported, ensureMigratedChatService, verifyMigratedChatFn, observeEnsureChatService, requireMigratedChatReader
	t.Cleanup(func() {
		portableChatSupported, ensureMigratedChatService, verifyMigratedChatFn, observeEnsureChatService, requireMigratedChatReader = prevPortable, prevEnsure, prevVerify, prevUnit, prevReader
	})
	portableChatSupported = func(context.Context, *container.Client) (bool, error) { return portable, nil }
	observeEnsureChatService = func(context.Context, *container.Client, *managedchat.Room) (vmwire.UnitProcess, error) {
		return vmwire.UnitProcess{State: "inactive"}, nil
	}
	requireMigratedChatReader = func(context.Context, *container.Client) error { return nil }
	ensureMigratedChatService = func(_ context.Context, _ string, _ managedchat.Store, room *managedchat.Room, _ []boxstate.Box) error {
		seams.ensured = append(seams.ensured, room.Backend)
		return seams.ensureErr
	}
	verifyMigratedChatFn = func(context.Context, string, managedchat.Store, *managedchat.Room, io.Writer) error {
		seams.verified++
		return nil
	}
	return seams
}

func effectCtx(t *testing.T) context.Context {
	return controller.WithEffectGate(t.Context(), func(context.Context, controller.EffectIntent) error { return nil })
}

// stoppedChatMigrationFixture is a running room on its old server box, whose
// container is gone: the declaration, its database and its box data remain.
func stoppedChatMigrationFixture(t *testing.T) (managedchat.Store, *managedchat.Room, string) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir := t.TempDir()
	const runtime = "#!/bin/sh\ncase \"$*\" in *'nerdctl inspect --type container chat') echo '1 errors: [no such object chat]' >&2; exit 1;; *) exit 97;; esac\n"
	if err := os.WriteFile(filepath.Join(dir, "limactl"), []byte(runtime), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	store, inventory := roomRuntimeFixture(t)
	room := legacyManagedRoom(t, store, chatRuntimeRequest{DefaultHuman: "person"}, inventory)
	cfg := agentbox.Config{Name: room.Server.Name, ID: room.Server.ID, Space: "work", Agent: "none", Account: "none", Image: defaultAgentboxImage, Workdir: agentbox.NewEphemeralWorkdir(), Features: []string{"yolo.chat.skill"}, SessionCommand: agentbox.ChatServerCommand()}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	active, err := layout.BoxPath("work", room.Server.Name)
	if err != nil {
		t.Fatal(err)
	}
	base, _ := layout.ChatRoomRelative(room.ID)
	if err := safepath.WriteFile(store.Disk, filepath.Join(base, "server/data/airc.sqlite3"), []byte("fixture database"), 0600); err != nil {
		t.Fatal(err)
	}
	data, err := layout.BoxDataRelative(room.Server.Name)
	if err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{layout.BoxDataRoot, data, filepath.Join(data, "airc")} {
		if err := safepath.PrivateDirectory(store.Disk, rel, os.Geteuid(), os.Getegid()); err != nil {
			t.Fatal(err)
		}
	}
	if err := safepath.WriteFile(store.Disk, filepath.Join(data, "airc", "state"), []byte("old server client state"), 0600); err != nil {
		t.Fatal(err)
	}
	return store, room, active
}

// checkMovedChatRoom asserts a completed move: the service spelling, the
// materialized catalog, no record, the declaration withdrawn beside the
// backup, and the old box data retired into the room.
func checkMovedChatRoom(t *testing.T, store managedchat.Store, before *managedchat.Room, active string, backend managedchat.ServerBackend) {
	t.Helper()
	room := loadRoom(t, store)
	if room.Backend != backend || room.Schema != 2 || len(room.Channels) == 0 || room.ID != before.ID || room.Server != before.Server ||
		room.Human != before.Human || room.Generation != before.Generation || !room.Prepared || !room.RuntimeEnabled {
		t.Fatalf("moved room %+v", room)
	}
	if record, err := readChatMigration(store, room); record != nil || err != nil {
		t.Fatalf("a completed move kept its record: %v, %v", record != nil, err)
	}
	if err := agentbox.CheckChatMigration(store, room); err != nil {
		t.Fatalf("a completed move kept its fence: %v", err)
	}
	if _, err := os.Lstat(active); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the old declaration stays active: %v", err)
	}
	base, _ := layout.ChatRoomRelative(room.ID)
	for _, name := range []string{chatMigrationBoxFile, chatMigrationBackupFile} {
		if _, err := os.Lstat(filepath.Join(store.Disk, base, name)); err != nil {
			t.Fatalf("%s was not kept: %v", name, err)
		}
	}
	data, _ := layout.BoxDataRelative(room.Server.Name)
	if _, err := os.Lstat(filepath.Join(store.Disk, data)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the old server's box data stays where a new box would find it: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(store.Disk, base, chatMigrationBoxData, "airc", "state")); err != nil || string(got) != "old server client state" {
		t.Fatalf("the old server's box data was not retired into the room: %q %v", got, err)
	}
}

// One move on either adapter: portable media get the portable spelling, the
// older Firecracker media keep their launcher's. The room keeps its
// identities and data, and a repeat changes nothing.
func TestChatUpgradeMovesALegacyRoomToTheService(t *testing.T) {
	for _, tc := range []struct {
		name     string
		portable bool
		want     managedchat.ServerBackend
	}{
		{"portable media", true, managedchat.ServerBackendVM},
		{"older Firecracker media", false, managedchat.ServerBackendFirecracker},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, room, active := stoppedChatMigrationFixture(t)
			seams := installChatMoveSeams(t, tc.portable)
			move, err := migrateChatRoom(effectCtx(t), "work", store, io.Discard)
			if err != nil || move != chatMovedRoom {
				t.Fatalf("move = %v, %v", move, err)
			}
			if !slices.Equal(seams.ensured, []managedchat.ServerBackend{tc.want}) || seams.verified != 1 {
				t.Fatalf("service start %v, readiness checks %d", seams.ensured, seams.verified)
			}
			checkMovedChatRoom(t, store, room, active, tc.want)
			move, err = migrateChatRoom(effectCtx(t), "work", store, io.Discard)
			if err != nil || move != chatNotMoved || len(seams.ensured) != 1 {
				t.Fatalf("a repeat moved again: %v, %v, %v", move, err, seams.ensured)
			}
		})
	}
}

// A running old server is stopped through the session-aware teardown bound
// to the exact run the move admitted, and the move continues only with
// proof that this run is inactive.
func TestChatUpgradeStopsOnlyTheAdmittedRun(t *testing.T) {
	store, room, active := stoppedChatMigrationFixture(t)
	seams := installChatMoveSeams(t, true)
	prevObserve, prevAdmit, prevStop, prevRemove, prevVerify := observeMigrationBox, admitChatBoxRemoval, stopMigratedChatBox, removeMigratedChatBoxFn, verifyRetiringChatServer
	t.Cleanup(func() {
		observeMigrationBox, admitChatBoxRemoval, stopMigratedChatBox, removeMigratedChatBoxFn, verifyRetiringChatServer = prevObserve, prevAdmit, prevStop, prevRemove, prevVerify
	})
	verifyRetiringChatServer = func(cfg *agentbox.Config, _ *container.Details, r *managedchat.Room) error {
		if cfg.Name != r.Server.Name || cfg.ID != r.Server.ID {
			t.Fatalf("verified %s/%s for %+v", cfg.Name, cfg.ID, r.Server)
		}
		return nil
	}
	id := strings.Repeat("a", 64)
	running := &container.Details{ID: id, Name: room.Server.Name, Running: true, Status: "running"}
	stopped := &container.Details{ID: id, Name: room.Server.Name, Status: "exited", InactiveTaskFieldsObserved: true}
	current := running
	observeMigrationBox = func(context.Context, *container.Client, *managedchat.Room) (*container.Details, error) {
		return current, nil
	}
	admitChatBoxRemoval = func(context.Context, *container.Client, *managedchat.Room, string) error { return nil }
	stops := 0
	stopMigratedChatBox = func(ctx context.Context, _ *container.Client, _, name string, _ io.Writer, stopContainer, _, _ bool) error {
		stops++
		if name != room.Server.Name || !stopContainer || !container.RequiresStopRun(ctx) {
			t.Fatalf("the stop is not bound to the admitted run: %s %v", name, stopContainer)
		}
		if err := container.CheckRequiredStopRun(ctx, &container.Details{Name: name, ID: strings.Repeat("b", 64)}); err == nil {
			t.Fatal("the stop would accept another run")
		}
		current = stopped
		return nil
	}
	removed := 0
	removeMigratedChatBoxFn = func(_ context.Context, _ *container.Client, _ *managedchat.Room, record *chatMigrationRecord) error {
		if record.ContainerID != id || !record.WasRunning {
			t.Fatalf("record %+v", record)
		}
		removed++
		current = nil
		return nil
	}
	move, err := migrateChatRoom(effectCtx(t), "work", store, io.Discard)
	if err != nil || move != chatMovedRoom || stops != 1 || removed != 1 || len(seams.ensured) != 1 {
		t.Fatalf("move = %v, %v, stops %d, removed %d", move, err, stops, removed)
	}
	checkMovedChatRoom(t, store, room, active, managedchat.ServerBackendVM)

	// Without proof that the stopped run is inactive, nothing is backed up.
	store, room, active = stoppedChatMigrationFixture(t)
	installChatMoveSeams(t, true)
	current = running
	stopMigratedChatBox = func(context.Context, *container.Client, string, string, io.Writer, bool, bool, bool) error {
		current = &container.Details{ID: id, Name: room.Server.Name, Status: "exited"}
		return nil
	}
	if _, err := migrateChatRoom(effectCtx(t), "work", store, io.Discard); err == nil || !strings.Contains(err.Error(), "cannot prove the old chat writer stopped") {
		t.Fatalf("an unproven stop continued: %v", err)
	}
	base, _ := layout.ChatRoomRelative(room.ID)
	if _, err := os.Lstat(filepath.Join(store.Disk, base, chatMigrationBackupFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a backup was taken without a proven stop: %v", err)
	}
	if _, err := os.Lstat(active); err != nil {
		t.Fatalf("the declaration was withdrawn without a proven stop: %v", err)
	}
}

// A move interrupted at any step resumes from its record with the next
// space upgrade. Until then ordinary chat names that one remedy.
func TestChatUpgradeResumesAnInterruptedMove(t *testing.T) {
	t.Run("after the record", func(t *testing.T) {
		store, room, active := stoppedChatMigrationFixture(t)
		original, err := store.VerifiedManifest()
		if err != nil {
			t.Fatal(err)
		}
		record := &chatMigrationRecord{DiskID: room.DiskID, RoomID: room.ID, ServerID: room.Server.ID, Generation: room.Generation, OriginalManifest: original}
		if err := writeChatMigration(store, room, record); err != nil {
			t.Fatal(err)
		}
		installChatMoveSeams(t, true)
		if move, err := migrateChatRoom(effectCtx(t), "work", store, io.Discard); err != nil || move != chatMovedRoom {
			t.Fatalf("resume = %v, %v", move, err)
		}
		checkMovedChatRoom(t, store, room, active, managedchat.ServerBackendVM)
	})
	t.Run("after the marker", func(t *testing.T) {
		store, room, active := stoppedChatMigrationFixture(t)
		seams := installChatMoveSeams(t, false)
		seams.ensureErr = errors.New("guest unit did not start")
		_, err := migrateChatRoom(effectCtx(t), "work", store, io.Discard)
		if !errors.Is(err, agentbox.ErrMigrationPending) || !errors.Is(err, seams.ensureErr) {
			t.Fatalf("an interrupted move is not pending: %v", err)
		}
		marked := loadRoom(t, store)
		record, err := readChatMigration(store, marked)
		if err != nil || record == nil || !record.ServiceMayRun || marked.Backend != managedchat.ServerBackendFirecracker {
			t.Fatalf("the marker or record is missing: %+v %v", record, err)
		}
		oldStore := nativeChatStoreFn
		t.Cleanup(func() { nativeChatStoreFn = oldStore })
		nativeChatStoreFn = func() (managedchat.Store, error) { return store, nil }
		_, err = openManagedChatConnection(t.Context(), "work", store)
		if !errors.Is(err, legacychat.ErrRoom) || err.Error() != legacychat.Remedy("work") {
			t.Fatalf("ordinary chat reached a pending move: %v", err)
		}
		if _, err := selectChatRoomBackend(t.Context(), "work", store); !errors.Is(err, legacychat.ErrRoom) {
			t.Fatalf("chat ensure reached a pending move: %v", err)
		}
		seams.ensureErr = nil
		// The resumed move keeps the spelling it published, whatever the
		// media now answer.
		portableChatSupported = func(context.Context, *container.Client) (bool, error) { return true, nil }
		if move, err := migrateChatRoom(effectCtx(t), "work", store, io.Discard); err != nil || move != chatMovedRoom {
			t.Fatalf("resume = %v, %v", move, err)
		}
		checkMovedChatRoom(t, store, room, active, managedchat.ServerBackendFirecracker)
	})
}

// Each later interruption also resumes to one verified service: after the
// stop, after the withdrawal, after a lost removal reply and after the data
// retirement. The states are built with the move's own steps.
func TestChatUpgradeResumesAtEveryStep(t *testing.T) {
	keep := func(t *testing.T) {
		prevObserve, prevAdmit, prevStop, prevRemove, prevVerify := observeMigrationBox, admitChatBoxRemoval, stopMigratedChatBox, removeMigratedChatBoxFn, verifyRetiringChatServer
		t.Cleanup(func() {
			observeMigrationBox, admitChatBoxRemoval, stopMigratedChatBox, removeMigratedChatBoxFn, verifyRetiringChatServer = prevObserve, prevAdmit, prevStop, prevRemove, prevVerify
		})
	}
	resume := func(t *testing.T, store managedchat.Store, room *managedchat.Room, active string, seams *chatMoveSeams) {
		t.Helper()
		if move, err := migrateChatRoom(effectCtx(t), "work", store, io.Discard); err != nil || move != chatMovedRoom {
			t.Fatalf("resume = %v, %v", move, err)
		}
		checkMovedChatRoom(t, store, room, active, managedchat.ServerBackendVM)
		if move, err := migrateChatRoom(effectCtx(t), "work", store, io.Discard); err != nil || move != chatNotMoved {
			t.Fatalf("a repeat after the resume: %v, %v", move, err)
		}
		if seams.verified == 0 {
			t.Fatal("the resume did not verify the service")
		}
	}
	t.Run("after the stop", func(t *testing.T) {
		store, room, active := stoppedChatMigrationFixture(t)
		seams := installChatMoveSeams(t, true)
		keep(t)
		id := strings.Repeat("a", 64)
		current := &container.Details{ID: id, Name: room.Server.Name, Running: true, Status: "running"}
		observeMigrationBox = func(context.Context, *container.Client, *managedchat.Room) (*container.Details, error) {
			return current, nil
		}
		admitChatBoxRemoval = func(context.Context, *container.Client, *managedchat.Room, string) error { return nil }
		verifyRetiringChatServer = func(*agentbox.Config, *container.Details, *managedchat.Room) error { return nil }
		stops := 0
		stopMigratedChatBox = func(context.Context, *container.Client, string, string, io.Writer, bool, bool, bool) error {
			stops++
			current = &container.Details{ID: id, Name: room.Server.Name, Status: "exited", InactiveTaskFieldsObserved: true}
			return errors.New("reply lost after the stop")
		}
		removeMigratedChatBoxFn = func(context.Context, *container.Client, *managedchat.Room, *chatMigrationRecord) error {
			current = nil
			return nil
		}
		if _, err := migrateChatRoom(effectCtx(t), "work", store, io.Discard); !errors.Is(err, agentbox.ErrMigrationPending) {
			t.Fatalf("an interrupted stop is not pending: %v", err)
		}
		resume(t, store, room, active, seams)
		if stops != 1 {
			t.Fatalf("the stopped run was stopped again: %d stops", stops)
		}
	})
	t.Run("after the withdrawal", func(t *testing.T) {
		store, room, active := stoppedChatMigrationFixture(t)
		seams := installChatMoveSeams(t, true)
		original, err := store.VerifiedManifest()
		if err != nil {
			t.Fatal(err)
		}
		if err := writeChatMigration(store, room, &chatMigrationRecord{DiskID: room.DiskID, RoomID: room.ID, ServerID: room.Server.ID, Generation: room.Generation, OriginalManifest: original}); err != nil {
			t.Fatal(err)
		}
		if err := backupMigrationChat(t.Context(), store, room, false); err != nil {
			t.Fatal(err)
		}
		base, _ := layout.ChatRoomRelative(room.ID)
		if err := withdrawChatDeclaration(active, filepath.Join(store.Disk, base, chatMigrationBoxFile)); err != nil {
			t.Fatal(err)
		}
		resume(t, store, room, active, seams)
	})
	t.Run("after a lost removal reply", func(t *testing.T) {
		store, room, active := stoppedChatMigrationFixture(t)
		seams := installChatMoveSeams(t, true)
		keep(t)
		removeMigratedChatBoxFn = func(context.Context, *container.Client, *managedchat.Room, *chatMigrationRecord) error {
			return errors.New("reply lost after the removal")
		}
		if _, err := migrateChatRoom(effectCtx(t), "work", store, io.Discard); err == nil {
			t.Fatal("a lost removal reply finished the move")
		}
		removeMigratedChatBoxFn = removeMigratedChatBox
		// Its provisional service runs: the resume continues on it.
		observeEnsureChatService = func(context.Context, *container.Client, *managedchat.Room) (vmwire.UnitProcess, error) {
			return vmwire.UnitProcess{State: "active", PID: 42}, nil
		}
		resume(t, store, room, active, seams)
	})
	t.Run("after the data retirement", func(t *testing.T) {
		store, room, active := stoppedChatMigrationFixture(t)
		seams := installChatMoveSeams(t, true)
		keep(t)
		var kept *chatMigrationRecord
		removeMigratedChatBoxFn = func(ctx context.Context, c *container.Client, r *managedchat.Room, record *chatMigrationRecord) error {
			copied := *record
			kept = &copied
			return removeMigratedChatBox(ctx, c, r, record)
		}
		if move, err := migrateChatRoom(effectCtx(t), "work", store, io.Discard); err != nil || move != chatMovedRoom || kept == nil {
			t.Fatalf("move = %v, %v", move, err)
		}
		// The record of a move that retired the data but did not finish.
		if err := writeChatMigration(store, loadRoom(t, store), kept); err != nil {
			t.Fatal(err)
		}
		seams.verified = 0
		// Its provisional service runs: the resume continues on it.
		observeEnsureChatService = func(context.Context, *container.Client, *managedchat.Room) (vmwire.UnitProcess, error) {
			return vmwire.UnitProcess{State: "active", PID: 42}, nil
		}
		if move, err := migrateChatRoom(effectCtx(t), "work", store, io.Discard); err != nil || move != chatMovedRoom {
			t.Fatalf("resume = %v, %v", move, err)
		}
		checkMovedChatRoom(t, store, room, active, managedchat.ServerBackendVM)
		if seams.verified != 1 {
			t.Fatalf("the resume verified the service %d times", seams.verified)
		}
	})
}

// After settlement, the record matches the published move with exactly
// the change the service makes: the carried channel lifecycle settles.
func TestChatMoveRecordAcceptsOnlyTheSettledLifecycle(t *testing.T) {
	original := &managedchat.Room{Schema: 2, ID: managedchat.NewID(), DiskID: managedchat.NewID(), Generation: 4,
		ChannelLifecyclePending: true, ChannelLifecycle: &managedchat.ChannelLifecycle{Action: managedchat.ChannelArchive}}
	published := *original
	published.Backend = managedchat.ServerBackendVM
	settled := published
	settled.ChannelLifecyclePending, settled.ChannelLifecycle = false, nil
	if !settledMigratedRoom(&settled, &published) {
		t.Fatal("the settled lifecycle was refused")
	}
	for name, change := range map[string]func(*managedchat.Room){
		"still pending":    func(r *managedchat.Room) { r.ChannelLifecyclePending = true },
		"another change":   func(r *managedchat.Room) { r.Generation++ },
		"lifecycle kept":   func(r *managedchat.Room) { r.ChannelLifecycle = published.ChannelLifecycle },
		"no service":       func(r *managedchat.Room) { r.Backend = "" },
		"another nickname": func(r *managedchat.Room) { r.Human.Nickname = "other" },
	} {
		got := settled
		change(&got)
		if settledMigratedRoom(&got, &published) {
			t.Errorf("%s: accepted", name)
		}
	}
	unsettled := published
	unsettled.ChannelLifecyclePending = false
	if settledMigratedRoom(&settled, &unsettled) {
		t.Fatal("a room without a pending lifecycle accepted a change")
	}
}

// An earlier build may have begun to put the old server back. Only that file
// restoration finishes; then the move runs from the observed room.
func TestChatUpgradeFinishesAnInheritedRestoreThenMoves(t *testing.T) {
	store, room, active := stoppedChatMigrationFixture(t)
	raw, err := store.VerifiedManifest()
	if err != nil {
		t.Fatal(err)
	}
	record := &chatMigrationRecord{DiskID: room.DiskID, RoomID: room.ID, ServerID: room.Server.ID, Generation: room.Generation, OriginalManifest: raw, Restoring: true}
	base, _ := layout.ChatRoomRelative(room.ID)
	if err := writeChatMigration(store, room, record); err != nil {
		t.Fatal(err)
	}
	if err := withdrawChatDeclaration(active, filepath.Join(store.Disk, base, chatMigrationBoxFile)); err != nil {
		t.Fatal(err)
	}
	seams := installChatMoveSeams(t, true)
	if move, err := migrateChatRoom(effectCtx(t), "work", store, io.Discard); err != nil || move != chatMovedRoom || len(seams.ensured) != 1 {
		t.Fatalf("inherited restore = %v, %v, %v", move, err, seams.ensured)
	}
	checkMovedChatRoom(t, store, room, active, managedchat.ServerBackendVM)
}

// A room that never ran only sheds its old backend: no service starts, no
// backup is taken and the room's flags stay as they were.
func TestChatUpgradeConvertsADormantReservation(t *testing.T) {
	for _, tc := range []struct {
		name     string
		portable bool
		want     managedchat.ServerBackend
		declared bool
	}{
		{"portable media with a declaration", true, managedchat.ServerBackendVM, true},
		{"older Firecracker media", false, managedchat.ServerBackendFirecracker, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			dir := t.TempDir()
			const runtime = "#!/bin/sh\ncase \"$*\" in *'nerdctl inspect --type container chat') echo '1 errors: [no such object chat]' >&2; exit 1;; *) exit 97;; esac\n"
			if err := os.WriteFile(filepath.Join(dir, "limactl"), []byte(runtime), 0755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			store, inventory := roomRuntimeFixture(t)
			reserved, err := store.EnsureBackend("", "person", inventory, managedchat.ServerBackendVM)
			if err != nil {
				t.Fatal(err)
			}
			room := rewriteLegacyRoom(t, store, reserved)
			active, err := layout.BoxPath("work", room.Server.Name)
			if err != nil {
				t.Fatal(err)
			}
			if tc.declared {
				cfg := agentbox.Config{Name: room.Server.Name, ID: room.Server.ID, Space: "work", Agent: "none", Account: "none", Image: defaultAgentboxImage, Workdir: agentbox.NewEphemeralWorkdir(), Features: []string{"yolo.chat.skill"}, SessionCommand: agentbox.ChatServerCommand()}
				if err := cfg.Save(); err != nil {
					t.Fatal(err)
				}
			}
			seams := installChatMoveSeams(t, tc.portable)
			move, err := migrateChatRoom(effectCtx(t), "work", store, io.Discard)
			if err != nil || move != chatMovedReservation || len(seams.ensured) != 0 || seams.verified != 0 {
				t.Fatalf("dormant move = %v, %v, started %v", move, err, seams.ensured)
			}
			got := loadRoom(t, store)
			if got.Backend != tc.want || got.Schema != 2 || got.Prepared != room.Prepared || got.RuntimeEnabled || got.Generation != room.Generation {
				t.Fatalf("dormant room %+v", got)
			}
			if _, err := os.Lstat(active); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("the old declaration stays active: %v", err)
			}
			base, _ := layout.ChatRoomRelative(room.ID)
			if _, err := os.Lstat(filepath.Join(store.Disk, base, chatMigrationBoxFile)); (err == nil) != tc.declared {
				t.Fatalf("withdrawn declaration: %v", err)
			}
			if _, err := os.Lstat(filepath.Join(store.Disk, base, chatMigrationBackupFile)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("a room that never ran was backed up: %v", err)
			}
			if move, err := migrateChatRoom(effectCtx(t), "work", store, io.Discard); err != nil || move != chatNotMoved {
				t.Fatalf("a repeat moved again: %v, %v", move, err)
			}
		})
	}
}

func TestChatUpgradeColdBackupIncludesSQLiteSidecarsAndArtifacts(t *testing.T) {
	store, inventory := roomRuntimeFixture(t)
	room := legacyManagedRoom(t, store, chatRuntimeRequest{DefaultHuman: "person"}, inventory)
	base, _ := layout.ChatRoomRelative(room.ID)
	want := map[string]string{"airc.sqlite3": "database", "airc.sqlite3-wal": "uncheckpointed rows", "artifacts/item": "attachment"}
	for name, data := range want {
		if err := safepath.WriteFile(store.Disk, filepath.Join(base, "server/data", name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := backupMigrationChat(t.Context(), store, room, false); err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(store.Disk, base, chatMigrationBackupFile)
	before, err := os.Stat(backup)
	if err != nil {
		t.Fatal(err)
	}
	if err := backupMigrationChat(t.Context(), store, room, false); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(backup)
	if err != nil || !os.SameFile(before, after) {
		t.Fatalf("retried cold backup replaced the completed file: %v", err)
	}
	file, err := os.Open(backup)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	r := tar.NewReader(file)
	seen := map[string]string{}
	for {
		h, err := r.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		data, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		if h.Mode != 0600 {
			t.Fatalf("backup leaf %s is not private", h.Name)
		}
		seen[h.Name] = string(data)
	}
	for name, data := range want {
		if got := seen[filepath.ToSlash(filepath.Join("chat", room.ID, "data", name))]; got != data {
			t.Fatalf("backup of %s is %q, want %q", name, got, data)
		}
	}
	original, err := managedchat.Parse([]byte(seen["chat.json"]))
	if err != nil || original.ID != room.ID || original.Backend != "" {
		t.Fatalf("backup did not preserve the old room declaration: %v", err)
	}
}

func TestSpaceUpgradePlansFinalStopsAfterChatMigrationFails(t *testing.T) {
	original := callControllerView
	t.Cleanup(func() { callControllerView = original })
	failure := errors.New("test migration failure")
	var calls []string
	callControllerView = func(_ context.Context, _ *spaceconfig.Bootstrap, req controller.Request, streams controller.ClientIO) error {
		calls = append(calls, req.Method)
		switch req.Method {
		case upgradeDeclarationsMethod:
			return json.NewEncoder(streams.Out).Encode(declarationUpgradeResult{})
		case chatMigrateMethod:
			return failure
		case "box.inventory":
			return json.NewEncoder(streams.Out).Encode([]controllerBoxView{})
		case "chat.status":
			return json.NewEncoder(streams.Out).Encode(managedchat.Status{})
		default:
			t.Fatalf("unexpected upgrade request: %#v", req)
			return nil
		}
	}
	cmd := newSpaceUpgradeCmd()
	cmd.SetContext(t.Context())
	err := finishSpaceUpgrade(cmd, &spaceconfig.Bootstrap{Name: "work"}, spaceUpgradeVMResult{})
	if !slices.Equal(calls, []string{upgradeDeclarationsMethod, chatMigrateMethod, "box.inventory", "chat.status"}) || !errors.Is(err, failure) {
		t.Fatalf("upgrade stop-only read after migration failure: %v, error %v", calls, err)
	}
}

func TestSpaceUpgradeReportsBoxReviewAndKeepsBuildInDebug(t *testing.T) {
	wire, _ := captureCLIRecords(t)
	oldView, oldWarning := callControllerView, diskWarningCall
	t.Cleanup(func() { callControllerView, diskWarningCall = oldView, oldWarning })
	stop := errors.New("stop after observing the box review")
	var calls []string
	callControllerView = func(_ context.Context, _ *spaceconfig.Bootstrap, req controller.Request, streams controller.ClientIO) error {
		calls = append(calls, req.Method)
		if req.Method == upgradeDeclarationsMethod {
			return json.NewEncoder(streams.Out).Encode(declarationUpgradeResult{})
		}
		if req.Method == chatMigrateMethod {
			_, err := io.WriteString(streams.Out, "false")
			return err
		}
		if req.Method == "chat.status" {
			_, err := io.WriteString(streams.Out, "{}")
			return err
		}
		return stop
	}
	diskWarningCall = func(context.Context, *spaceconfig.Bootstrap, controller.Request, controller.ClientIO) error {
		return stop
	}
	cmd := newSpaceUpgradeCmd()
	cmd.SetContext(t.Context())
	const bundle = "0123456789abcdef0123456789abcdef"
	err := finishSpaceUpgrade(cmd, &spaceconfig.Bootstrap{Name: "work", Bundle: bundle}, spaceUpgradeVMResult{})
	if !errors.Is(err, stop) || !slices.Equal(calls, []string{upgradeDeclarationsMethod, chatMigrateMethod, "chat.status", "box.inventory"}) {
		t.Fatalf("box review call sequence = %v, error %v", calls, err)
	}
	records := readCLIRecords(t, wire)
	if len(records) != 2 || records[0].Message != "Checking which boxes in work need action." ||
		!prettylog.Normal.Allows(records[0]) || records[1].Message != "Selected controller build "+bundle+" for space work" ||
		records[1].Level != slog.LevelDebug || prettylog.Normal.Allows(records[1]) {
		t.Fatalf("box review notices = %+v", records)
	}
}

// A stable refusal to remove the old chat box is reported before the pending
// record, the writer stop and the declaration withdrawal: ordinary chat,
// which refuses while a migration record exists, keeps working.
func TestChatUpgradeRefusesBeforeAnyEffectWhenOldBoxCannotBeRemoved(t *testing.T) {
	store, room, active := stoppedChatMigrationFixture(t)
	installChatMoveSeams(t, true)
	previousObserve, previousAdmit := observeMigrationBox, admitChatBoxRemoval
	t.Cleanup(func() { observeMigrationBox, admitChatBoxRemoval = previousObserve, previousAdmit })
	observeMigrationBox = func(context.Context, *container.Client, *managedchat.Room) (*container.Details, error) {
		return &container.Details{ID: strings.Repeat("b", 64), Name: room.Server.Name, Running: true}, nil
	}
	refusal := errors.New("native cleanup inventory exceeds bound")
	admitted := 0
	admitChatBoxRemoval = func(_ context.Context, _ *container.Client, _ *managedchat.Room, cid string) error {
		if cid != strings.Repeat("b", 64) {
			t.Fatal("admission was not bound to the observed container", cid)
		}
		admitted++
		return refusal
	}
	before, err := store.VerifiedManifest()
	if err != nil {
		t.Fatal(err)
	}
	changed, err := migrateChatRoom(t.Context(), "work", store, io.Discard)
	if changed != chatNotMoved || !errors.Is(err, refusal) || admitted != 1 {
		t.Fatalf("migration did not report the removal refusal first: changed=%v admitted=%d err=%v", changed, admitted, err)
	}
	if !strings.Contains(err.Error(), "was not started") || !strings.Contains(err.Error(), "Chat is unchanged") {
		t.Fatalf("refusal does not say what happened: %v", err)
	}
	if record, err := readChatMigration(store, room); err != nil || record != nil {
		t.Fatalf("a pending migration record was written: %v %v", record, err)
	}
	if _, err := os.Lstat(active); err != nil {
		t.Fatalf("the chat server declaration was withdrawn: %v", err)
	}
	after, err := store.VerifiedManifest()
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("the room manifest changed: %v", err)
	}
}

func TestChatMigrationRemovalFailureNamesTheResumeAction(t *testing.T) {
	cause := errors.New("native removal leftover check")
	err := describeChatBoxRemovalFailure("chat", cause)
	if !errors.Is(err, cause) || !strings.HasPrefix(err.Error(), "retiring the old chat box chat failed: ") || !strings.HasSuffix(err.Error(), "Chat stays unavailable until the migration finishes; after the cause is fixed, yoloctl space upgrade resumes it") {
		t.Fatalf("resume action: %v", err)
	}
	err = describeChatBoxRemovalFailure("chat", &openshell.RemovalInventoryBound{})
	if !strings.HasSuffix(err.Error(), "On this version it refuses the same way") {
		t.Fatalf("a stable size refusal does not say a retry refuses: %v", err)
	}
}

// A lost rm reply or an uncertain metadata result can follow a successful rm:
// the text must not say the old box survived.
func TestChatMigrationUncertainRemovalDoesNotClaimTheOldBoxRemains(t *testing.T) {
	uncertain := &openshell.NativeEffectsUncertain{Cause: errors.New("lost reply")}
	err := describeChatBoxRemovalFailure("chat", uncertain)
	if !errors.Is(err, uncertain) || !strings.HasPrefix(err.Error(), "the result of retiring the old chat box chat is unknown: ") {
		t.Fatalf("uncertain outcome: %v", err)
	}
	if strings.Contains(err.Error(), "was not removed") || strings.Contains(err.Error(), "failed") {
		t.Fatalf("uncertain outcome asserts a result: %v", err)
	}
	if !strings.HasSuffix(err.Error(), "after the cause is fixed, yoloctl space upgrade resumes it") {
		t.Fatalf("uncertain outcome lost the resume action: %v", err)
	}
}

// The admission checks the exact container the migration observed and will
// record, not whatever now carries the chat server's name.
func TestChatMigrationAdmissionIsBoundToTheObservedContainer(t *testing.T) {
	previous := prepareChatBoxRemoval
	t.Cleanup(func() { prepareChatBoxRemoval = previous })
	observed, replacement := strings.Repeat("a", 64), strings.Repeat("b", 64)
	closed := 0
	prepared := observed
	prepareChatBoxRemoval = func(context.Context, *container.Client, string) (chatBoxRemovalCheck, bool, error) {
		return fakeChatRemovalCheck{cid: prepared, closed: &closed}, true, nil
	}
	room := &managedchat.Room{}
	room.Server.Name = "chat"
	if err := admitMigratedChatBoxRemoval(t.Context(), nil, room, observed); err != nil || closed != 1 {
		t.Fatal("the observed container was not admitted", err, closed)
	}
	prepared = replacement
	if err := admitMigratedChatBoxRemoval(t.Context(), nil, room, observed); err == nil || !strings.Contains(err.Error(), "changed while it was checked") || closed != 2 {
		t.Fatal("a replacement container was admitted for the observed one", err, closed)
	}
}

// A replaced chat container stops a fresh migration before its pending
// record, the writer stop and the declaration withdrawal.
func TestChatUpgradeChangedOldBoxLeavesTheRoomUntouched(t *testing.T) {
	store, room, active := stoppedChatMigrationFixture(t)
	installChatMoveSeams(t, true)
	previousObserve, previousPrepare := observeMigrationBox, prepareChatBoxRemoval
	t.Cleanup(func() { observeMigrationBox, prepareChatBoxRemoval = previousObserve, previousPrepare })
	observeMigrationBox = func(context.Context, *container.Client, *managedchat.Room) (*container.Details, error) {
		return &container.Details{ID: strings.Repeat("a", 64), Name: room.Server.Name, Running: true}, nil
	}
	closed := 0
	prepareChatBoxRemoval = func(context.Context, *container.Client, string) (chatBoxRemovalCheck, bool, error) {
		return fakeChatRemovalCheck{cid: strings.Repeat("b", 64), closed: &closed}, true, nil
	}
	changed, err := migrateChatRoom(t.Context(), "work", store, io.Discard)
	if changed != chatNotMoved || err == nil || !strings.Contains(err.Error(), "changed while it was checked") || closed != 1 {
		t.Fatalf("a changed old box was not refused first: changed=%v closed=%d err=%v", changed, closed, err)
	}
	if record, err := readChatMigration(store, room); err != nil || record != nil {
		t.Fatalf("a pending migration record was written: %v %v", record, err)
	}
	if _, err := os.Lstat(active); err != nil {
		t.Fatalf("the chat server declaration was withdrawn: %v", err)
	}
}

// The resumed migration stopped the old box and withdrew its declaration
// itself: its text names space upgrade only, never box start or "not touched".
func TestChatMigrationRemovalTextCarriesNoBoxStageAdvice(t *testing.T) {
	for _, cause := range []error{
		&agentbox.RemovalAdmissionRefusal{Box: "chat", Err: errors.New("runtime folder entry refused")},
		errors.New("native removal leftover check"),
	} {
		got := describeChatBoxRemovalFailure("chat", cause).Error()
		for _, wrong := range []string{"box start", "box restart", "not touched", "was not removed"} {
			if strings.Contains(got, wrong) {
				t.Fatalf("chat migration text gives box advice %q: %s", wrong, got)
			}
		}
		if !strings.HasSuffix(got, "yoloctl space upgrade resumes it") {
			t.Fatalf("chat migration text lost its action: %s", got)
		}
	}
}

// An old chat box whose first start was cut has no current.json. The
// migration's admission is the same removal admission: an abandoned first
// start is admitted and removed like destroy does; any other shape refuses
// with what it found and the room is left untouched
// (bug-first-prepare-cut-box-stuck).
func TestChatUpgradeOldBoxWithoutCurrentJSONKeepsTheAdmissionRefusal(t *testing.T) {
	store, room, active := stoppedChatMigrationFixture(t)
	installChatMoveSeams(t, true)
	previousObserve, previousPrepare := observeMigrationBox, prepareChatBoxRemoval
	t.Cleanup(func() { observeMigrationBox, prepareChatBoxRemoval = previousObserve, previousPrepare })
	observeMigrationBox = func(context.Context, *container.Client, *managedchat.Room) (*container.Details, error) {
		return &container.Details{ID: strings.Repeat("a", 64), Name: room.Server.Name}, nil
	}
	missing := &agentbox.NoRuntimeSelection{Box: room.Server.Name, ContainerID: strings.Repeat("a", 64), Err: fs.ErrNotExist}
	refusal := &agentbox.RemovalAdmissionRefusal{Box: room.Server.Name, Err: fmt.Errorf("%w; it is not an interrupted first start: %w", missing, errors.New("its socket directory holds a session socket"))}
	prepareChatBoxRemoval = func(context.Context, *container.Client, string) (chatBoxRemovalCheck, bool, error) {
		return nil, true, refusal
	}
	changed, err := migrateChatRoom(t.Context(), "work", store, io.Discard)
	if changed != chatNotMoved || !errors.Is(err, refusal) || !strings.Contains(err.Error(), "has no current.json") {
		t.Fatal("the migration did not stop on the admission refusal", changed, err)
	}
	if record, err := readChatMigration(store, room); err != nil || record != nil {
		t.Fatalf("a pending migration record was written: %v %v", record, err)
	}
	if _, err := os.Lstat(active); err != nil {
		t.Fatalf("the chat server declaration was withdrawn: %v", err)
	}
}

func TestChatUpgradeProtectsEnrolledBoxBeforeDestroy(t *testing.T) {
	for _, provisional := range []bool{false, true} {
		name := "legacy"
		if provisional {
			name = "provisional"
		}
		t.Run(name, func(t *testing.T) {
			store, id, applied := destroyChatFixture(t)
			room := rewriteLegacyRoom(t, store, loadRoom(t, store))
			original, err := store.VerifiedManifest()
			if err != nil {
				t.Fatal(err)
			}
			record := &chatMigrationRecord{DiskID: room.DiskID, RoomID: room.ID, ServerID: room.Server.ID, Generation: room.Generation, OriginalManifest: original, ServiceMayRun: provisional}
			if err := writeChatMigration(store, room, record); err != nil {
				t.Fatal(err)
			}
			if provisional {
				promoteMigratedRoom(room, managedchat.ServerBackendVM)
				raw, err := room.Marshal()
				if err != nil {
					t.Fatal(err)
				}
				if err := safepath.WriteFile(store.Disk, layout.ChatManifest, raw, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err := checkChatDestroyMigration("worker", id); !errors.Is(err, legacychat.ErrRoom) || err.Error() != legacychat.Remedy("work") {
				t.Fatalf("enrolled box can be destroyed during migration: %v", err)
			}
			revokeDestroyedChatMember(t.Context(), "work", "worker", id, io.Discard)
			if got := loadRoom(t, store); got.Generation != room.Generation || len(*applied) != 0 {
				t.Fatal("post-destroy cleanup advanced the pending room")
			}
		})
	}
}

// The provisional marker is published through the real controller receipt
// path; a service that does not start leaves the move pending.
func TestChatUpgradeProvisionalMarkerWithRealControllerReceipt(t *testing.T) {
	store, _, active := stoppedChatMigrationFixture(t)
	seams := installChatMoveSeams(t, false)
	seams.ensureErr = errors.New("guest unit did not start")
	hello := controller.Hello{Protocol: controller.ProtocolVersion, Bundle: "fixture", Space: "work", Generation: "fixture"}
	key, err := controller.LoadRecoveryKey(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	server := controller.Server{Hello: hello, Receipts: controller.Receipts{Dir: t.TempDir()}, RecoveryKey: key, DiskID: store.DiskID, Operations: controllerOperations}
	server.Execute = func(ctx context.Context, _ controller.Principal, request controller.Request, streams controller.Streams) (int, error) {
		ctx = controller.WithEffectGate(ctx, streams.BeginEffects)
		ctx = controller.WithEffectRecorder(ctx, streams.RecordEvidence)
		if _, err := migrateChatRoom(ctx, request.Space, store, io.Discard); err != nil {
			return 1, err
		}
		return 0, nil
	}
	client, peer := net.Pipe()
	done := make(chan struct{})
	go func() { defer close(done); server.ServeConn(t.Context(), peer, controller.Principal{}) }()
	err = controller.Call(t.Context(), client, hello, controller.Request{ID: "test-migration-0123456789", Space: "work", Method: chatMigrateMethod}, controller.ClientIO{Out: io.Discard, Err: io.Discard})
	_ = client.Close()
	<-done
	room, loadErr := store.ReadManifestSnapshot()
	if loadErr != nil || room.Backend != managedchat.ServerBackendFirecracker {
		t.Fatalf("controller did not admit provisional publication: RPC %v, load %v", err, loadErr)
	}
	if _, err := os.Lstat(active); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("legacy declaration remains launchable: %v", err)
	}
	if err := agentbox.CheckChatMigration(store, room); !errors.Is(err, agentbox.ErrMigrationPending) {
		t.Fatalf("provisional marker was exposed as completed: %v", err)
	}
}

type fakeChatRemovalCheck struct {
	cid    string
	closed *int
}

func (f fakeChatRemovalCheck) ContainerID() string { return f.cid }
func (f fakeChatRemovalCheck) Close() error        { (*f.closed)++; return nil }

// The move checks the selected VM before its first record or stop: an
// unsupported reader for a saved 8 MiB cap, a failed unit probe and a
// competing service unit each leave a running old server, its declaration
// and the room as they were.
func TestChatUpgradeChecksTheSelectedServiceBeforeAnyEffect(t *testing.T) {
	unsupported := fmt.Errorf("the Firecracker guest cannot read 8 MiB chat files; run yoloctl space recreate work --update-vm-image")
	probe := errors.New("fixture unit probe failed")
	for _, tc := range []struct {
		name   string
		limit  bool
		unit   vmwire.UnitProcess
		probe  error
		reader error
		want   string
	}{
		{"unsupported reader", true, vmwire.UnitProcess{State: "inactive"}, nil, unsupported, unsupported.Error()},
		{"failed probe", false, vmwire.UnitProcess{}, probe, nil, probe.Error()},
		{"competing unit", false, vmwire.UnitProcess{State: "active", PID: 42}, nil, nil,
			"the chat service unit is active before the room moved; inspect it before running yoloctl space upgrade work again"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, room, active := stoppedChatMigrationFixture(t)
			if tc.limit {
				room.ArtifactMaxBytes = vmwire.ChatArtifactLimit
				room = rewriteLegacyRoom(t, store, room)
			}
			seams := installChatMoveSeams(t, true)
			readers := 0
			observeEnsureChatService = func(_ context.Context, _ *container.Client, target *managedchat.Room) (vmwire.UnitProcess, error) {
				if target.Backend != managedchat.ServerBackendVM || target.ID != room.ID {
					t.Fatalf("probed the wrong service: %+v", target)
				}
				return tc.unit, tc.probe
			}
			requireMigratedChatReader = func(context.Context, *container.Client) error {
				readers++
				return tc.reader
			}
			previousObserve, previousAdmit, previousStop := observeMigrationBox, admitChatBoxRemoval, stopMigratedChatBox
			t.Cleanup(func() {
				observeMigrationBox, admitChatBoxRemoval, stopMigratedChatBox = previousObserve, previousAdmit, previousStop
			})
			observeMigrationBox = func(context.Context, *container.Client, *managedchat.Room) (*container.Details, error) {
				return &container.Details{ID: strings.Repeat("b", 64), Name: room.Server.Name, Running: true}, nil
			}
			var admitted, stops int
			admitChatBoxRemoval = func(context.Context, *container.Client, *managedchat.Room, string) error {
				admitted++
				return nil
			}
			stopMigratedChatBox = func(context.Context, *container.Client, string, string, io.Writer, bool, bool, bool) error {
				stops++
				return nil
			}
			manifest, err := store.VerifiedManifest()
			if err != nil {
				t.Fatal(err)
			}
			declaration, err := os.ReadFile(active)
			if err != nil {
				t.Fatal(err)
			}
			move, err := migrateChatRoom(effectCtx(t), "work", store, io.Discard)
			if move != chatNotMoved || err == nil || err.Error() != tc.want {
				t.Fatalf("move = %v, %v", move, err)
			}
			if wantReaders := map[bool]int{true: 1}[tc.limit]; readers != wantReaders || admitted != 0 || stops != 0 || len(seams.ensured) != 0 {
				t.Fatalf("readers %d, admissions %d, stops %d, service starts %v", readers, admitted, stops, seams.ensured)
			}
			if record, err := readChatMigration(store, room); err != nil || record != nil {
				t.Fatalf("a move record was written: %v %v", record != nil, err)
			}
			if got, err := os.ReadFile(active); err != nil || !bytes.Equal(got, declaration) {
				t.Fatalf("the old declaration was withdrawn: %v", err)
			}
			if got, err := store.VerifiedManifest(); err != nil || !bytes.Equal(got, manifest) {
				t.Fatalf("the room changed: %v", err)
			}
		})
	}
}

// diskTree records every path under root with its mode and file bytes,
// except the stable lock files that any locked read creates.
func diskTree(t *testing.T, root string) map[string]string {
	t.Helper()
	tree := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.HasSuffix(path, ".lock") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		entry := info.Mode().String()
		if info.Mode().IsRegular() {
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			entry += " " + string(raw)
		}
		tree[strings.TrimPrefix(path, root)] = entry
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

// A dormant reservation changes nothing on the disk until the move is
// admitted with its selected service: a manifest-only reservation whose
// admission is refused, and a declared one whose selection fails.
func TestChatUpgradeDormantReservationChangesNothingBeforeAdmission(t *testing.T) {
	refused := errors.New("fixture admission refused")
	selection := errors.New("fixture media probe failed")
	for _, tc := range []struct {
		name     string
		declared bool
		gate     error
		probe    error
		want     error
	}{
		{"manifest-only reservation, admission refused", false, refused, nil, refused},
		{"declared reservation, selection failed", true, nil, selection, selection},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			dir := t.TempDir()
			const runtime = "#!/bin/sh\ncase \"$*\" in *'nerdctl inspect --type container chat') echo '1 errors: [no such object chat]' >&2; exit 1;; *) exit 97;; esac\n"
			if err := os.WriteFile(filepath.Join(dir, "limactl"), []byte(runtime), 0755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			store, inventory := roomRuntimeFixture(t)
			reserved, err := store.EnsureBackend("", "person", inventory, managedchat.ServerBackendVM)
			if err != nil {
				t.Fatal(err)
			}
			room := rewriteLegacyRoom(t, store, reserved)
			if tc.declared {
				cfg := agentbox.Config{Name: room.Server.Name, ID: room.Server.ID, Space: "work", Agent: "none", Account: "none", Image: defaultAgentboxImage, Workdir: agentbox.NewEphemeralWorkdir(), Features: []string{"yolo.chat.skill"}, SessionCommand: agentbox.ChatServerCommand()}
				if err := cfg.Save(); err != nil {
					t.Fatal(err)
				}
			}
			// The declarations directory exists on a native disk.
			declarations, err := layout.BoxPath("work", room.Server.Name)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Dir(declarations), 0o700); err != nil {
				t.Fatal(err)
			}
			base, _ := layout.ChatRoomRelative(room.ID)
			if err := os.RemoveAll(filepath.Join(store.Disk, base)); err != nil {
				t.Fatal(err)
			}
			seams := installChatMoveSeams(t, true)
			if tc.probe != nil {
				portableChatSupported = func(context.Context, *container.Client) (bool, error) { return false, tc.probe }
			}
			gates := 0
			ctx := controller.WithEffectGate(t.Context(), func(context.Context, controller.EffectIntent) error {
				gates++
				return tc.gate
			})
			disk, config := diskTree(t, store.Disk), diskTree(t, os.Getenv("XDG_CONFIG_HOME"))
			move, err := migrateChatRoom(ctx, "work", store, io.Discard)
			if move != chatNotMoved || !errors.Is(err, tc.want) || len(seams.ensured) != 0 {
				t.Fatalf("dormant move = %v, %v, started %v", move, err, seams.ensured)
			}
			if wantGates := map[bool]int{true: 1}[tc.gate != nil]; gates != wantGates {
				t.Fatalf("admissions %d", gates)
			}
			if got := diskTree(t, store.Disk); !maps.Equal(got, disk) {
				t.Fatalf("the native disk changed:\nbefore %v\nafter  %v", disk, got)
			}
			if got := diskTree(t, os.Getenv("XDG_CONFIG_HOME")); !maps.Equal(got, config) {
				t.Fatalf("the declarations changed:\nbefore %v\nafter  %v", config, got)
			}
		})
	}
}
