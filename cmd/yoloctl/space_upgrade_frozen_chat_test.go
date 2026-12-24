package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/account"
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentnpm"
	"github.com/leogr/yoloctl/internal/boxdata"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/manifestio"
	"github.com/leogr/yoloctl/internal/modelcatalog"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/vmwire"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

// Exercise the old declarations captured from df91933d7 against the real
// retained-room inventory, publication and conversion. The room and member
// credentials are newly generated inside this disposable test directory.
func TestRetainedUpgradeFrozenCodexParticipants(t *testing.T) {
	const child = "YOLOCTL_TEST_FROZEN_CODEX_UPGRADE"
	if os.Getenv(child) != "1" {
		for _, route := range []string{"retained", "replacement"} {
			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestRetainedUpgradeFrozenCodexParticipants$")
			cmd.Env = append(os.Environ(), child+"=1", "FROZEN_UPGRADE_ROUTE="+route)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("frozen chat fixture %s: %v\n%s", route, err, out)
			}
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
	member, err := room.RevokeTarget("participant")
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
	const fakeEngine = `#!/bin/sh
case "$1" in
  inspect)
    if [ "$4" = "$UPGRADE_FIXTURE_MEMBER" ] && [ -f "$UPGRADE_FIXTURE_INSPECT" ]; then cat "$UPGRADE_FIXTURE_INSPECT"; else echo "no such container" >&2; exit 1; fi;;
  ps) exit 0;;
  *) exit 97;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "nerdctl"), []byte(fakeEngine), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "systemctl"), []byte("#!/bin/sh\nexit 3\n"), 0700); err != nil {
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
	// The same member as a running box whose session_command is active, then
	// ended: only the active one is planned to run again.
	func() {
		listed, holder := newBoxStateResolver, holderUnitActiveFn
		defer func() { newBoxStateResolver, holderUnitActiveFn = listed, holder }()
		newBoxStateResolver = func() boxstate.Resolver {
			return boxstate.Resolver{ListContainers: func(context.Context, string) ([]container.Container, error) {
				return []container.Container{{Name: memberName, ID: cid, Status: "Up"}}, nil
			}}
		}
		workload, err := yaml.Marshal(&agentbox.Config{SchemaVersion: agentbox.SchemaVersion, Name: memberName, ID: member.BoxID, Space: store.Space, Agent: "none", Account: "none",
			Image: defaultAgentboxImage, Workdir: agentbox.NewEphemeralWorkdir(), Features: []string{"yolo.chat.skill"}, SessionCommand: []string{"my-service"}})
		if err != nil {
			t.Fatal(err)
		}
		running := bytes.Replace(inspect, []byte(`"Pid":0,"Running":false`), []byte(`"Pid":41,"Running":true`), 1)
		running = bytes.Replace(running, []byte(`"exited"`), []byte(`"running"`), 1)
		write := func(declaration, engine []byte) {
			t.Helper()
			if err := safepath.WriteFile(store.Disk, "config/boxes/"+memberName+".yaml", declaration, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(inspectPath, engine, 0600); err != nil {
				t.Fatal(err)
			}
		}
		write(workload, running)
		defer write(originals[memberName], inspect)
		for _, active := range []bool{true, false} {
			holderUnitActiveFn = func(context.Context, *container.Client, string) bool { return active }
			snapshot, err := collectRetainedChatInventoryWithRetirements(t.Context(), store, chatUpgradeInventoryRequest{Participants: true}, retirements)
			if err != nil {
				t.Fatal(err)
			}
			for _, target := range snapshot.Plan.Targets {
				if target.Box == memberName && (!target.Running || target.Workload != active) || target.Box != memberName && target.Workload {
					t.Fatalf("session_command active=%v planned as %+v", active, target)
				}
			}
		}
	}()
	boot := &spaceconfig.Bootstrap{Name: store.Space, DiskID: store.DiskID}
	spaceUpgradeVMInteractive = func(*cobra.Command) bool { return true }
	readRetainedChatInventory = func(ctx context.Context, _ *retainedChatReader, _ *spaceconfig.Bootstrap, participants bool, approved chatDataUpgradePlan, _ io.Writer) (chatUpgradeInventory, error) {
		return collectRetainedChatInventoryWithRetirements(ctx, store, chatUpgradeInventoryRequest{Participants: participants, Approved: approved}, retirements)
	}
	ctx := context.WithValue(t.Context(), retainedChatInventoryKey{}, &retainedChatReader{})
	ctx = controller.WithEffectGate(ctx, func(context.Context, controller.EffectIntent) error { return nil })
	review := func(ctx context.Context, answer string) (*chatDataUpgradePlan, error) {
		cmd := newSpaceUpgradeCmd()
		cmd.SetContext(ctx)
		cmd.SetIn(strings.NewReader(answer))
		cmd.SetErr(io.Discard)
		return prepareChatDataUpgrade(cmd, boot)
	}
	storage := boxdata.Storage{Disk: store.Disk, UID: store.UID, GID: store.GID}
	checkFolders := func(moved bool) {
		t.Helper()
		for _, target := range preview.Plan.Targets {
			for i, move := range target.ChatFolders {
				folder := move.Folder
				if moved {
					folder = move.Saved
				}
				id, err := storage.LeafIdentity(target.Box, folder)
				if err != nil || id != move.Inode {
					t.Fatalf("%s/%s inode %d wanted %d: %v", target.Box, folder, id, move.Inode, err)
				}
				leaf, _ := layout.BoxDataLeafRelative(target.Box, folder)
				body, err := os.ReadFile(filepath.Join(store.Disk, leaf, "sentinel"))
				if err != nil || string(body) != []string{"member ", "client "}[i]+target.Box {
					t.Fatalf("lost folder %s/%s: %v", target.Box, folder, err)
				}
			}
		}
	}
	if _, err := review(ctx, "n\n"); !errors.Is(err, errChatDataUpgradeDeclined) {
		t.Fatalf("early decline %v", err)
	}
	checkFolders(false)
	approved, err := review(ctx, "y\n")
	if err != nil || !approved.covers(preview.Plan) {
		t.Fatalf("early review %+v %v", approved, err)
	}
	replacement := os.Getenv("FROZEN_UPGRADE_ROUTE") == "replacement"
	if replacement {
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
		if err := os.Remove(inspectPath); err != nil {
			t.Fatal(err)
		}
		if _, err := runChatDataUpgradeLocked(ctx, store.Space, chatDataUpgradeRequest{chatDataUpgradePlan: plans, RecordVMRetirement: true}, store, retirements, io.Discard); err != nil {
			t.Fatal(err)
		}
		if len(plans.Targets) != 1 || !plans.verifiesRetirement(plans.Targets[0], retirements.Read(member.BoxID)) {
			t.Fatal("retirement proof differs from approved stopped target")
		}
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
	selected := &selectedUpgradeState{kept: map[string]upgradedDeclaration{}}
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
			selected.kept[name] = row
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
	selectedCtx := context.WithValue(ctx, selectedUpgradeStateKey{}, selected)
	if got, err := review(selectedCtx, ""); err == nil || !strings.Contains(err.Error(), "blocked by kept declarations for masking") || got != nil {
		t.Fatalf("reused approval despite held member: %+v %v", got, err)
	}
	checkFolders(false)
	// Correct the masked declaration through the same save used by the
	// selected host editor. Add the due feature explicitly on this edit.
	previous, parseErr := agentbox.ParseManifest(got)
	fixed, _, _ := bytes.Cut(got, []byte("mounts:\n"))
	fixed = bytes.Replace(fixed, []byte("no_default_prompt: true\n"), nil, 1)
	next, err := agentbox.ParseUpgradeManifest(append(bytes.Clone(fixed), []byte("    - yolo.team\n")...))
	if err != nil {
		t.Fatal(err)
	}
	if handled, err := correctiveBoxEdit(ctx, store.Space, "masking", got, previous, next, parseErr); !handled || err != nil {
		t.Fatalf("corrective edit: %v %v", handled, err)
	}
	for _, name := range []string{"participant", "masking"} {
		row, err := upgradeOneDeclaration(ctx, store.Space, name, room.Server, nil, false, func() error { t.Fatal("marked retry rewrote declaration"); return nil })
		if err != nil || row.AddedTeam || row.Kept != "" {
			t.Fatalf("marked retry: %+v %v", row, err)
		}
		cfg, err := agentbox.Load(store.Space, name)
		if err != nil || cfg.ID != ids[name] || !slices.Equal(cfg.Features, []string{"yolo.chat.skill", "yolo.team"}) {
			t.Fatalf("strict reload %s: %+v %v", name, cfg, err)
		}
	}
	// A kept bystander cannot hold the participant batch.
	retry := &selectedUpgradeState{kept: map[string]upgradedDeclaration{"ordinary": {ID: ids["ordinary"], Kept: "unrelated setting"}}}
	retryCtx := context.WithValue(ctx, selectedUpgradeStateKey{}, retry)
	plan, err := review(retryCtx, "")
	if err != nil || len(plan.Targets) != 2 || !approved.covers(*plan) {
		t.Fatalf("retry plan %+v %v", plan, err)
	}
	changed := *plan
	changed.Targets = slices.Clone(plan.Targets)
	changed.Targets[0].ChatFolders[0].Saved += ".changed"
	if approved.covers(changed) {
		t.Fatal("changed sibling reused approval")
	}
	if runtime.GOOS != "linux" {
		t.Skip("moving legacy chat folders requires the Linux controller")
	}
	coder, err := agentbox.Load(store.Space, memberName)
	if err != nil {
		t.Fatal(err)
	}
	allocate := personalCodexAllocation(t, coder)
	verifyChatDataUpgradeStorage = func(context.Context) error { return nil }
	preflightChatDataReplacement = func(_ context.Context, _ *container.Client, cfg *agentbox.Config, _ []byte) error {
		if cfg.ID != member.BoxID || !slices.Contains(cfg.Features, "yolo.team") {
			t.Fatal("wrong replacement")
		}
		return nil
	}
	retireChatDataUpgradeRun = func(_ context.Context, _ *container.Client, cfg *agentbox.Config, d *container.Details, _ io.Writer) error {
		if replacement || d.ID != cid || d.Running || cfg.ID != member.BoxID {
			t.Fatal("wrong retirement")
		}
		stopped = false
		return os.Remove(inspectPath)
	}
	preflightManagedReconcile = func(context.Context, *container.Client, *agentbox.Config) (func(bool) error, error) { return nil, nil }
	creates := 0
	managedReconcileRuntime = func(client *container.Client, notice io.Writer) (agentbox.StateInspector, agentbox.Applier) {
		return fixedInspector{state: &agentbox.ActualState{}}, &chatMemberEventApplier{start: func(ctx context.Context) error {
			if !agentbox.StoppedCreation(ctx) {
				t.Fatal("started a stopped participant")
			}
			creates++
			return allocate(client, notice)
		}}
	}
	var notice bytes.Buffer
	if _, err := runChatDataUpgradeLocked(retryCtx, store.Space, chatDataUpgradeRequest{chatDataUpgradePlan: *plan}, store, retirements, &notice); err != nil {
		t.Fatal(err)
	}
	if creates != 1 || stopped || notice.String() != overwriteLine(memberName) {
		t.Fatalf("replacement count %d, old container %t, notices %q", creates, stopped, &notice)
	}
	checkFolders(true)
	after, err := store.Load()
	if err != nil || after.ID != room.ID || after.Generation != room.Generation || !slices.Equal(after.Members, room.Members) {
		t.Fatalf("room identity changed: %v", err)
	}
	for _, m := range after.Members {
		if native, err := store.VerifyRetainedParticipant(after, m); !native || err != nil {
			t.Fatalf("member %s was not moved: %v", m.Name, err)
		}
	}
}

func overwriteLine(name string) string {
	return "yoloctl overwrote the unverified Codex file model-resolution/requirements.toml for box " + name + ".\n"
}

// Supply just the image, previously imported file and command's notice
// writer at the VM allocation boundary. Publish and retry on the real disk.
func personalCodexAllocation(t *testing.T, cfg *agentbox.Config) func(*container.Client, io.Writer) error {
	t.Helper()
	native := spaceenv.Current()
	storage := boxdata.Storage{Disk: native.DiskMount, UID: native.UID, GID: native.GID}
	if err := storage.Ensure(cfg.Name, []string{agentnpm.CodexDataFolder}); err != nil {
		t.Fatal(err)
	}
	leaf, _ := layout.BoxDataLeafRelative(cfg.Name, agentnpm.CodexDataFolder)
	file := filepath.Join(storage.Disk, leaf, agentnpm.CodexRequirementsFile)
	personal := upgradeFixtureBytes(t, "codex/personal/requirements.toml")
	if err := os.WriteFile(file, personal, 0600); err != nil {
		t.Fatal(err)
	}
	base := "allowed_approval_policies = [\"never\"]\n"
	image := "sha256:" + strings.Repeat("a", 64)
	models := (&modelcatalog.ImageModels{CodexVersion: "0.175.0", CodexSystemRequirements: &base}).Prepared("linux/amd64")
	return func(client *container.Client, notice io.Writer) error {
		a := newManagedLiveApplier(client, notice).(managedApplier)
		live := a.inner.(agentbox.LiveApplier)
		for range 2 {
			if err := live.PrepareCodexAllocation(cfg, &container.RunOptions{Image: image}, models); err != nil {
				return err
			}
		}
		raw, err := os.ReadFile(file)
		if err != nil || bytes.Equal(raw, personal) || !agentbox.GeneratedCodexRequirements(storage.Disk, native.ConfigDir, cfg) {
			t.Fatalf("requirements were not replaced and verified for %s: %v", cfg.Name, err)
		}
		return nil
	}
}
