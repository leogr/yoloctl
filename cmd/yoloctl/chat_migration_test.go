package main

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/openshell"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/vmservice"
	"github.com/leogr/yoloctl/pkg/prettylog"
)

func TestChatUpgradeProbesPendingServiceBeforeDeclaringCompletion(t *testing.T) {
	store, inventory := roomRuntimeFixture(t)
	room, err := ensureManagedRoom(store, chatRuntimeRequest{DefaultHuman: "person"}, inventory)
	if err != nil {
		t.Fatal(err)
	}
	old, err := store.VerifiedManifest()
	if err != nil {
		t.Fatal(err)
	}
	probes := 0
	capability := chatServiceSupported
	t.Cleanup(func() { chatServiceSupported = capability })
	chatServiceSupported = func(context.Context, *container.Client) error {
		probes++
		return vmservice.ErrChatServiceUnsupported
	}
	if changed, err := migrateChatRoom(t.Context(), "work", store, io.Discard); changed || err != nil || probes != 1 {
		t.Fatalf("unsupported legacy room was changed: %v, %v, probes %d", changed, err, probes)
	}
	room.Channels = room.ChannelCatalog()
	room.Schema = 2
	room.Backend = managedchat.ServerBackendFirecracker
	raw, err := room.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if err := safepath.WriteFile(store.Disk, layout.ChatManifest, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if changed, err := migrateChatRoom(t.Context(), "work", store, io.Discard); changed || err != nil || probes != 1 {
		t.Fatalf("committed room incurred a migration effect: %v, %v, probes %d", changed, err, probes)
	}
	record := &chatMigrationRecord{DiskID: room.DiskID, RoomID: room.ID, ServerID: room.Server.ID, Generation: room.Generation, OriginalManifest: old, ServiceMayRun: true}
	if err := writeChatMigration(store, room, record); err != nil {
		t.Fatal(err)
	}
	if changed, err := migrateChatRoom(t.Context(), "work", store, io.Discard); changed || !errors.Is(err, vmservice.ErrChatServiceUnsupported) || probes != 2 {
		t.Fatalf("provisional marker skipped recovery: %v, %v, probes %d", changed, err, probes)
	}
	if _, err := openManagedChatConnection(t.Context(), "work", store); !errors.Is(err, agentbox.ErrMigrationPending) {
		t.Fatalf("ordinary stream opened a provisional backend: %v", err)
	}
	if err := agentbox.CheckChatMigration(store, room); !errors.Is(err, agentbox.ErrMigrationPending) {
		t.Fatalf("ordinary box acquired the provisional server projection: %v", err)
	}
}

func TestChatUpgradeColdBackupIncludesSQLiteSidecarsAndArtifacts(t *testing.T) {
	store, inventory := roomRuntimeFixture(t)
	room, err := ensureManagedRoom(store, chatRuntimeRequest{DefaultHuman: "person"}, inventory)
	if err != nil {
		t.Fatal(err)
	}
	base, _ := layout.ChatRoomRelative(room.ID)
	want := map[string]string{"airc.sqlite3": "database", "airc.sqlite3-wal": "uncheckpointed rows", "artifacts/item": "attachment"}
	for name, data := range want {
		if err := safepath.WriteFile(store.Disk, filepath.Join(base, "server/data", name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := backupMigrationChat(t.Context(), store, room); err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(store.Disk, base, chatMigrationBackupFile)
	before, err := os.Stat(backup)
	if err != nil {
		t.Fatal(err)
	}
	if err := backupMigrationChat(t.Context(), store, room); err != nil {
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

func TestSpaceUpgradeStopsBeforeBoxPlanWhenChatMigrationFails(t *testing.T) {
	original := callControllerView
	t.Cleanup(func() { callControllerView = original })
	failure := errors.New("test migration failure")
	calls := 0
	callControllerView = func(_ context.Context, _ *spaceconfig.Bootstrap, req controller.Request, _ controller.ClientIO) error {
		calls++
		if req.Method != chatMigrateMethod || req.Space != "work" || len(req.Args) != 0 || len(req.Flags) != 0 || len(req.Payload) != 0 {
			t.Fatalf("unexpected first upgrade request: %#v", req)
		}
		return failure
	}
	cmd := newSpaceUpgradeCmd()
	cmd.SetContext(t.Context())
	err := finishSpaceUpgrade(cmd, &spaceconfig.Bootstrap{Name: "work"}, spaceUpgradeVMResult{})
	if calls != 1 || !errors.Is(err, failure) {
		t.Fatalf("upgrade continued after failed migration: %d calls, error %v", calls, err)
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
		if req.Method == chatMigrateMethod {
			_, err := io.WriteString(streams.Out, "false")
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
	if !errors.Is(err, stop) || !slices.Equal(calls, []string{chatMigrateMethod, "box.inventory"}) {
		t.Fatalf("box review call sequence = %v, error %v", calls, err)
	}
	records := readCLIRecords(t, wire)
	if len(records) != 2 || records[0].Message != "Checking which boxes in work need action." ||
		!prettylog.Normal.Allows(records[0]) || records[1].Message != "Selected controller build "+bundle+" for space work" ||
		records[1].Level != slog.LevelDebug || prettylog.Normal.Allows(records[1]) {
		t.Fatalf("box review notices = %+v", records)
	}
}

func stoppedChatMigrationFixture(t *testing.T) (managedchat.Store, *managedchat.Room, string) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir := t.TempDir()
	const runtime = "#!/bin/sh\ncase \"$*\" in *'nerdctl inspect chat') echo '1 errors: [no such object chat]' >&2; exit 1;; *) exit 97;; esac\n"
	if err := os.WriteFile(filepath.Join(dir, "limactl"), []byte(runtime), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	store, inventory := roomRuntimeFixture(t)
	room, err := ensureManagedRoom(store, chatRuntimeRequest{DefaultHuman: "person"}, inventory)
	if err != nil {
		t.Fatal(err)
	}
	cfg := agentbox.Config{Name: room.Server.Name, ID: room.Server.ID, Space: "work", Agent: "none", Account: "none", Image: defaultAgentboxImage, Workdir: agentbox.NewEphemeralWorkdir(room.Server.Name), Features: []string{"yolo.chat.skill"}, SessionCommand: managedServerArgv()}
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
	previous := chatServiceSupported
	t.Cleanup(func() { chatServiceSupported = previous })
	chatServiceSupported = func(context.Context, *container.Client) error { return nil }
	return store, room, active
}

func TestChatUpgradeProvisionalMarkerWithRealControllerReceipt(t *testing.T) {
	store, _, active := stoppedChatMigrationFixture(t)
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

func TestChatUpgradeRestoresLegacyRouteOnMarkerWriteFailure(t *testing.T) {
	store, room, active := stoppedChatMigrationFixture(t)
	previous := writeMigratingChatManifest
	t.Cleanup(func() { writeMigratingChatManifest = previous })
	writeMigratingChatManifest = func(string, string, []byte, os.FileMode) error { return os.ErrPermission }
	ctx := controller.WithEffectGate(t.Context(), func(context.Context, controller.EffectIntent) error { return nil })
	if changed, err := migrateChatRoom(ctx, "work", store, io.Discard); changed || !errors.Is(err, os.ErrPermission) {
		t.Fatalf("expected marker failure, got %v, %v", changed, err)
	}
	got, err := store.ReadManifestSnapshot()
	if err != nil || got.Backend != "" {
		t.Fatalf("legacy manifest was not retained: %v", err)
	}
	if _, err := os.Stat(active); err != nil {
		t.Fatalf("old declaration was not restored: %v", err)
	}
	if record, err := readChatMigration(store, room); record != nil || err != nil {
		t.Fatalf("completed recovery left a pending record: %v, %v", record != nil, err)
	}
}

func TestChatUpgradeKeepsRecordWhenOldWriterIsMissingOnRestore(t *testing.T) {
	store, room, active := stoppedChatMigrationFixture(t)
	raw, err := store.VerifiedManifest()
	if err != nil {
		t.Fatal(err)
	}
	record := &chatMigrationRecord{DiskID: room.DiskID, RoomID: room.ID, ServerID: room.Server.ID, Generation: room.Generation, OriginalManifest: raw, WasRunning: true, ContainerID: strings.Repeat("a", 64)}
	if err := writeChatMigration(store, room, record); err != nil {
		t.Fatal(err)
	}
	base, _ := layout.ChatRoomRelative(room.ID)
	if err := rollbackChatBackupFailure(t.Context(), container.New("work"), store, room, record, active, filepath.Join(store.Disk, base, chatMigrationBoxFile)); err == nil {
		t.Fatal("restore lost the previous writer without reporting it")
	}
	saved, err := readChatMigration(store, room)
	if err != nil || saved == nil || !saved.WasRunning || saved.ContainerID != record.ContainerID {
		t.Fatalf("failed restore lost the recovery record: %v", err)
	}
}

func TestChatUpgradeLeavesDormantRoomDormant(t *testing.T) {
	store, inventory := roomRuntimeFixture(t)
	if _, err := store.Ensure("", "person", inventory); err != nil {
		t.Fatal(err)
	}
	previous := chatServiceSupported
	t.Cleanup(func() { chatServiceSupported = previous })
	chatServiceSupported = func(context.Context, *container.Client) error {
		t.Fatal("upgrade probed the VM for a dormant room")
		return nil
	}
	if changed, err := migrateChatRoom(t.Context(), "work", store, io.Discard); changed || err != nil {
		t.Fatalf("dormant room interrupted upgrade: %v, %v", changed, err)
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
			room := loadRoom(t, store)
			original, err := store.VerifiedManifest()
			if err != nil {
				t.Fatal(err)
			}
			record := &chatMigrationRecord{DiskID: room.DiskID, RoomID: room.ID, ServerID: room.Server.ID, Generation: room.Generation, OriginalManifest: original, ServiceMayRun: provisional}
			if err := writeChatMigration(store, room, record); err != nil {
				t.Fatal(err)
			}
			if provisional {
				promoteMigratedRoom(room)
				raw, err := room.Marshal()
				if err != nil {
					t.Fatal(err)
				}
				if err := safepath.WriteFile(store.Disk, layout.ChatManifest, raw, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err := checkChatDestroyMigration("worker", id, false); !errors.Is(err, agentbox.ErrMigrationPending) {
				t.Fatalf("enrolled box can be destroyed during migration: %v", err)
			}
			if err := checkChatDestroyMigration("worker", id, true); err != nil {
				t.Fatalf("runtime-only removal would not revoke the member: %v", err)
			}
			revokeDestroyedChatMember(t.Context(), "work", "worker", id, io.Discard)
			if got := loadRoom(t, store); got.Generation != room.Generation || len(*applied) != 0 {
				t.Fatal("post-destroy cleanup advanced the pending room")
			}
		})
	}
}

func TestChatUpgradeRequiresExplicitRetryAfterResumedRollback(t *testing.T) {
	store, room, active := stoppedChatMigrationFixture(t)
	raw, err := store.VerifiedManifest()
	if err != nil {
		t.Fatal(err)
	}
	record := &chatMigrationRecord{DiskID: room.DiskID, RoomID: room.ID, ServerID: room.Server.ID, Generation: room.Generation, OriginalManifest: raw, Restoring: true}
	base, _ := layout.ChatRoomRelative(room.ID)
	withdrawn := filepath.Join(store.Disk, base, chatMigrationBoxFile)
	if err := writeChatMigration(store, room, record); err != nil {
		t.Fatal(err)
	}
	if err := withdrawChatDeclaration(active, withdrawn); err != nil {
		t.Fatal(err)
	}
	ctx := controller.WithEffectGate(t.Context(), func(context.Context, controller.EffectIntent) error { return nil })
	if changed, err := migrateChatRoom(ctx, "work", store, io.Discard); changed || err == nil || !strings.Contains(err.Error(), "run space upgrade again") {
		t.Fatalf("resumed rollback reported migration success: %v, %v", changed, err)
	}
	if _, err := os.Stat(active); err != nil {
		t.Fatalf("legacy declaration was not restored: %v", err)
	}
	if err := agentbox.CheckChatMigration(store, room); err != nil {
		t.Fatalf("verified rollback retained its pending fence: %v", err)
	}
}

// A stable refusal to remove the old chat box is reported before the pending
// record, the writer stop and the declaration withdrawal: ordinary chat,
// which refuses while a migration record exists, keeps working.
func TestChatUpgradeRefusesBeforeAnyEffectWhenOldBoxCannotBeRemoved(t *testing.T) {
	store, room, active := stoppedChatMigrationFixture(t)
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
	if changed || !errors.Is(err, refusal) || admitted != 1 {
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

type fakeChatRemovalCheck struct {
	cid    string
	closed *int
}

func (f fakeChatRemovalCheck) ContainerID() string { return f.cid }
func (f fakeChatRemovalCheck) Close() error        { (*f.closed)++; return nil }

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
	if changed || err == nil || !strings.Contains(err.Error(), "changed while it was checked") || closed != 1 {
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
	if changed || !errors.Is(err, refusal) || !strings.Contains(err.Error(), "has no current.json") {
		t.Fatal("the migration did not stop on the admission refusal", changed, err)
	}
	if record, err := readChatMigration(store, room); err != nil || record != nil {
		t.Fatalf("a pending migration record was written: %v %v", record, err)
	}
	if _, err := os.Lstat(active); err != nil {
		t.Fatalf("the chat server declaration was withdrawn: %v", err)
	}
}
