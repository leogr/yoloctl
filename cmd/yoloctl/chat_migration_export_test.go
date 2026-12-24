package main

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/leogr/yoloctl/internal/account"
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/spacearchive"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/strictyaml"
	"github.com/leogr/yoloctl/internal/vmwire"
	"gopkg.in/yaml.v3"
)

func TestChatUpgradeMovesServerBoxDataBeforeExport(t *testing.T) {
	const child = "YOLOCTL_TEST_CHAT_MIGRATION_EXPORT"
	if os.Getenv(child) != "1" {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestChatUpgradeMovesServerBoxDataBeforeExport$", "-test.v")
		cmd.Env = append(os.Environ(), child+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("migration and export fixture: %v\n%s", err, out)
		}
		return
	}
	const space, accountName = "work", "trial"
	disk := t.TempDir()
	uid, gid := os.Geteuid(), os.Getegid()
	if uid == 0 {
		uid = 1000
	}
	if gid == 0 {
		gid = 1000
	}
	cfg, err := spaceconfig.New(space, t.TempDir(), accountName)
	if err != nil {
		t.Fatal(err)
	}
	cfg.AccountDiskUUID = "fixture"
	boot, settings, err := spaceconfig.Split(cfg, uid, gid, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	acct, err := yaml.Marshal(account.New(space, accountName))
	if err != nil {
		t.Fatal(err)
	}
	bundle := controller.StoreBundle{Schema: 1, Settings: *settings, Accounts: map[string][]byte{accountName: acct}}
	if _, err := controller.PublishStore(disk, boot, bundle); err != nil {
		t.Fatal(err)
	}
	if err := safepath.PrivateDirectory(disk, "account-state", os.Geteuid(), os.Getegid()); err != nil {
		t.Fatal(err)
	}
	if err := spaceenv.Configure(spaceenv.Context{
		Schema: 1, Space: space, DiskID: boot.DiskID, DiskUUID: boot.DiskUUID, DiskMount: disk,
		ConfigDir: filepath.Join(disk, "config"), CatalogDir: spaceenv.CatalogRoot,
		HostConfigRoot: filepath.Join(disk, "host"), UID: uid, GID: gid,
		Bundle: "fixture", Generation: boot.Generation, ServiceManager: "microvm",
	}); err != nil {
		t.Fatal(err)
	}
	store := managedchat.Store{Space: space, Disk: disk, DiskID: boot.DiskID, UID: uid, GID: gid}
	inventory := managedchat.Inventory{Complete: true, Declarations: map[string]string{}, Runtime: map[string]bool{}}
	room := legacyManagedRoom(t, store, chatRuntimeRequest{DefaultHuman: "person"}, inventory)
	writeLegacyServerDeclaration(t, space, room)
	base, err := layout.ChatRoomRelative(room.ID)
	if err != nil {
		t.Fatal(err)
	}
	serverData, err := layout.BoxDataRelative(room.Server.Name)
	if err != nil {
		t.Fatal(err)
	}
	const database = "fixture room history"
	const sample = "ordinary data on the old box"
	for rel, data := range map[string]string{
		filepath.Join(base, "server/data/airc.sqlite3"):                     database,
		filepath.Join(serverData, managedchat.ClientDataFolder, "sentinel"): sample,
	} {
		if err := safepath.WriteFile(disk, rel, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	bin := t.TempDir()
	const nerdctl = "#!/bin/sh\nif [ \"$*\" = 'inspect --type container chat' ]; then echo '1 errors: [no such object chat]' >&2; exit 1; fi\nexit 97\n"
	if err := os.WriteFile(filepath.Join(bin, "nerdctl"), []byte(nerdctl), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	ctx := controller.WithEffectGate(t.Context(), func(context.Context, controller.EffectIntent) error { return nil })
	portableChatSupported = func(context.Context, *container.Client) (bool, error) { return true, nil }
	observeEnsureChatService = func(context.Context, *container.Client, *managedchat.Room) (vmwire.UnitProcess, error) {
		return vmwire.UnitProcess{State: "inactive"}, nil
	}
	ensureMigratedChatService = func(context.Context, string, managedchat.Store, *managedchat.Room, []boxstate.Box) error {
		return nil
	}
	verified := 0
	verifyMigratedChatFn = func(_ context.Context, _ string, _ managedchat.Store, r *managedchat.Room, _ io.Writer) error {
		verified++
		if !r.Backend.IsService() || r.ID != room.ID {
			t.Fatalf("wrong replacement service: %v", r.Server)
		}
		if _, err := os.Stat(filepath.Join(disk, serverData)); err != nil {
			t.Fatalf("old box data retired before the replacement was verified: %v", err)
		}
		return nil
	}

	assertExport := func() {
		t.Helper()
		var out bytes.Buffer
		if err := spacearchive.WriteState(ctx, &out, disk, boot); err != nil {
			t.Fatalf("export after server move: %v", err)
		}
		tarReader := tar.NewReader(&out)
		found := false
		for {
			h, err := tarReader.Next()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			if h.Name == "chat/"+room.ID+"/data/airc.sqlite3" {
				raw, err := io.ReadAll(tarReader)
				if err != nil || string(raw) != database {
					t.Fatalf("export lost the service history: %v", err)
				}
				found = true
			}
		}
		if !found {
			t.Fatal("export omitted the moved room's database")
		}
	}
	assertRetired := func() {
		t.Helper()
		if _, err := os.Lstat(filepath.Join(disk, serverData)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("server box-data root was left active: %v", err)
		}
		saved := filepath.Join(disk, base, chatMigrationBoxData, managedchat.ClientDataFolder, "sentinel")
		if raw, err := os.ReadFile(saved); err != nil || string(raw) != sample {
			t.Fatalf("retirement lost ordinary server box data: %v", err)
		}
	}

	if moved, err := migrateChatRoom(ctx, space, store, io.Discard); err != nil || moved != chatMovedRoom || verified != 1 {
		t.Fatalf("room move failed: %v, %v", moved, err)
	}
	movedRoom, err := store.Load()
	if err != nil || movedRoom.Server != room.Server || movedRoom.ID != room.ID || !movedRoom.Backend.IsService() {
		t.Fatalf("room identity changed after migration: %v", err)
	}
	if err := agentbox.CheckChatMigration(store, movedRoom); err != nil {
		t.Fatalf("room move did not complete: %v", err)
	}
	assertExport()
	assertRetired()

	// Recreate the state left behind by a build that completed the move but
	// kept the old box-data root. The withdrawn declaration proves its owner.
	if err := os.Rename(filepath.Join(disk, base, chatMigrationBoxData), filepath.Join(disk, serverData)); err != nil {
		t.Fatal(err)
	}
	if moved, err := migrateChatRoom(ctx, space, store, io.Discard); err != nil || moved != chatNotMoved || verified != 1 {
		t.Fatalf("could not retire data from an already moved room: %v, %v", moved, err)
	}
	assertExport()
	assertRetired()
}

// writeLegacyServerDeclaration writes the old server box's declaration as an
// earlier release saved it. This release never saves it again.
func writeLegacyServerDeclaration(t *testing.T, space string, room *managedchat.Room) string {
	t.Helper()
	cfg := &agentbox.Config{SchemaVersion: agentbox.SchemaVersion, Name: room.Server.Name, ID: room.Server.ID, Space: space, Agent: "none", Account: "none",
		Image: defaultAgentboxImage, Workdir: agentbox.NewEphemeralWorkdir(), Features: []string{"yolo.chat.skill"}, SessionCommand: agentbox.ChatServerCommand()}
	raw, err := strictyaml.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	path, err := layout.BoxPath(space, room.Server.Name)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
