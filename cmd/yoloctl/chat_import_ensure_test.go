package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/spaceenv"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"gopkg.in/yaml.v3"
)

func TestChatEnsurePreparesImportedLegacyRoom(t *testing.T) {
	if os.Getenv("YOLOCTL_TEST_CHAT_IMPORT_ENSURE") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestChatEnsurePreparesImportedLegacyRoom$", "-test.v")
		cmd.Env = append(os.Environ(), "YOLOCTL_TEST_CHAT_IMPORT_ENSURE=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("native import fixture: %v\n%s", err, out)
		}
		return
	}

	source, inventory := roomRuntimeFixture(t)
	original, err := ensureManagedRoom(source, chatRuntimeRequest{Human: "person"}, inventory)
	if err != nil {
		t.Fatal(err)
	}
	store, _ := roomRuntimeFixture(t)
	if store.UID == 0 {
		store.UID = 1000
	}
	if store.GID == 0 {
		store.GID = 1000
	}
	imported, err := original.Reidentify(store.DiskID)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Prepare(imported); err != nil {
		t.Fatal(err)
	}
	raw, err := imported.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	write := func(path string, data []byte, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(path, data, mode); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(store.Disk, layout.ChatManifest), raw, 0600)
	originalManifest := raw
	relative, err := layout.ChatRoomRelative(imported.ID)
	if err != nil {
		t.Fatal(err)
	}
	roomRoot := filepath.Join(store.Disk, relative)
	historyPath := filepath.Join(roomRoot, "server", "data", "history.sqlite")
	history := []byte("retained chat history")
	write(historyPath, history, 0600)
	member, err := layout.ChatMemberRelative(imported.ID, imported.Human.ID)
	if err != nil {
		t.Fatal(err)
	}
	read := func(path string) []byte {
		t.Helper()
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	tokenPath := filepath.Join(store.Disk, member, "token")
	originalToken := read(tokenPath)

	work := t.TempDir()
	if err := spaceenv.Configure(spaceenv.Context{
		Schema: 1, Space: "work", DiskID: store.DiskID, DiskUUID: "fixture", DiskMount: store.Disk,
		ConfigDir: filepath.Join(store.Disk, "config"), CatalogDir: spaceenv.CatalogRoot,
		HostConfigRoot: filepath.Join(store.Disk, "host"), UID: store.UID, GID: store.GID,
		Bundle: "fixture", Generation: "fixture", Mounts: []spaceenv.Mount{{Source: work, Writable: true}},
	}); err != nil {
		t.Fatal(err)
	}
	spaceenv.UseCatalogSnapshot(filepath.Join(store.Disk, "catalogs"))
	if err := (&spaceconfig.Config{Name: "work", DefaultAccount: "personal", AccountDiskID: store.DiskID,
		AccountDiskUUID: "fixture", DefaultWorkdir: work, Mounts: []spaceconfig.Mount{{Source: work, Writable: true}}}).Save(); err != nil {
		t.Fatal(err)
	}
	cfg := &agentbox.Config{SchemaVersion: agentbox.SchemaVersion, Name: imported.Server.Name, ID: imported.Server.ID,
		Space: "work", Agent: "none", Account: "none", Image: defaultAgentboxImage,
		Workdir: agentbox.NewEphemeralWorkdir(imported.Server.Name), Features: []string{"yolo.chat.skill"}, SessionCommand: managedServerArgv()}
	declaration, err := layout.BoxPath(cfg.Space, cfg.Name)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(declaration), 0700); err != nil {
		t.Fatal(err)
	}
	raw, err = yaml.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	write(declaration, raw, 0600)

	// Match an import: the reservation and box declaration exist, the native
	// credentials have been generated, and the engine has no server container.
	bin := t.TempDir()
	write(filepath.Join(bin, "nerdctl"), []byte("#!/bin/sh\ncase \"$1\" in ps) exit 0;; *) echo unexpected-container-command >&2; exit 97;; esac\n"), 0700)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	resolver := boxstate.Resolver{
		ListSpaces: func(context.Context) ([]vmhost.Instance, error) {
			return []vmhost.Instance{{Name: cfg.Space, Status: "Running"}}, nil
		},
		ListContainers: func(context.Context, string) ([]container.Container, error) { return nil, nil },
	}
	boxes, err := resolver.ResolveSpace(t.Context(), cfg.Space, boxstate.RuntimeInventory)
	if err != nil {
		t.Fatal(err)
	}
	inventory, err = chatInventory(boxes)
	if err != nil {
		t.Fatal(err)
	}

	f := newNativeWorkerImageFixture(t)
	f.state.enabled, f.state.imagesEnabled = true, true
	desiredChecks := 0
	f.state.call = func(ctx context.Context, request controller.ImageRequest) (controller.ImageReply, error) {
		if request.Action == "check-desired" {
			desiredChecks++
			return controller.ImageReply{}, nil
		}
		return f.call(ctx, request)
	}
	// Reject a foreign owner and an existing server before touching the image
	// planner or publishing Prepared.
	warmCtx := context.WithValue(t.Context(), warmKey{}, f.state)
	expectRefusal := func(boxes []boxstate.Box, want string) {
		t.Helper()
		inventory, err := chatInventory(boxes)
		if err != nil {
			t.Fatal(err)
		}
		err = warmChatServer(warmCtx, cfg.Space, store, chatRuntimeRequest{}, boxes, inventory)
		if err == nil || !strings.Contains(err.Error(), want) || desiredChecks != 0 ||
			!bytes.Equal(read(filepath.Join(store.Disk, layout.ChatManifest)), originalManifest) {
			t.Fatalf("expected %q without image planning or room changes: got %v, desired checks %d", want, err, desiredChecks)
		}
	}
	ownerPath := filepath.Join(roomRoot, "owner.json")
	owner := read(ownerPath)
	write(ownerPath, []byte("{}"), 0600)
	expectRefusal(boxes, "managed chat native ownership marker mismatch")
	write(ownerPath, owner, 0600)
	existing := boxes[0]
	existing.Runtime = boxstate.RuntimeStopped
	existing.Container = &container.Container{Name: cfg.Name, Status: "Exited (0)"}
	expectRefusal([]boxstate.Box{existing}, "managed chat storage is not prepared")

	afterPrepare := errors.New("fixture reached verified chat projection after preparing the room")
	effects := 0
	ctx := controller.WithEffectGate(t.Context(), func(context.Context, controller.EffectIntent) error {
		effects++
		got, err := store.Load()
		if err != nil || got.Prepared || len(f.recipes) != 1 {
			t.Fatalf("ensure entered effects before retaining the image or after changing the room: room=%v recipes=%d err=%v", got, len(f.recipes), err)
		}
		f.state.applied = true
		return nil
	})
	req := controller.Request{Method: "chat.ensure", Space: cfg.Space}
	err = runPreparedControllerWorker(ctx, controller.WorkerInput{Request: req}, f.state, func(ctx context.Context, _ controller.WorkerInput) error {
		f.executing = true
		defer func() { f.executing = false }()
		if err := warmChatServer(ctx, cfg.Space, store, chatRuntimeRequest{}, boxes, inventory); err != nil {
			return err
		}
		if err := controller.BeginEffects(ctx); err != nil {
			return err
		}
		if _, err := ensureManagedRoom(store, chatRuntimeRequest{}, inventory); err != nil {
			return err
		}
		if _, err := agentbox.ComposePolicy(cfg); err != nil {
			return err
		}
		return afterPrepare
	})
	if !errors.Is(err, afterPrepare) || effects != 1 {
		t.Fatalf("chat ensure failed to prepare the imported room: effects=%d err=%v", effects, err)
	}
	room, err := store.Load()
	if err != nil || !room.Prepared || room.ID != imported.ID || room.Server != imported.Server ||
		room.Human != imported.Human || room.Generation != imported.Generation ||
		!bytes.Equal(read(historyPath), history) || !bytes.Equal(read(tokenPath), originalToken) {
		t.Fatalf("ensure did not keep the verified imported identities: room=%v err=%v", room, err)
	}
}
