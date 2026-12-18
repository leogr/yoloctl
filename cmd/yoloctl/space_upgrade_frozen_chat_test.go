package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/account"
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/manifestio"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/vmwire"
)

// Exercise the old declarations captured from df91933d7 against the real
// retained-room inventory and the proof-only worker. The room and member
// credentials are newly generated inside this disposable test directory.
func TestRetainedUpgradeFrozenCodexParticipants(t *testing.T) {
	const child = "YOLOCTL_TEST_FROZEN_CODEX_UPGRADE"
	if os.Getenv(child) != "1" {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestRetainedUpgradeFrozenCodexParticipants$")
		cmd.Env = append(os.Environ(), child+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("frozen chat fixture: %v\n%s", err, out)
		}
		return
	}
	store, inventory := roomRuntimeFixture(t)
	store.Space = "work"
	store.DiskID = strings.Repeat("d", 32)
	originals := map[string][]byte{}
	ids := map[string]string{}
	for _, name := range []string{"participant", "masking", "ordinary"} {
		raw := upgradeFixtureBytes(t, "base/declarations/"+name+".yaml")
		id, err := agentbox.ReadUpgradeIdentity(raw, store.Space, name)
		if err != nil {
			t.Fatal(err)
		}
		originals[name], ids[name] = raw, id.ID
		inventory.Declarations[name] = id.ID
	}
	room, err := ensureManagedRoom(store, chatRuntimeRequest{DefaultHuman: "person", newRoomArtifactMaxBytes: vmwire.ChatArtifactLimit, backend: managedchat.ServerBackendVM}, inventory)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"participant", "masking"} {
		room, err = store.Enroll(managedchat.Box{Name: name, ID: ids[name]}, room.Generation, inventory)
		if err != nil {
			t.Fatal(err)
		}
	}
	room = rewriteLegacyRoom(t, store, room)
	server := upgradeFixtureBytes(t, "base/declarations/chat.yaml")
	originals[room.Server.Name] = bytes.Replace(server, []byte(`"00000000000000000000000000000008"`), []byte(fmt.Sprintf("%q", room.Server.ID)), 1)
	for _, member := range room.Members {
		legacy, err := layout.ChatMemberRelative(room.ID, member.ID)
		if err != nil {
			t.Fatal(err)
		}
		memberLeaf, err := layout.BoxDataLeafRelative(member.Name, managedchat.MemberDataFolder)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(filepath.Join(store.Disk, memberLeaf), filepath.Join(store.Disk, legacy)); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"owner.json", managedchat.ClientStoreFile, managedchat.ClientUploadRoute} {
			if err := os.Remove(filepath.Join(store.Disk, legacy, name)); err != nil {
				t.Fatal(err)
			}
		}
		if err := store.RemoveParticipantFoldersClaim(member.Name); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(filepath.Join(store.Disk, memberLeaf), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(store.Disk, memberLeaf, "sentinel"), []byte("member "+member.Name), 0600); err != nil {
			t.Fatal(err)
		}
		clientLeaf, err := layout.BoxDataLeafRelative(member.Name, managedchat.ClientDataFolder)
		if err != nil {
			t.Fatal(err)
		}
		if err := safepath.WriteFile(store.Disk, filepath.Join(clientLeaf, "sentinel"), []byte("client "+member.Name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, dir := range []string{"config/accounts", "config/boxes", ".controller"} {
		if err := os.MkdirAll(filepath.Join(store.Disk, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for name, raw := range originals {
		if err := safepath.WriteFile(store.Disk, "config/boxes/"+name+".yaml", raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	native := spaceenv.Context{Schema: 1, Space: store.Space, DiskID: store.DiskID, DiskUUID: "fixture", DiskMount: store.Disk, ConfigDir: filepath.Join(store.Disk, "config"), CatalogDir: spaceenv.CatalogRoot, HostConfigRoot: filepath.Join(store.Disk, "host"), UID: store.UID, GID: store.GID, Bundle: "retained", Generation: "retained"}
	if err := spaceenv.Configure(native); err != nil {
		t.Fatal(err)
	}
	spaceenv.UseCatalogSnapshot(filepath.Join(store.Disk, "catalogs"))
	if err := account.New(store.Space, "fixture").Save(); err != nil {
		t.Fatal(err)
	}
	// An exact stopped old run is inspected by the real container decoder.
	member, err := room.RevokeTarget(room.Members[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	memberName := member.Name
	projection, err := store.Projection(managedchat.Box{Name: memberName, ID: member.BoxID})
	if err != nil {
		t.Fatal(err)
	}
	labels := map[string]string{agentbox.LabelAgentbox: memberName, agentbox.LabelSpace: store.Space, managedchat.RoomLabel: room.ID, managedchat.BoxLabel: member.BoxID, managedchat.MemberLabel: member.ID, managedchat.RoleLabel: "member", managedchat.IncarnationLabel: strings.Repeat("c", 32)}
	var mounts []map[string]any
	for _, bind := range projection.Binds {
		mounts = append(mounts, map[string]any{"Source": bind.Source, "Destination": bind.Target, "RW": !bind.ReadOnly, "Type": "bind"})
	}
	cid := strings.Repeat("a", 64)
	inspect, err := json.Marshal([]map[string]any{{"Id": cid, "Name": memberName, "State": map[string]any{"Status": "exited", "Running": false, "Pid": 0, "StartedAt": "2026-12-18T10:00:00Z"}, "Config": map[string]any{"Labels": labels}, "Mounts": mounts}})
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	inspectPath := filepath.Join(bin, "inspect.json")
	if err := os.WriteFile(inspectPath, inspect, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("UPGRADE_FIXTURE_INSPECT", inspectPath)
	t.Setenv("UPGRADE_FIXTURE_MEMBER", memberName)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	const fakeEngine = "#!/bin/sh\nif [ \"$1\" = inspect ] && [ \"$2\" = \"$UPGRADE_FIXTURE_MEMBER\" ]; then cat \"$UPGRADE_FIXTURE_INSPECT\"; else exit 97; fi\n"
	if err := os.WriteFile(filepath.Join(bin, "nerdctl"), []byte(fakeEngine), 0755); err != nil {
		t.Fatal(err)
	}
	stopped := true
	newBoxStateResolver = func() boxstate.Resolver {
		return boxstate.Resolver{ListContainers: func(context.Context, string) ([]container.Container, error) {
			if stopped {
				return []container.Container{{Name: memberName, ID: cid, Status: "Exited"}}, nil
			}
			return nil, nil
		}}
	}
	retirements := managedchat.UpgradeRetirements{Dir: t.TempDir()}
	preview, err := collectRetainedChatInventoryWithRetirements(t.Context(), store, chatUpgradeInventoryRequest{Participants: true}, retirements)
	if err != nil || len(preview.Plan.Targets) != 2 {
		t.Fatalf("retained preview %+v %v", preview, err)
	}
	for _, target := range preview.Plan.Targets {
		if target.Running || target.ChatFolders[0].Inode == 0 || target.ChatFolders[1].Inode == 0 {
			t.Fatalf("original folders or stopped intent missing: %+v", target)
		}
		if target.Box == memberName && target.Run.ID != cid {
			t.Fatalf("old stopped run was not identified: %+v", target)
		}
	}
	// The fake replacement makes the exact old run absent. Before publication,
	// the proof-only worker can use the readable legacy view and records only
	// retirement, preserving both declaration and folder bytes.
	stopped = false
	plans := preview.Plan
	plans.Targets = nil
	for _, target := range preview.Plan.Targets {
		if target.Run.ID != "" {
			plans.Targets = append(plans.Targets, target)
		}
	}
	ctx := controller.WithEffectGate(t.Context(), func(context.Context, controller.EffectIntent) error { return nil })
	if err := runChatDataUpgradeLocked(ctx, store.Space, chatDataUpgradeRequest{chatDataUpgradePlan: plans, RecordVMRetirement: true}, store, retirements, io.Discard); err != nil {
		t.Fatal(err)
	}
	if len(plans.Targets) != 1 || !plans.verifiesRetirement(plans.Targets[0], retirements.Read(member.BoxID)) {
		t.Fatal("retirement proof differs from approved stopped target")
	}
	for name, raw := range originals {
		path, _ := layout.BoxPath(store.Space, name)
		got, err := manifestio.Read(path)
		if err != nil || !bytes.Equal(got, raw) {
			t.Fatalf("proof changed %s declaration: %v", name, err)
		}
	}
	// The base capture also proves the exact reserving server remains outside
	// the new declaration writes while an ordinary identical argv is eligible.
	for _, name := range []string{"chat", "ordinary", "participant", "masking"} {
		row, err := upgradeOneDeclaration(ctx, store.Space, name, room.Server, nil, true, func() error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		switch name {
		case "chat":
			if row.AddedTeam || row.Kept != "" {
				t.Fatalf("reserved server changed: %+v", row)
			}
		case "masking":
			if row.Kept == "" || row.AddedTeam || !strings.Contains(row.Kept, "/etc/codex") {
				t.Fatalf("masked mount was not held: %+v", row)
			}
		default:
			if !row.AddedTeam || row.Kept != "" {
				t.Fatalf("eligible declaration was not rewritten: %+v", row)
			}
		}
	}
	if _, err := agentbox.Load(store.Space, "participant"); err != nil {
		t.Fatalf("participant was not strictly readable after publication: %v", err)
	}
	path, _ := layout.BoxPath(store.Space, "masking")
	got, err := manifestio.Read(path)
	if err != nil || !bytes.Equal(got, originals["masking"]) {
		t.Fatal("failed mount rewrite changed original")
	}
}
