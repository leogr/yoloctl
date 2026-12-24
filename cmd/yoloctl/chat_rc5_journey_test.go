package main

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/account"
	"github.com/leogr/yoloctl/internal/boxdata"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/legacychat"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/spacearchive"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/spaceenv"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/leogr/yoloctl/internal/vmguest"
	"github.com/leogr/yoloctl/internal/vmwire"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

// The rc.5 room snapshot: a schema-1 room on its server box, its saved server
// declaration and the server's box-data folders, captured from the
// predecessor build with AIRC v0.4.0-rc.5. See testdata/chat-rc5/README.md.
const (
	rc5Snapshot     = "testdata/chat-rc5/rc5-room.json"
	rc5Space        = "legacy-fixture"
	rc5History      = "fixture bytes written by the old room\n"
	rc5JourneyChild = "YOLOCTL_TEST_RC5_JOURNEY"
	rc5JourneyOut   = "YOLOCTL_TEST_RC5_JOURNEY_OUT"
	rc5MoveReason   = "this space's chat room moves to the VM service, which needs this build's VM"
)

type rc5Room struct {
	Room           json.RawMessage
	ServerManifest string
	ServerFolders  []string
}

// TestRC5LegacyRoomJourney runs the rc.5 room through the real code on both
// manager selections: the retained inventory encoder in the old VM, the
// host's preview decoder and VM selection, the space upgrade's chat step
// (the move and the access transition), native export, and both restore
// paths of an export taken before and after the move. Only VM observations
// (guest programs, service unit, containers, the service start, its AIRC
// control and authenticated readiness, the offline AIRC remap) are supplied.
func TestRC5LegacyRoomJourney(t *testing.T) {
	if backend := os.Getenv(rc5JourneyChild); backend != "" {
		rc5NativeJourney(t, backend, os.Getenv(rc5JourneyOut))
		return
	}
	for _, backend := range []string{"firecracker", "lima"} {
		t.Run(backend, func(t *testing.T) {
			out := t.TempDir()
			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestRC5LegacyRoomJourney$", "-test.v")
			cmd.Env = append(os.Environ(), rc5JourneyChild+"="+backend, rc5JourneyOut+"="+out)
			output, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("native journey on %s: %v\n%s", backend, err, output)
			}
			for _, ran := range []string{"--- PASS: TestRC5LegacyRoomJourney/restore_before", "--- PASS: TestRC5LegacyRoomJourney/restore_after"} {
				if !bytes.Contains(output, []byte(ran)) {
					t.Fatalf("native journey on %s did not run %q:\n%s", backend, ran, output)
				}
			}
			// The receipt names what the native child ran.
			for line := range strings.Lines(string(output)) {
				if strings.Contains(line, "--- ") {
					t.Logf("native %s: %s", backend, strings.TrimSpace(line))
				}
			}
			rc5HostSelection(t, backend, out)
		})
	}
}

func readRC5Room(t *testing.T) (rc5Room, *managedchat.Room) {
	t.Helper()
	raw, err := os.ReadFile(rc5Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	var snapshot rc5Room
	if err := json.Unmarshal(raw, &snapshot); err != nil {
		t.Fatal(err)
	}
	room, err := managedchat.Parse(snapshot.Room)
	if err != nil {
		t.Fatal(err)
	}
	// The predecessor omits the backend: an old server box.
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(snapshot.Room, &fields); err != nil {
		t.Fatal(err)
	}
	if _, ok := fields["backend"]; ok || !legacychat.Is(room) || room.Schema != 1 {
		t.Fatalf("the rc.5 snapshot is not a legacy room: %s", snapshot.Room)
	}
	return snapshot, room
}

// rc5Disk publishes a native store for the snapshot's disk and configures
// this process as its controller on the selected manager.
func rc5Disk(t *testing.T, diskID, backend string) (managedchat.Store, *spaceconfig.Bootstrap) {
	t.Helper()
	disk := t.TempDir()
	cfg, err := spaceconfig.New(rc5Space, "/project", "trial")
	if err != nil {
		t.Fatal(err)
	}
	cfg.AccountDiskID, cfg.AccountDiskUUID = diskID, "fixture-uuid"
	boot, settings, err := spaceconfig.Split(cfg, os.Geteuid(), os.Getegid(), "fixture-generation")
	if err != nil {
		t.Fatal(err)
	}
	boot.VM.Backend, boot.VM.Image = backend, ""
	if backend == "firecracker" {
		boot.VM.Image = "/var/lib/yoloctl/vm-images/fixture"
	}
	acct, err := yaml.Marshal(account.New(rc5Space, "trial"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := controller.PublishStore(disk, boot, controller.StoreBundle{Schema: 1, Settings: *settings, Accounts: map[string][]byte{"trial": acct}}); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(disk, "account-state"), 0700); err != nil {
		t.Fatal(err)
	}
	native := boot.Context(disk)
	native.DiskMount, native.ConfigDir, native.Bundle = disk, filepath.Join(disk, "config"), "fixture-bundle"
	if err := spaceenv.Configure(native); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"agents", "features", "capabilities"} {
		if err := os.Mkdir(filepath.Join(disk, kind), 0700); err != nil {
			t.Fatal(err)
		}
	}
	spaceenv.UseCatalogSnapshot(disk)
	if want := backend == "firecracker"; (spaceenv.Current().ServiceManager == "microvm") != want {
		t.Fatalf("wrong manager selection for %s", backend)
	}
	return managedchat.Store{Space: rc5Space, Disk: disk, DiskID: diskID, UID: boot.UID, GID: boot.GID}, boot
}

func rc5NativeJourney(t *testing.T, backend, out string) {
	snapshot, room := readRC5Room(t)
	store, boot := rc5Disk(t, room.DiskID, backend)
	ctx := controller.WithEffectGate(t.Context(), func(context.Context, controller.EffectIntent) error { return nil })

	// The old room exactly as the predecessor left it.
	if err := safepath.WriteFile(store.Disk, layout.ChatManifest, snapshot.Room, 0600); err != nil {
		t.Fatal(err)
	}
	if err := store.Prepare(room); err != nil {
		t.Fatal(err)
	}
	declaration, err := layout.BoxPath(rc5Space, room.Server.Name)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(declaration, []byte(snapshot.ServerManifest), 0600); err != nil {
		t.Fatal(err)
	}
	folders := boxdata.Storage{Disk: store.Disk, UID: store.UID, GID: store.GID}
	if err := folders.Ensure(room.Server.Name, snapshot.ServerFolders); err != nil {
		t.Fatal(err)
	}
	for _, folder := range snapshot.ServerFolders {
		leaf, err := layout.BoxDataLeafRelative(room.Server.Name, folder)
		if err != nil {
			t.Fatal(err)
		}
		if err := safepath.WriteFile(store.Disk, filepath.Join(leaf, "sentinel"), []byte(folder), 0600); err != nil {
			t.Fatal(err)
		}
	}
	base, err := layout.ChatRoomRelative(room.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := safepath.WriteFile(store.Disk, filepath.Join(base, "server/data", managedchat.ServerDatabaseFile), []byte(rc5History), 0600); err != nil {
		t.Fatal(err)
	}

	// VM observations: no old server container, an inactive service unit
	// and the installed chat pair of the selected VM.
	bin := t.TempDir()
	inspect := fmt.Sprintf("#!/bin/sh\ncase \"$*\" in *'inspect --type container %s') echo '1 errors: [no such object %s]' >&2; exit 1;; *) exit 97;; esac\n", room.Server.Name, room.Server.Name)
	for _, name := range []string{"nerdctl", "limactl"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(inspect), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	provision := "installed"
	pair := vmguest.ChatProgramFeatures{}
	probes := 0
	limaChatProvisionState = func() (string, error) { return provision, nil }
	installedChatFeatures = func(_ context.Context, lima bool) (vmguest.ChatProgramFeatures, error) {
		if lima != (backend == "lima") {
			t.Fatalf("pair probe for lima=%v on %s", lima, backend)
		}
		probes++
		return pair, nil
	}
	retainedChatUnitProcess = func(context.Context, *container.Client, string) (vmwire.UnitProcess, error) {
		return vmwire.UnitProcess{State: "inactive"}, nil
	}
	encode := func(name string) chatUpgradeInventory {
		t.Helper()
		snapshot, err := readRetainedChatSnapshot(ctx, store, chatUpgradeInventoryRequest{}, store.Disk, t.TempDir())
		if err != nil {
			t.Fatalf("%s inventory: %v", name, err)
		}
		var wire bytes.Buffer
		if err := json.NewEncoder(&wire).Encode(snapshot); err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(wire.Bytes(), []byte(`"Backend"`)) {
			t.Fatalf("%s inventory spells the omitted backend: %s", name, wire.Bytes())
		}
		if err := os.WriteFile(filepath.Join(out, name+".json"), wire.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		decoded, err := decodeRetainedChatInventory(&wire, store.DiskID)
		if err != nil {
			t.Fatalf("%s inventory does not decode for preview: %v", name, err)
		}
		return decoded
	}

	// Ordinary export needs a current declaration. Preserve the predecessor
	// room and server layout for the pre-move archive, then put the exact
	// original declaration back for the upgrade-only proof below.
	current := strings.Replace(snapshot.ServerManifest, "schema_version: 1", "schema_version: 2", 1)
	if err := os.WriteFile(declaration, []byte(current), 0600); err != nil {
		t.Fatal(err)
	}
	before := rc5Export(t, ctx, store, boot, "before the move")
	rc5CheckArchive(t, before, room, true)
	if err := os.WriteFile(declaration, []byte(snapshot.ServerManifest), 0600); err != nil {
		t.Fatal(err)
	}

	// 2. The retained preview on the old VM's media, and on a Lima VM
	// provisioned before the chat profile.
	preview := encode("predecessor")
	if got := preview.Room; got == nil || got.ID != room.ID || got.Generation != room.Generation || got.Backend != "" ||
		!got.Move || !got.Enabled || !got.Prepared || got.Distribution != "predecessor" || got.Writer != "absent" {
		t.Fatalf("predecessor preview: %+v", preview.Room)
	}
	if backend == "lima" {
		provision, probes = "absent", 0
		if got := encode("pre-profile").Room; got == nil || !got.Move || got.Distribution != "predecessor" || probes != 0 {
			t.Fatalf("pre-profile Lima preview probed %d times: %+v", probes, got)
		}
		provision = "installed"
	}
	pair = vmguest.ChatProgramFeatures{UploadIDs: true, Invites: true}
	if got := encode("matched").Room; got == nil || !got.Move || got.Distribution != "invites" || !got.UploadIDs {
		t.Fatalf("matched preview: %+v", got)
	}

	// 3. The space upgrade's chat step, the worker decision, on this build's
	// VM: the move to the service, then the access transition. The VM
	// supplies the installed pair (matched above), an inactive service unit,
	// the service start, its AIRC control and authenticated readiness.
	portableChatSupported = func(context.Context, *container.Client) (bool, error) { return true, nil }
	observeEnsureChatService = func(context.Context, *container.Client, *managedchat.Room) (vmwire.UnitProcess, error) {
		return vmwire.UnitProcess{State: "inactive"}, nil
	}
	newBoxStateResolver = func() boxstate.Resolver {
		return boxstate.Resolver{
			ListSpaces: func(context.Context) ([]vmhost.Instance, error) {
				return []vmhost.Instance{{Name: rc5Space, Status: "Running"}}, nil
			},
			ListContainers: func(context.Context, string) ([]container.Container, error) { return nil, nil },
		}
	}
	const aircChannel = "5828f45c-8d70-4ecd-83e4-73a24efd1c23"
	server := &fakeChatControl{schema: managedchat.InviteAccessSchema, channelID: aircChannel, channelState: "active",
		features: append(slices.Clone(deleteFeatures), "invite-access", "control-invite-access", managedchat.UploadIDFeature)}
	control := server.serve(t, store)
	opened := 0
	openChannelAccessControlFn = func(context.Context, string, *managedchat.Room, []boxstate.Box) (managedchat.Control, error) {
		opened++
		return control, nil
	}
	openManagedChatConnectionFn = func(ctx context.Context, _ string, store managedchat.Store) (*managedChatConnection, error) {
		room, err := store.ReadManifestSnapshot()
		if err != nil {
			return nil, err
		}
		header, err := chatstream.RoomHeader(room)
		if err != nil {
			return nil, err
		}
		applied, err := control.Call(ctx, "status")
		return &managedChatConnection{Room: room, store: store, applied: applied, space: rc5Space,
			live: map[string]managedchat.Connections{header.HumanAccount: {Connections: 1}}}, err
	}
	ensured := 0
	ensureMigratedChatService = func(_ context.Context, _ string, store managedchat.Store, r *managedchat.Room, _ []boxstate.Box) error {
		ensured++
		proof, err := store.Render(r)
		server.mu.Lock()
		server.applied = proof
		server.mu.Unlock()
		return err
	}
	verifyMigratedChatFn = func(_ context.Context, _ string, store managedchat.Store, r *managedchat.Room, _ io.Writer) error {
		return store.VerifyPublished(r)
	}
	upgraded, err := upgradeManagedChat(ctx, store, io.Discard)
	if err != nil || !upgraded.ServiceMoved || upgraded.Reservation || ensured != 1 || opened == 0 {
		t.Fatalf("upgrade = %+v, %v, service starts %d, control opens %d", upgraded, err, ensured, opened)
	}
	if proof := upgraded.Access; proof == nil || proof.Room != room.ID || proof.From != room.Generation || proof.To != room.Generation+1 {
		t.Fatalf("access transition %+v", proof)
	}
	moved, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	channels := moved.ChannelCatalog()
	if moved.ID != room.ID || moved.DiskID != room.DiskID || moved.Server != room.Server || moved.Human != room.Human ||
		moved.Generation != room.Generation+1 || moved.AccessSourceGeneration != room.Generation ||
		moved.Backend != managedchat.ServerBackendVM || moved.Schema != managedchat.LiveAccessRoomSchema ||
		len(channels) != 1 || channels[0].Name != room.Channel || channels[0].ID != managedchat.LegacyChannelID(room.ID) ||
		channels[0].AIRCID != aircChannel {
		t.Fatalf("moved room %+v", moved)
	}
	if _, err := os.Lstat(declaration); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the old server declaration stays active: %v", err)
	}
	if withdrawn, err := os.ReadFile(filepath.Join(store.Disk, base, chatMigrationBoxFile)); err != nil || string(withdrawn) != snapshot.ServerManifest {
		t.Fatalf("the withdrawn declaration differs: %v", err)
	}
	if info, err := os.Lstat(filepath.Join(store.Disk, base, chatMigrationBackupFile)); err != nil || info.Size() == 0 {
		t.Fatalf("no cold backup: %v", err)
	}
	rc5CheckRetiredFolders(t, store.Disk, room, snapshot.ServerFolders)
	if record, err := readChatMigration(store, moved); record != nil || err != nil {
		t.Fatalf("the move kept its record: %v %v", record != nil, err)
	}
	settled, err := store.VerifiedManifest()
	if err != nil {
		t.Fatal(err)
	}
	if again, err := upgradeManagedChat(ctx, store, io.Discard); err != nil || again.ServiceMoved || again.Reservation || ensured != 1 {
		t.Fatalf("a repeat moved again: %+v, %v", again, err)
	}
	if current, err := store.VerifiedManifest(); err != nil || !bytes.Equal(current, settled) {
		t.Fatalf("a repeat changed the room: %v", err)
	}

	// 4. Export after the move.
	after := rc5Export(t, ctx, store, boot, "after the move")
	rc5CheckArchive(t, after, moved, false)

	// 5. Both restore paths, for the archive taken before the move and the
	// one taken after it.
	for name, state := range map[string][]byte{"before": before, "after": after} {
		t.Run("restore "+name, func(t *testing.T) {
			rc5Restore(t, ctx, boot, backend, state, room, snapshot.ServerFolders, name == "before")
		})
	}
}

func rc5Export(t *testing.T, ctx context.Context, store managedchat.Store, boot *spaceconfig.Bootstrap, phase string) []byte {
	t.Helper()
	var state bytes.Buffer
	if err := spacearchive.WriteState(ctx, &state, store.Disk, boot); err != nil {
		t.Fatalf("native export %s: %v", phase, err)
	}
	return state.Bytes()
}

// rc5CheckArchive reads a state archive: the room's stored history, the
// declaration of the old server and its box data before the move, and no
// old server afterwards.
func rc5CheckArchive(t *testing.T, state []byte, room *managedchat.Room, legacy bool) {
	t.Helper()
	tr := tar.NewReader(bytes.NewReader(state))
	history := path.Join("chat", room.ID, "data", managedchat.ServerDatabaseFile)
	var sawHistory, sawServerData bool
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		switch {
		case h.Name == history:
			raw, err := io.ReadAll(tr)
			if err != nil || string(raw) != rc5History {
				t.Fatalf("archive history %q, %v", raw, err)
			}
			sawHistory = true
		case h.Name == "declarations.json":
			raw, err := io.ReadAll(tr)
			if err != nil {
				t.Fatal(err)
			}
			var bundle controller.StoreBundle
			if err := json.Unmarshal(raw, &bundle); err != nil {
				t.Fatal(err)
			}
			archived, err := managedchat.Parse(bundle.Chat)
			if err != nil || archived.ID != room.ID || legacychat.Is(archived) != legacy {
				t.Fatalf("archived room %+v, %v", archived, err)
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(bundle.Chat, &fields); err != nil {
				t.Fatal(err)
			}
			if _, spelled := fields["backend"]; spelled == legacy {
				t.Fatalf("archived backend presence %v for legacy=%v", spelled, legacy)
			}
			if _, declared := bundle.Boxes[room.Server.Name]; declared != legacy {
				t.Fatalf("archived server declaration present=%v for legacy=%v", declared, legacy)
			}
		case strings.HasPrefix(h.Name, "box-data/"+room.Server.Name+"/") || h.Name == "box-data/"+room.Server.Name:
			sawServerData = true
		}
	}
	if !sawHistory || sawServerData != legacy {
		t.Fatalf("archive history %v, old server box data %v (legacy %v)", sawHistory, sawServerData, legacy)
	}
}

// rc5CheckRetiredFolders checks that the old server's folders are kept in
// the room's private state and gone from live box data.
func rc5CheckRetiredFolders(t *testing.T, disk string, room *managedchat.Room, folders []string) {
	t.Helper()
	live, err := layout.BoxDataRelative(room.Server.Name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(disk, live)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the old server's box data stays live: %v", err)
	}
	base, err := layout.ChatRoomRelative(room.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, folder := range folders {
		raw, err := os.ReadFile(filepath.Join(disk, base, legacychat.RetiredServerData, folder, "sentinel"))
		if err != nil || string(raw) != folder {
			t.Fatalf("retired folder %s: %q, %v", folder, raw, err)
		}
	}
}

// rc5Restore passes a state archive through the full archive container, the
// host seed conversion and the native restore onto a fresh disk, then
// finishes the import and exports again before and after first use.
func rc5Restore(t *testing.T, ctx context.Context, source *spaceconfig.Bootstrap, backend string, state []byte, room *managedchat.Room, folders []string, legacy bool) {
	stateFile, err := os.CreateTemp(t.TempDir(), "state")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stateFile.Close() }()
	if _, err := stateFile.Write(state); err != nil {
		t.Fatal(err)
	}
	var archive bytes.Buffer
	if err := spacearchive.Write(ctx, &archive, *source, stateFile); err != nil {
		t.Fatal(err)
	}
	copied, err := os.CreateTemp(t.TempDir(), "copied")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = copied.Close() }()
	manifest, seed, err := spacearchive.Read(ctx, bytes.NewReader(archive.Bytes()), copied)
	if err != nil {
		t.Fatalf("read the archive: %v", err)
	}
	if _, declared := seed.Boxes[room.Server.Name]; declared != legacy {
		t.Fatalf("archive seed server declaration present=%v for legacy=%v", declared, legacy)
	}

	// Host seed conversion, as space import runs it.
	boot := *source
	boot.DiskID, boot.DiskUUID, boot.VM.Backend = managedchat.NewID(), "destination-uuid", backend
	if err := seed.ReidentifyImportedChat(boot.DiskID, boot.VM.Backend); err != nil {
		t.Fatalf("seed conversion: %v", err)
	}
	if _, declared := seed.Boxes[room.Server.Name]; declared {
		t.Fatal("the seed keeps the old server declaration")
	}
	imported, err := managedchat.Parse(seed.Chat)
	if err != nil {
		t.Fatal(err)
	}
	// The old room imports at the service schema; the upgraded room keeps
	// its invitation access.
	schema := managedchat.LiveAccessRoomSchema
	if legacy {
		schema = 2
	}
	channels := imported.ChannelCatalog()
	if imported.Backend != managedchat.ServerBackendVM || imported.Schema != schema || imported.ID == room.ID || imported.Human.ID == room.Human.ID ||
		imported.Server.Name != room.Server.Name || imported.Server.ID == room.Server.ID || imported.DiskID != boot.DiskID ||
		len(channels) != 1 || channels[0].Name != room.Channel || channels[0].ID == managedchat.LegacyChannelID(room.ID) {
		t.Fatalf("seed room %+v", imported)
	}

	// Native restore of the verified state copy.
	dest := t.TempDir()
	if err := os.Mkdir(filepath.Join(dest, "account-state"), 0700); err != nil {
		t.Fatal(err)
	}
	sum, size, err := spacearchive.StateDigest(ctx, copied)
	if err != nil || sum != manifest.StateSHA256 || size != manifest.StateSize {
		t.Fatalf("state digest %s/%d, %v", sum, size, err)
	}
	if _, err := copied.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	if err := spacearchive.RestoreState(ctx, copied, dest, &boot, sum, size); err != nil {
		t.Fatalf("native restore: %v", err)
	}
	if _, err := controller.PublishStore(dest, &boot, *seed); err != nil {
		t.Fatalf("publish the converted seed: %v", err)
	}
	store := managedchat.Store{Space: rc5Space, Disk: dest, DiskID: boot.DiskID, UID: boot.UID, GID: boot.GID}
	if err := store.Verify(imported); err != nil {
		t.Fatalf("native restore disagrees with the host seed: %v", err)
	}
	base, err := layout.ChatRoomRelative(imported.ID)
	if err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(filepath.Join(dest, base, "server/data", managedchat.ServerDatabaseFile)); err != nil || string(raw) != rc5History {
		t.Fatalf("restored history %q, %v", raw, err)
	}
	if legacy {
		// The old server's folders go to the new room's private state.
		rc5CheckRetiredFolders(t, dest, imported, folders)
	} else if _, err := os.Lstat(filepath.Join(dest, base, legacychat.RetiredServerData)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a moved room's export carried retired folders: %v", err)
	}

	// Activation finishes the import with the offline AIRC remap, then a
	// repeat export works before first Chat and after first use.
	sourceUUID, destinationUUID := chatRoomUUIDForTest(room.ID), chatRoomUUIDForTest(imported.ID)
	current := sourceUUID
	offline := func(_ context.Context, _ *managedchat.Room, mapping []byte) ([]byte, error) {
		if len(mapping) != 0 {
			if !bytes.Contains(mapping, []byte(destinationUUID)) {
				t.Fatalf("remap %s", mapping)
			}
			current = destinationUUID
			return nil, nil
		}
		return fmt.Appendf(nil, `{"schema":12,"room":%q}`, current), nil
	}
	if err := spacearchive.FinishChatImport(ctx, store, offline); err != nil || current != destinationUUID {
		t.Fatalf("finish the import: %v (room %s)", err, current)
	}
	for _, phase := range []string{"before first Chat", "after first use"} {
		if phase == "after first use" {
			got, err := store.Load()
			if err != nil {
				t.Fatal(err)
			}
			if err := store.Prepare(got); err != nil {
				t.Fatal(err)
			}
		}
		again := rc5Export(t, ctx, store, &boot, "of the restored space "+phase)
		got, err := store.Load()
		if err != nil {
			t.Fatal(err)
		}
		rc5CheckArchive(t, again, got, false)
	}
}

func chatRoomUUIDForTest(id string) string {
	return id[:8] + "-" + id[8:12] + "-" + id[12:16] + "-" + id[16:20] + "-" + id[20:]
}

// rc5HostSelection runs the host's real upgrade selection on the inventory
// bytes the old VM's encoder wrote: the predecessor media reach the VM
// replacement with the move as the reason, on both adapters.
func rc5HostSelection(t *testing.T, backend, out string) {
	_, room := readRC5Room(t)
	cases := []string{"predecessor"}
	if backend == "lima" {
		cases = append(cases, "pre-profile")
	}
	for _, name := range cases {
		t.Run(name, func(t *testing.T) {
			wire, err := os.ReadFile(filepath.Join(out, name+".json"))
			if err != nil {
				t.Fatal(err)
			}
			boot := retainedUpgradeFixture(t, backend, false)
			if backend == "firecracker" {
				// This build's VM image: the room is the only reason.
				stubDefaultImage(t, boot.VM.Image, nil)
			}
			boot.DiskID = room.DiskID
			if err := boot.Save(); err != nil {
				t.Fatal(err)
			}
			controllerSpaceLookup = func(context.Context, string) (vmhost.Instance, bool, error) {
				return vmhost.Instance{Name: boot.Name, Status: "Running"}, true, nil
			}
			var reads []bool
			readRetainedChatInventory = func(_ context.Context, _ *retainedChatReader, selected *spaceconfig.Bootstrap, participants bool, _ chatDataUpgradePlan, _ io.Writer) (chatUpgradeInventory, error) {
				if !sameUpgradeVMSelection(selected, boot) {
					t.Fatalf("wrong retained selection: %+v", selected)
				}
				reads = append(reads, participants)
				if participants {
					return chatUpgradeInventory{Plan: chatDataUpgradePlan{Disk: selected.DiskID}}, nil
				}
				return decodeRetainedChatInventory(bytes.NewReader(wire), selected.DiskID)
			}
			replacement := errors.New("fixture reached VM replacement")
			recreateCompatibleSpace = func(*cobra.Command, *spaceconfig.Bootstrap) error { return replacement }
			var screen, logs bytes.Buffer
			t.Cleanup(bindCLITestLogger(t, &logs))
			if err := runRetainedUpgrade(t.Context(), boot.Name, strings.NewReader("y\n"), &screen); !errors.Is(err, replacement) {
				t.Fatalf("the rc.5 room did not reach the VM replacement: %v\n%s%s", err, &screen, &logs)
			}
			if !strings.Contains(logs.String(), rc5MoveReason) || len(reads) == 0 || reads[0] || !slices.Contains(reads, true) {
				t.Fatalf("selection reads %v, review:\n%s", reads, &logs)
			}
		})
	}
}
