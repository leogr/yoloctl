package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/vmwire"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

func roundTripRetainedChatInventory(t *testing.T, snapshot chatUpgradeInventory, disk string) (chatUpgradeInventory, error) {
	t.Helper()
	var wire bytes.Buffer
	if err := json.NewEncoder(&wire).Encode(snapshot); err != nil {
		t.Fatal(err)
	}
	return decodeRetainedChatInventory(&wire, disk)
}

func TestRetainedChatInspectorBindsBothBuildsAndNativeDisk(t *testing.T) {
	disk := strings.Repeat("d", 32)
	native := spaceenv.Context{Space: "work", DiskID: disk, DiskUUID: "filesystem-id", Generation: "selected-generation", Bundle: "selected", DiskMount: layout.AccountDiskMount(disk)}
	request := chatUpgradeInventoryRequest{Space: native.Space, Disk: disk, DiskUUID: native.DiskUUID, Generation: native.Generation, Bundle: native.Bundle, Inspector: "inspector"}
	if !request.matches(native, "inspector") {
		t.Fatal("an independently selected inspector must accept the retained deployment")
	}
	for _, tc := range []struct {
		name   string
		change func(*chatUpgradeInventoryRequest)
	}{
		{"space", func(req *chatUpgradeInventoryRequest) { req.Space = "other" }},
		{"disk", func(req *chatUpgradeInventoryRequest) { req.Disk = strings.Repeat("e", 32) }},
		{"filesystem", func(req *chatUpgradeInventoryRequest) { req.DiskUUID = "different-filesystem" }},
		{"selection", func(req *chatUpgradeInventoryRequest) { req.Generation = "replacement" }},
		{"selected build", func(req *chatUpgradeInventoryRequest) { req.Bundle = req.Inspector }},
		{"inspector build", func(req *chatUpgradeInventoryRequest) { req.Inspector = req.Bundle }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed := request
			tc.change(&changed)
			if changed.matches(native, "inspector") {
				t.Fatal("a substituted identity reached native inventory")
			}
		})
	}
	wrongMount := native
	wrongMount.DiskMount = filepath.Join(native.DiskMount, "other")
	if request.matches(wrongMount, "inspector") {
		t.Fatal("a substituted mount reached native inventory")
	}
}

func TestRetainedChatInspectorRequiresSelectedHandshakeBeforeStaging(t *testing.T) {
	realRead := readRetainedChatInventory
	boot := retainedUpgradeFixture(t, "firecracker", false)
	readRetainedChatInventory = realRead
	refused := errors.New("selected controller refused this handshake")
	pings := 0
	pingDeployedController = func(_ context.Context, selected *spaceconfig.Bootstrap, method string, _ io.Writer) error {
		pings++
		if selected != boot || method != "control.ping" {
			t.Fatalf("ping targeted %+v, %s", selected, method)
		}
		return refused
	}
	reader := &retainedChatReader{}
	if result, err := readRetainedChatInventory(t.Context(), reader, boot, true, chatDataUpgradePlan{}, io.Discard); !errors.Is(err, refused) || result.Room != nil {
		t.Fatalf("handshake failure = %+v, %v", result, err)
	}
	if pings != 1 || reader.selected != nil || reader.binary != "" || reader.cleanup != nil {
		t.Fatalf("handshake refusal reached inspector staging: %d, %+v", pings, reader)
	}
}

func TestRetainedChatUpgradeReviewsOrdinaryFoldersBeforeRemoval(t *testing.T) {
	const child = "YOLOCTL_TEST_RETAINED_CHAT_INVENTORY_CHILD"
	if os.Getenv(child) != "1" {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestRetainedChatUpgradeReviewsOrdinaryFoldersBeforeRemoval$")
		cmd.Env = append(os.Environ(), child+"=1")
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("retained chat inventory fixture: %v\n%s", err, output)
		}
		return
	}
	store, inventory := roomRuntimeFixture(t)
	store.Space = "work"
	cfg := &agentbox.Config{SchemaVersion: agentbox.SchemaVersion, Name: "worker", ID: managedchat.NewID(), Space: store.Space,
		Agent: "none", Account: "none", Image: defaultAgentboxImage, Workdir: agentbox.NewEphemeralWorkdir(), Features: []string{"yolo.chat.skill"}}
	inventory.Declarations[cfg.Name] = cfg.ID
	room, err := ensureManagedRoom(store, chatRuntimeRequest{DefaultHuman: "person", newRoomArtifactMaxBytes: vmwire.ChatArtifactLimit, backend: managedchat.ServerBackendVM}, inventory)
	if err != nil {
		t.Fatal(err)
	}
	room, err = store.Enroll(managedchat.Box{Name: cfg.Name, ID: cfg.ID}, room.Generation, inventory)
	if err != nil {
		t.Fatal(err)
	}
	// Match the rc.5 pair receipt: an enabled schema-1 room with the
	// original box-backed backend and one participant. This build creates
	// only service rooms, so the earlier release's form is written here.
	room = rewriteLegacyRoom(t, store, room)
	if room.Schema != 1 || room.Backend != "" || !room.Prepared || !room.RuntimeEnabled {
		t.Fatal("fixture did not create an enabled legacy box-backed room")
	}
	member := room.Members[0]
	legacy, err := layout.ChatMemberRelative(room.ID, member.ID)
	if err != nil {
		t.Fatal(err)
	}
	memberLeaf, err := layout.BoxDataLeafRelative(cfg.Name, managedchat.MemberDataFolder)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(store.Disk, memberLeaf), filepath.Join(store.Disk, legacy)); err != nil {
		t.Fatal(err)
	}
	// Remove the fixed layout files created by the current Enroll helper.
	// The older room-scoped credential directory needs only its legacy files.
	for _, name := range []string{"owner.json", managedchat.ClientStoreFile, managedchat.ClientUploadRoute} {
		if err := os.Remove(filepath.Join(store.Disk, legacy, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.RemoveParticipantFoldersClaim(cfg.Name); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(store.Disk, memberLeaf), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(store.Disk, memberLeaf, "sentinel"), []byte("member data"), 0600); err != nil {
		t.Fatal(err)
	}
	clientLeaf, err := layout.BoxDataLeafRelative(cfg.Name, managedchat.ClientDataFolder)
	if err != nil {
		t.Fatal(err)
	}
	if err := safepath.WriteFile(store.Disk, filepath.Join(clientLeaf, "sentinel"), []byte("ordinary data"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(store.Disk, "config", "accounts"), 0700); err != nil {
		t.Fatal(err)
	}
	manifest, err := yaml.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := safepath.WriteFile(store.Disk, "config/boxes/worker.yaml", manifest, 0600); err != nil {
		t.Fatal(err)
	}
	native := spaceenv.Context{Schema: 1, Space: store.Space, DiskID: store.DiskID, DiskUUID: "fixture", DiskMount: store.Disk,
		ConfigDir: filepath.Join(store.Disk, "config"), CatalogDir: spaceenv.CatalogRoot, HostConfigRoot: filepath.Join(store.Disk, "host"),
		UID: store.UID, GID: store.GID, Bundle: "retained", Generation: "retained"}
	if err := spaceenv.Configure(native); err != nil {
		t.Fatal(err)
	}
	previous := newBoxStateResolver
	t.Cleanup(func() { newBoxStateResolver = previous })
	newBoxStateResolver = func() boxstate.Resolver {
		return boxstate.Resolver{ListContainers: func(context.Context, string) ([]container.Container, error) { return nil, nil }}
	}
	originalProbe := probeRetainedChatWriter
	t.Cleanup(func() { probeRetainedChatWriter = originalProbe })
	probeRetainedChatWriter = func(_ context.Context, retained *managedchat.Room, fact *retainedChatRoom) error {
		if retained.ID != room.ID || retained.DiskID != store.DiskID {
			t.Fatalf("wrong retained room: %v", retained)
		}
		fact.Distribution = "invites"
		return nil
	}
	read := func(ctx context.Context, req chatUpgradeInventoryRequest) (chatUpgradeInventory, error) {
		snapshot, err := collectRetainedChatInventory(ctx, store, req)
		if err != nil {
			return snapshot, err
		}
		return roundTripRetainedChatInventory(t, snapshot, store.DiskID)
	}
	roomOnly, err := read(t.Context(), chatUpgradeInventoryRequest{})
	if err != nil || roomOnly.Room == nil || roomOnly.Room.ID != room.ID || roomOnly.Room.Backend != "" || len(roomOnly.Plan.Targets) != 0 {
		t.Fatalf("read-only room preview: %+v, %v", roomOnly, err)
	}
	request := chatUpgradeInventoryRequest{Participants: true}
	preview, err := read(t.Context(), request)
	if err != nil || len(preview.Plan.Targets) != 1 {
		t.Fatalf("retained participant preview: %+v, %v", preview, err)
	}
	target := preview.Plan.Targets[0]
	if target.Run.ID != "" || target.Running || target.ChatFolders[0].Inode == 0 || target.ChatFolders[1].Inode == 0 {
		t.Fatalf("an absent box must remain stopped and both folders need preservation: %+v", target)
	}
	// Such a member is reported only to a host that can name the command.
	named := chatUpgradeInventoryRequest{Participants: true, MemberBlock: true}
	box := filepath.Join(store.Disk, "config", "boxes", "worker.yaml")
	released := bytes.Replace(manifest, []byte("schema_version: 2"), []byte("schema_version: 1"), 1) // as v0.5.0 stores it
	if err := os.WriteFile(box, bytes.Replace(released, []byte("agent: none"), []byte("agent: gemini"), 1), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := read(t.Context(), named); err != nil || got.MemberBlock == nil || *got.MemberBlock != (upgradeMemberBlock{Box: "worker"}) {
		t.Fatalf("a member with Gemini: %+v, %v", got.MemberBlock, err)
	}
	if _, err := read(t.Context(), request); err == nil || !strings.Contains(err.Error(), "the Gemini CLI was removed") {
		t.Fatalf("a member with Gemini, no command: %v", err)
	}
	if err := os.WriteFile(box, bytes.ReplaceAll(manifest, []byte(cfg.ID), []byte(managedchat.NewID())), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := read(t.Context(), named); err == nil || !strings.Contains(err.Error(), "does not match its active membership") {
		t.Fatalf("another box with the member's name: %v", err)
	}
	if err := os.Remove(box); err != nil {
		t.Fatal(err)
	}
	if got, err := read(t.Context(), named); err != nil || got.MemberBlock == nil || *got.MemberBlock != (upgradeMemberBlock{Box: "worker", Gone: true, ID: member.ID}) {
		t.Fatalf("a member without a box: %+v, %v", got.MemberBlock, err)
	}
	if _, err := read(t.Context(), request); err == nil || !strings.Contains(err.Error(), "does not match its active membership") {
		t.Fatalf("a member without a box, no command: %v", err)
	}
	if err := os.WriteFile(box, manifest, 0600); err != nil {
		t.Fatal(err)
	}
	bound := readRetainedChatInventory
	t.Cleanup(func() { readRetainedChatInventory = bound })
	readRetainedChatInventory = func(ctx context.Context, _ *retainedChatReader, _ *spaceconfig.Bootstrap, participants bool, approved chatDataUpgradePlan, _ io.Writer) (chatUpgradeInventory, error) {
		return read(ctx, chatUpgradeInventoryRequest{Participants: participants, Approved: approved})
	}
	ctx := context.WithValue(t.Context(), retainedChatInventoryKey{}, &retainedChatReader{})
	boot := &spaceconfig.Bootstrap{Name: store.Space, DiskID: store.DiskID}
	if err := recheckChatDataUpgrade(ctx, boot, io.Discard, preview.Plan, preview.Plan); err != nil {
		t.Fatal(err)
	}
	// If neither move was approved or attempted, an ordinary folder
	// appearing after approval must be shown on a fresh invocation.
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir, err := layout.SpaceBundleDir(boot.Name)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	interactive := spaceUpgradeVMInteractive
	t.Cleanup(func() { spaceUpgradeVMInteractive = interactive })
	spaceUpgradeVMInteractive = func(*cobra.Command) bool { return true }
	absentLeaves := []string{filepath.Join(store.Disk, memberLeaf), filepath.Join(store.Disk, clientLeaf)}
	for _, path := range absentLeaves {
		if err := os.Rename(path, path+"-fixture-before"); err != nil {
			t.Fatal(err)
		}
	}
	first := &cobra.Command{}
	first.SetContext(ctx)
	first.SetIn(strings.NewReader("y\n"))
	first.SetErr(io.Discard)
	approved, err := prepareChatDataUpgrade(first, boot)
	if err != nil || len(approved.Targets) != 1 || approved.Targets[0].ChatFolders != (managedchat.ParticipantFolderMoves{}) {
		t.Fatalf("approve an absent participant without folder moves: %+v, %v", approved, err)
	}
	newClient := absentLeaves[1]
	if err := os.Mkdir(newClient, 0700); err != nil {
		t.Fatal(err)
	}
	if err := verifyChatDataBeforeVMRemoval(context.WithValue(ctx, chatDataUpgradeApproval{}, *approved), boot, io.Discard); err == nil {
		t.Fatal("late folder allowed removal before it was reviewed")
	}
	refreshed, err := collectRetainedChatInventory(ctx, store, chatUpgradeInventoryRequest{Participants: true, Approved: *approved})
	if err != nil || len(refreshed.Plan.Targets) != 1 || refreshed.Plan.Targets[0].ChatFolders[1].Inode == 0 {
		t.Fatalf("next invocation did not preview the new folder: %+v, %v", refreshed, err)
	}
	move := refreshed.Plan.Targets[0].ChatFolders[1]
	var notice strings.Builder
	second := &cobra.Command{}
	second.SetContext(ctx)
	second.SetIn(strings.NewReader("n\n"))
	second.SetErr(&notice)
	if _, err := prepareChatDataUpgrade(second, boot); !errors.Is(err, errChatDataUpgradeDeclined) ||
		!strings.Contains(notice.String(), move.Saved) {
		t.Fatalf("next invocation did not offer new sibling on decline: %v, %q", err, &notice)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(newClient), move.Saved)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("decline moved the new folder: %v", err)
	}
	if err := os.Remove(newClient); err != nil {
		t.Fatal(err)
	}
	for _, path := range absentLeaves {
		if err := os.Rename(path+"-fixture-before", path); err != nil {
			t.Fatal(err)
		}
	}
	original := filepath.Join(store.Disk, memberLeaf)
	if err := os.Rename(original, original+"-fixture-previous"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(original, 0700); err != nil {
		t.Fatal(err)
	}
	if err := recheckChatDataUpgrade(ctx, boot, io.Discard, preview.Plan, preview.Plan); err == nil {
		t.Fatal("a replaced empty folder kept the original VM removal consent")
	}
	if got, err := os.ReadFile(filepath.Join(store.Disk, clientLeaf, "sentinel")); err != nil || string(got) != "ordinary data" {
		t.Fatalf("read-only inspection changed the retained client folder: %q, %v", got, err)
	}
	if err := os.Remove(original); err != nil {
		t.Fatal(err)
	}
	saved := filepath.Join(filepath.Dir(original), target.ChatFolders[0].Saved)
	if err := os.Rename(original+"-fixture-previous", saved); err != nil {
		t.Fatal(err)
	}
	request.Approved = preview.Plan
	interrupted, err := read(t.Context(), request)
	if err != nil || !preview.Plan.covers(interrupted.Plan) || len(interrupted.Plan.Targets) != 1 || interrupted.Plan.Targets[0] != target {
		t.Fatalf("interrupted absent move lost original consent: %+v, %v", interrupted, err)
	}
	if err := os.Rename(saved, saved+"-fixture-previous"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(saved, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := collectRetainedChatInventory(t.Context(), store, request); err == nil {
		t.Fatal("a replaced sibling matched the original folder")
	}
	if got, err := os.ReadFile(filepath.Join(store.Disk, clientLeaf, "sentinel")); err != nil || string(got) != "ordinary data" {
		t.Fatalf("refusal changed the second folder: %q, %v", got, err)
	}
	if err := os.Remove(saved); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(saved+"-fixture-previous", saved); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "linux" {
		return // Folder preservation and native projection moves run on the Linux controller.
	}
	if err := store.PreserveParticipantFolders(cfg.Name, interrupted.Plan.Targets[0].ChatFolders); err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"member data", "ordinary data"} {
		saved := filepath.Join(filepath.Dir(original), target.ChatFolders[i].Saved, "sentinel")
		if got, err := os.ReadFile(saved); err != nil || string(got) != want {
			t.Fatalf("preserved folder %d: %q, %v", i, got, err)
		}
	}
	// The legacy projection still belongs to this member. A custom
	// profile edit may affect the next inspection, including with empty
	// destinations, but cannot mix two feature sets in this inspection.
	catalogs := t.TempDir()
	for _, kind := range []string{"agents", "features", "capabilities"} {
		if err := os.Mkdir(filepath.Join(catalogs, kind), 0700); err != nil {
			t.Fatal(err)
		}
	}
	profile := filepath.Join(catalogs, "agents", "custom.yaml")
	base := "name: custom\nimage: agentbox\ncommand: custom\n"
	if err := os.WriteFile(profile, []byte(base+"requires_features: [yolo.chat.skill]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg.Agent, cfg.Account, cfg.Features = "custom", "fixture", nil
	manifest, err = yaml.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := safepath.WriteFile(store.Disk, "config/boxes/worker.yaml", manifest, 0600); err != nil {
		t.Fatal(err)
	}
	editAfterCapture := true
	reads := 0
	newBoxStateResolver = func() boxstate.Resolver {
		reads++
		if editAfterCapture {
			if err := os.WriteFile(profile, []byte(base), 0600); err != nil {
				t.Fatal(err)
			}
			editAfterCapture = false
		}
		return boxstate.Resolver{ListContainers: func(context.Context, string) ([]container.Container, error) { return nil, nil }}
	}
	parent := t.TempDir()
	if stable, err := readRetainedChatSnapshot(t.Context(), store, request, catalogs, parent); err != nil || !preview.Plan.covers(stable.Plan) {
		t.Fatalf("profile edit changed a captured preview: %+v, %v", stable, err)
	}
	if _, err := readRetainedChatSnapshot(t.Context(), store, request, catalogs, parent); err == nil || !strings.Contains(err.Error(), "Restore its original chat-capable declaration") {
		t.Fatalf("later read retained removed profile eligibility: %v", err)
	}
	if _, err := readRetainedChatSnapshot(t.Context(), store, request, filepath.Join(catalogs, "absent"), parent); err == nil || reads != 2 {
		t.Fatalf("failed snapshot reached participant inventory: reads=%d, err=%v", reads, err)
	}
	if entries, err := os.ReadDir(parent); err != nil || len(entries) != 0 {
		t.Fatalf("private catalog copies remained: %v, %v", entries, err)
	}
	if native, err := store.VerifyRetainedParticipant(room, member); err != nil || native {
		t.Fatalf("preview changed the member projection: %t, %v", native, err)
	}
	approvedMove := interrupted.Plan.Targets[0]
	legacyMember, err := room.RevokeTarget(approvedMove.Member)
	if err != nil || legacyMember.BoxID != approvedMove.BoxID {
		t.Fatalf("decoded plan lost the approved member: %v", err)
	}
	beforeMove, err := os.Stat(filepath.Join(store.Disk, legacy))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.MoveLegacyProjection(room, legacyMember); err != nil {
		t.Fatal(err)
	}
	afterMove, err := os.Stat(filepath.Join(store.Disk, memberLeaf))
	if err != nil || !os.SameFile(beforeMove, afterMove) {
		t.Fatalf("approved move did not retain the legacy credential directory: %v", err)
	}
	if native, err := store.VerifyRetainedParticipant(room, legacyMember); err != nil || !native {
		t.Fatalf("legacy projection was not moved: %t, %v", native, err)
	}
}

func TestRetainedChatInspectorCleansOnlyTheSelectedVM(t *testing.T) {
	for _, path := range []string{"accepted", "declined", "inspection failed", "selection changed"} {
		t.Run(path, func(t *testing.T) {
			boot := imageUpdateFixture(t)
			approved := chatDataUpgradePlan{Disk: boot.DiskID}
			var events []string
			selected := *boot
			reader := &retainedChatReader{selected: &selected, binary: "inspector", cleanup: func() {
				events = append(events, "cleanup")
			}}
			ctx := context.WithValue(t.Context(), retainedChatInventoryKey{}, reader)
			ctx = context.WithValue(ctx, chatDataUpgradeApproval{}, approved)
			previous := readRetainedChatInventory
			t.Cleanup(func() { readRetainedChatInventory = previous })
			inspectionError := errors.New("retained inventory failed")
			readRetainedChatInventory = func(context.Context, *retainedChatReader, *spaceconfig.Bootstrap, bool, chatDataUpgradePlan, io.Writer) (chatUpgradeInventory, error) {
				events = append(events, "read")
				if path == "inspection failed" {
					return chatUpgradeInventory{}, inspectionError
				}
				return chatUpgradeInventory{Plan: approved}, nil
			}
			switch path {
			case "accepted":
				if err := verifyChatDataBeforeVMRemoval(ctx, boot, io.Discard); err != nil {
					t.Fatal(err)
				}
				events = append(events, "remove")
				boot.Generation = "successor"
			case "inspection failed":
				if err := verifyChatDataBeforeVMRemoval(ctx, boot, io.Discard); !errors.Is(err, inspectionError) {
					t.Fatalf("inspection returned %v", err)
				}
			case "selection changed":
				boot.Generation = "successor"
			}
			if err := boot.Save(); err != nil {
				t.Fatal(err)
			}
			reader.closeRetained(ctx)
			reader.closeRetained(ctx)
			want := map[string]string{
				"accepted": "read cleanup remove", "declined": "cleanup",
				"inspection failed": "read cleanup", "selection changed": "",
			}
			if got := strings.Join(events, " "); got != want[path] {
				t.Fatalf("inspector events = %q, want %q", got, want[path])
			}
		})
	}
}
