package agentbox

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"testing"

	"github.com/leogr/yoloctl/internal/agentboximage"
	"github.com/leogr/yoloctl/internal/boxdata"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/features"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/openshell"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"gopkg.in/yaml.v3"
)

func TestChatServerSaveRejectsForeignImageWithoutPublishing(t *testing.T) {
	// Native context is intentionally installed once per process. Keep this
	// private-filesystem fixture out of the rest of the package's host tests.
	if os.Getenv("YOLOCTL_TEST_CHAT_NATIVE_SAVE") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestChatServerSaveRejectsForeignImageWithoutPublishing$")
		cmd.Env = append(os.Environ(), "YOLOCTL_TEST_CHAT_NATIVE_SAVE=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("native save fixture: %v\n%s", err, out)
		}
		return
	}
	disk := t.TempDir()
	if err := os.Mkdir(filepath.Join(disk, "config"), 0700); err != nil {
		t.Fatal(err)
	}
	uid, gid := os.Geteuid(), os.Getegid()
	if uid == 0 {
		uid = 1000
	}
	if gid == 0 {
		gid = 1000
	}
	s := managedchat.Store{Disk: disk, DiskID: NewIdentity(), UID: uid, GID: gid}
	i := managedchat.Inventory{Complete: true, Declarations: map[string]string{}, Runtime: map[string]bool{}}
	r, err := s.Ensure("", "person", i)
	if err != nil {
		t.Fatal(err)
	}
	r, err = s.EnableRuntime(r.Generation, i)
	if err != nil {
		t.Fatal(err)
	}
	if err := spaceenv.Configure(spaceenv.Context{Schema: 1, Space: "work", DiskID: s.DiskID, DiskUUID: "fixture", DiskMount: disk, ConfigDir: filepath.Join(disk, "config"), CatalogDir: spaceenv.CatalogRoot, HostConfigRoot: filepath.Join(disk, "host"), UID: uid, GID: gid, Bundle: "fixture", Generation: "fixture"}); err != nil {
		t.Fatal(err)
	}
	spaceenv.UseCatalogSnapshot(filepath.Join(disk, "catalogs"))
	c := &Config{Name: r.Server.Name, ID: r.Server.ID, Space: "work", Agent: "none", Account: "none", Image: agentboximage.RefAgentbox, Workdir: NewEphemeralWorkdir(r.Server.Name), Features: []string{"yolo.chat.skill"}, SessionCommand: ChatServerCommand()}
	if names, err := RuntimeFeatures(c); err != nil || !slices.Contains(names, features.ChatFeature) || slices.Contains(names, features.ChatRuntime) {
		t.Fatalf("reserved server selected participant image: %v, %v", names, err)
	}
	personal := *c
	personal.Name, personal.ID = "personal", NewIdentity()
	personal.Workdir = NewEphemeralWorkdir(personal.Name)
	if names, err := RuntimeFeatures(&personal); err != nil || !slices.Contains(names, features.ChatRuntime) || slices.Contains(names, features.ChatFeature) {
		t.Fatalf("personal use of identical argv selected server image: %v, %v", names, err)
	}
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(c.Path())
	if err != nil {
		t.Fatal(err)
	}
	c.ID = "" // editor omission cannot evade the reserved identity check
	c.Image = "unrelated/server:1"
	if err := c.Save(); err == nil {
		t.Fatal("foreign server image was saved")
	}
	after, err := os.ReadFile(c.Path())
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("rejected save changed native declaration", err)
	}
	if c.ID != r.Server.ID {
		t.Fatal("identity removal escaped immutability")
	}
	ordinary := &Config{Name: "ordinary", Space: "work", Agent: "none", Account: "none", Image: agentboximage.RefAgentbox, Workdir: NewEphemeralWorkdir("ordinary")}
	if err := ordinary.Save(); err != nil || ordinary.ID == "" {
		t.Fatal("new native declaration did not get an identity", err)
	}
}

func TestMountedChatVerificationAllowsUnrelatedDataMountEdits(t *testing.T) {
	if os.Getenv("YOLOCTL_TEST_MOUNTED_CHAT_NATIVE") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestMountedChatVerificationAllowsUnrelatedDataMountEdits$")
		cmd.Env = append(os.Environ(), "YOLOCTL_TEST_MOUNTED_CHAT_NATIVE=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("mounted chat fixture: %v\n%s", err, out)
		}
		return
	}
	disk := t.TempDir()
	if err := os.Mkdir(filepath.Join(disk, "config"), 0700); err != nil {
		t.Fatal(err)
	}
	uid, gid := os.Geteuid(), os.Getegid()
	if uid == 0 {
		uid = 1000
	}
	if gid == 0 {
		gid = 1000
	}
	cfg, runtime := chatRuntimeFixture()
	cfg.Features = []string{"yolo.chat.skill"}
	s := managedchat.Store{Disk: disk, DiskID: NewIdentity(), UID: uid, GID: gid}
	inventory := managedchat.Inventory{Complete: true, Declarations: map[string]string{cfg.Name: cfg.ID}, Runtime: map[string]bool{}}
	room, err := s.Ensure("", "person", inventory)
	if err != nil {
		t.Fatal(err)
	}
	room, err = s.EnableRuntime(room.Generation, inventory)
	if err != nil {
		t.Fatal(err)
	}
	room, err = s.Enroll(managedchat.Box{Name: cfg.Name, ID: cfg.ID}, room.Generation, inventory)
	if err != nil {
		t.Fatal(err)
	}
	if err := spaceenv.Configure(spaceenv.Context{Schema: 1, Space: cfg.Space, DiskID: s.DiskID, DiskUUID: "fixture", DiskMount: disk, ConfigDir: filepath.Join(disk, "config"), CatalogDir: spaceenv.CatalogRoot, HostConfigRoot: filepath.Join(disk, "host"), UID: uid, GID: gid, Bundle: "fixture", Generation: "fixture"}); err != nil {
		t.Fatal(err)
	}
	spaceenv.UseCatalogSnapshot(filepath.Join(disk, "catalogs"))
	cfg.chatLayout = managedchat.FixedLayout
	if err := refreshChatProjection(cfg); err != nil {
		t.Fatal(err)
	}
	folders, err := s.ReadParticipantFolders(managedchat.Box{Name: cfg.Name, ID: cfg.ID})
	if err != nil {
		t.Fatal(err)
	}
	runtime.Labels[managedchat.RoomLabel] = room.ID
	runtime.Labels[managedchat.LayoutLabel] = managedchat.FixedLayout
	runtime.Labels[managedchat.DiskLabel] = s.DiskID
	runtime.Labels[managedchat.MemberInodeLabel] = strconv.FormatUint(folders.Member, 10)
	runtime.Labels[managedchat.ClientInodeLabel] = strconv.FormatUint(folders.Client, 10)
	delete(runtime.Labels, managedchat.MemberLabel)
	delete(runtime.Labels, managedchat.RoleLabel)
	runtime.Mounts = nil
	for _, bind := range cfg.chat.Binds {
		runtime.Mounts = append(runtime.Mounts, container.DetailMount{Source: bind.Source, Destination: bind.Target, ReadOnly: bind.ReadOnly})
	}
	for _, mount := range []struct {
		folder, target string
		ro             bool
	}{
		{managedchat.MemberDataFolder, managedchat.MemberDataMount, true},
		{managedchat.ClientDataFolder, managedchat.ClientDataMount, false},
	} {
		relative, err := layout.BoxDataLeafRelative(cfg.Name, mount.folder)
		if err != nil {
			t.Fatal(err)
		}
		runtime.Mounts = append(runtime.Mounts, container.DetailMount{Source: filepath.Join(disk, relative), Destination: mount.target, ReadOnly: mount.ro})
	}
	cfg.DataMounts = boxdata.Declarations{"reports": boxdata.ReadWrite}
	if err := VerifyChatRuntime(cfg, runtime); err != nil {
		t.Fatalf("ordinary recreate preflight rejected unchanged chat authority: %v", err)
	}
	if err := VerifyDataMountRuntime(cfg, runtime); err == nil {
		t.Fatal("retained start accepted data bind drift")
	}
	client := runtime.Mounts[len(runtime.Mounts)-1]
	runtime.Mounts = runtime.Mounts[:len(runtime.Mounts)-1]
	if err := VerifyChatRuntime(cfg, runtime); err == nil {
		t.Fatal("chat verification accepted a missing client store")
	}
	client.Source = filepath.Join(disk, "foreign")
	runtime.Mounts = append(runtime.Mounts, client)
	if err := VerifyChatRuntime(cfg, runtime); err == nil {
		t.Fatal("chat verification accepted a foreign client store")
	}
}

func TestOnlyDeclaredChatClaimsNativeParticipantFolders(t *testing.T) {
	const child = "YOLOCTL_TEST_DECLARED_CHAT_ALLOCATION"
	if os.Getenv(child) != "1" {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestOnlyDeclaredChatClaimsNativeParticipantFolders$")
		cmd.Env = append(os.Environ(), child+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("native feature fixture: %v\n%s", err, out)
		}
		return
	}
	disk := t.TempDir()
	if err := os.Mkdir(filepath.Join(disk, "config"), 0700); err != nil {
		t.Fatal(err)
	}
	uid, gid := os.Geteuid(), os.Getegid()
	if uid == 0 {
		uid = 1000
	}
	if gid == 0 {
		gid = 1000
	}
	id := NewIdentity()
	if err := spaceenv.Configure(spaceenv.Context{Schema: 1, Space: "work", DiskID: id, DiskUUID: "fixture", DiskMount: disk,
		ConfigDir: filepath.Join(disk, "config"), CatalogDir: spaceenv.CatalogRoot, HostConfigRoot: filepath.Join(disk, "host"),
		UID: uid, GID: gid, Bundle: "fixture", Generation: "fixture"}); err != nil {
		t.Fatal(err)
	}
	spaceenv.UseCatalogSnapshot(filepath.Join(disk, "catalogs"))
	cfg := &Config{Name: "worker", ID: NewIdentity(), Space: "work", Agent: "none", Account: "none", Image: agentboximage.RefAgentbox, Workdir: NewEphemeralWorkdir("worker")}
	cfg.Features = []string{"pi"}
	// Abort both real allocation calls at the native creation prerequisite,
	// after any allocation-time save and before image or container effects.
	for _, eligible := range []bool{false, true} {
		candidate := *cfg
		candidate.Name = "plain"
		candidate.SchemaVersion, candidate.ID, candidate.Features = SchemaVersion, "", nil
		if eligible {
			candidate.Name = "eligible"
			candidate.Features = []string{participantChatFeature}
		}
		candidate.Workdir = NewEphemeralWorkdir(candidate.Name)
		raw, err := yaml.Marshal(&candidate)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join("config", "boxes", candidate.Name+".yaml")
		if err := safepath.WriteFile(disk, path, raw, 0600); err != nil {
			t.Fatal(err)
		}
		existing, err := Load(cfg.Space, candidate.Name)
		if err != nil {
			t.Fatal(err)
		}
		creator := (LiveApplier{}).WithNativeCreationRelease(openshell.QualifiedRelease{}, nil)
		if err := creator.Create(t.Context(), existing, nil); err == nil {
			t.Fatal("fixture unexpectedly reached native effects")
		}
		persisted, err := os.ReadFile(filepath.Join(disk, path))
		if err != nil {
			t.Fatal(err)
		}
		saved, err := Load(cfg.Space, candidate.Name)
		if err != nil {
			t.Fatal(err)
		}
		if eligible {
			if saved.ID == "" || saved.ID != existing.ID {
				t.Fatal("eligible manifest was not identified before allocation")
			}
		} else if !bytes.Equal(raw, persisted) || saved.ID != "" {
			t.Fatal("plain manifest was rewritten during native allocation")
		}
	}
	for _, agent := range []string{"claude", "codex", "opencode", "pi", "agy"} {
		candidate := *cfg
		candidate.Agent, candidate.Account, candidate.Features = agent, "fixture", nil
		if names, err := RuntimeFeatures(&candidate); err != nil || slices.Contains(names, features.ChatRuntime) {
			t.Fatalf("plain %s selected chat: %v, %v", agent, names, err)
		}
		candidate.Features = []string{participantChatFeature}
		if names, err := RuntimeFeatures(&candidate); err != nil || !slices.Contains(names, features.ChatRuntime) {
			t.Fatalf("eligible %s lost chat: %v, %v", agent, names, err)
		}
	}

	names, err := RuntimeFeatures(cfg)
	if err != nil || len(names) != 1 || names[0] != "pi" {
		t.Fatalf("plain Pi image features = %v, %v", names, err)
	}
	opts := container.RunOptions{Labels: map[string]string{}}
	if err := addChatRunOptions(cfg, &opts); err != nil || len(opts.Mounts) != 0 || len(opts.Labels) != 0 || len(opts.Env) != 0 {
		t.Fatalf("plain allocation added chat: %+v, %v", opts, err)
	}
	if _, err := os.Stat(filepath.Join(disk, layout.ChatEndpointReservation)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("plain allocation reserved an endpoint: %v", err)
	}
	storage := boxdata.Storage{Disk: disk, UID: uid, GID: gid}
	folders := []string{managedchat.MemberDataFolder, managedchat.ClientDataFolder}
	if err := storage.Ensure(cfg.Name, folders); err != nil {
		t.Fatal(err)
	}
	for _, folder := range folders {
		rel, err := layout.BoxDataLeafRelative(cfg.Name, folder)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(disk, rel, "sentinel"), []byte(folder), 0600); err != nil {
			t.Fatal(err)
		}
	}
	moves, err := PreviewChatFolderPreservation(cfg)
	if err != nil || moves != (managedchat.ParticipantFolderMoves{}) {
		t.Fatalf("plain declaration reviewed ordinary folders as chat: %+v, %v", moves, err)
	}
	cfg.Features = append(cfg.Features, participantChatFeature)
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	moves, err = PreviewChatFolderPreservation(cfg)
	if err != nil || moves[0].Inode == 0 || moves[1].Inode == 0 {
		t.Fatalf("saved feature hid unowned folders: %+v, %v", moves, err)
	}
	if runtime.GOOS != "linux" {
		return // Folder preservation runs on the Linux controller.
	}
	s := nativeChatProjectionStore(cfg)
	if err := s.PreserveParticipantFolders(cfg.Name, moves); err != nil {
		t.Fatal(err)
	}
	if err := ValidateChatAllocation(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	box := managedchat.Box{Name: cfg.Name, ID: cfg.ID}
	projection, err := s.ParticipantProjection(box, true)
	if err != nil || !projection.Fixed || projection.RoomID == "" || len(projection.Binds) != 1 || !projection.Binds[0].ReadOnly {
		t.Fatalf("declared chat projection = %+v, %v", projection, err)
	}
	if _, err := s.PrepareParticipantAllocation(box, false, false); err != nil {
		t.Fatal(err)
	}
	for i, move := range moves {
		rel, err := layout.BoxDataLeafRelative(cfg.Name, move.Saved)
		if err != nil {
			t.Fatal(err)
		}
		if raw, err := os.ReadFile(filepath.Join(disk, rel, "sentinel")); err != nil || string(raw) != folders[i] {
			t.Fatalf("preserved %s = %q, %v", folders[i], raw, err)
		}
	}
}
