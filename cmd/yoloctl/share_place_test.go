package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/devcontainer"
	"github.com/leogr/yoloctl/internal/followview"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/session"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/strictyaml"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/leogr/yoloctl/internal/vmapi"
)

// sharesElsewhere puts every share at a place of its own and returns the folder
// that stands for the computer and the one that stands for the VM's places.
// What a test writes below the first is the VM's own at the shares' names.
func sharesElsewhere(t *testing.T) (computer, vm string) {
	t.Helper()
	computer, vm = canonicalTempDir(t), canonicalTempDir(t)
	place := vmapi.SharePlace
	t.Cleanup(func() { vmapi.SharePlace = place })
	vmapi.SharePlace = func(share string) string { return vm + strings.TrimPrefix(share, computer) }
	return computer, vm
}

func writeTree(t *testing.T, files map[string]string) {
	t.Helper()
	for name, content := range files {
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDevcontainerPortsComeFromTheSharesPlace(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	computer, vm := sharesElsewhere(t)
	vmapi.SharePlace = func(share string) string { return filepath.Join(vm, "share-"+filepath.Base(share)) }
	project := filepath.Join(computer, "code", "app")
	const file = "/.devcontainer/devcontainer.json"
	writeTree(t, map[string]string{
		project + file:                `{"forwardPorts": [1111]}`,
		vm + "/share-app" + file:      `{"forwardPorts": [2222]}`,
		vm + "/share-code/app" + file: `{"forwardPorts": [3333]}`,
	})
	shares := &spaceconfig.Config{Name: "work", DefaultAccount: "me", AccountDiskID: strings.Repeat("0", 31) + "1", DefaultWorkdir: project, Mounts: []spaceconfig.Mount{{Source: project, Writable: true}}}
	opts := agentboxCreateOptions{Space: "work", workdir: agentbox.Workdir{Mode: agentbox.WorkdirModeHost, Source: project, Canonical: project}}
	// Alone, and with a share added around it, which has another place.
	for _, port := range []int{2222, 3333} {
		if err := shares.Save(); err != nil {
			t.Fatal(err)
		}
		if got, err := workdirDevcontainer(t.Context(), opts); err != nil || got == nil || !slices.Equal(got.ForwardPorts, []devcontainer.PortMapping{{Published: port, Target: port}}) {
			t.Errorf("ports %+v, %v", got, err)
		}
		shares.Mounts = append(shares.Mounts, spaceconfig.Mount{Source: computer + "/code"})
	}
	if err := os.RemoveAll(vm + "/share-code/app/.devcontainer"); err != nil {
		t.Fatal(err)
	}
	if got, err := workdirDevcontainer(t.Context(), opts); err != nil || got != nil {
		t.Errorf("without a file: %+v, %v", got, err)
	}
	opts.workdir.Canonical = computer + "/other"
	if got, err := workdirDevcontainer(t.Context(), opts); err != nil || got != nil {
		t.Errorf("in no share: %+v, %v", got, err)
	}
}

// The reader in the VM knows the share, and the computer the space.
func TestFollowNamesAShareThatIsNotInTheVM(t *testing.T) {
	followSeams(t)
	const code, file = "/code", "/code/app/doc.md"
	followGrants = func(context.Context, string) (followview.VMAccess, error) {
		return followview.VMAccess{Roots: []string{code}}, nil
	}
	followCommand = func(ctx context.Context, _ string, args ...string) *exec.Cmd {
		return localFollowGuest(t, ctx, args...)
	}
	const want = "file (/code/app/doc.md) is shared with space work, but the shared folder /code isn't in the VM. Check that /code is a real folder on this computer, then restart the space: yoloctl space stop work && yoloctl space start work"
	if _, err := followVMReader("work", file).Read(t.Context(), followview.Query{}); err == nil || err.Error() != want {
		t.Errorf("read: %v", err)
	}
}

func TestOperatorPathsListTheSharesPlace(t *testing.T) {
	computer, vm := sharesElsewhere(t)
	writeTree(t, map[string]string{
		vm + "/code/app/src/file": "", vm + "/code/app/setup": "", vm + "/code/lib/x/file": "",
		computer + "/code/app/of-the-vm/file": "",
	})
	if err := os.Symlink("src", vm+"/code/app/symlink"); err != nil {
		t.Fatal(err)
	}
	code, lib := computer+"/code", computer+"/code/lib"
	mounts := []container.DetailMount{{Source: code + "/app", Destination: "/workdir"}}
	for _, shares := range [][]spaceconfig.Mount{
		{{Source: code, Writable: true}},
		{{Source: lib, Writable: true}, {Source: code, Writable: true}},
	} {
		grants := &spaceconfig.Config{Mounts: shares}
		for _, tc := range []struct {
			flag, prefix string
			want         []string
		}{
			{"workdir", "s", []string{"src/"}},
			{"workdir", "/workdir/", []string{"/workdir/src/"}},
			{"mount", "/workdir/s", []string{"/workdir/setup", "/workdir/src/", "/workdir/symlink"}},
			{"workdir", code + "/", []string{code + "/app/", code + "/lib/"}},
			{"workdir", lib + "/", []string{lib + "/x/"}},
			{"workdir", "/workdir/of", nil},
			{"workdir", "/etc/", nil},
			{"mount", "/workdir/src:/x", nil},
		} {
			got := operatorPaths(completionRequest{Flag: tc.flag, Prefix: tc.prefix}, "/workdir", mounts, grants)
			var names []string
			for _, value := range got.Values {
				name, _, _ := strings.Cut(value, "\t")
				names = append(names, name)
			}
			if !slices.Equal(names, tc.want) || got.Directive&cobra.ShellCompDirectiveNoFileComp == 0 {
				t.Errorf("%d shares, --%s %s: %q (%v), want %q", len(shares), tc.flag, tc.prefix, names, got.Directive, tc.want)
			}
		}
	}
	// The share's own name, whose folder isn't in the VM.
	grants := &spaceconfig.Config{Mounts: []spaceconfig.Mount{{Source: code, Writable: true}, {Source: code + "x", Writable: true}}}
	if got := operatorPaths(completionRequest{Flag: "workdir", Prefix: code}, "/workdir", mounts, grants); len(got.Values) != 1 || !strings.HasPrefix(got.Values[0], code+"/\t") {
		t.Errorf("the share itself: %q", got.Values)
	}
}

// Each share has its place, and comes after the one around it, whatever order was
// saved.
func TestASpaceGivesItsSharesTheirPlaces(t *testing.T) {
	shortYoloctlHome(t)
	boot := imageUpdateFixture(t)
	root := canonicalTempDir(t)
	code, lib, other := root+"/code", root+"/code/lib", root+"/other"
	boot.Mounts = []spaceconfig.Mount{{Source: lib}, {Source: other}, {Source: code}}
	want := []vmhost.Mount{{Location: code, MountPoint: vmapi.SharePlace(code)}, {Location: lib, MountPoint: vmapi.SharePlace(code) + "/lib"}, {Location: other, MountPoint: vmapi.SharePlace(other)}}
	if mounts, err := controllerMounts(boot); err != nil || len(mounts) < 3 || !slices.Equal(mounts[:3], want) {
		t.Errorf("%+v, %v", mounts, err)
	}
}

// The host resolves a further mount that the edit named anew. One that the box
// had stays as it was written, also when it moved or its mode changed.
func TestHostResolvesEditedMounts(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	real, had := canonicalTempDir(t), canonicalTempDir(t)
	link, old := filepath.Join(canonicalTempDir(t), "link"), filepath.Join(canonicalTempDir(t), "old")
	for name, target := range map[string]string{link: real, old: had} {
		if err := os.Symlink(target, name); err != nil {
			t.Fatal(err)
		}
	}
	doc := func(mounts string) []byte {
		return []byte("schema_version: 1\nagent_session: {resume: last}\nworkdir:\n  mode: host\n  source: " + real + "\n  canonical: " + real + "\nmounts:\n" + mounts)
	}
	before := doc("  - {source: " + old + ", target: /old}\n")
	after := doc("  - {source: " + link + "/sub, target: /new}\n  - {source: " + old + ", target: /moved, read_only: true}\n  - {type: tmpfs, target: /scratch, size: 1g}\n  - {source: relative, target: /r}\n")
	got, err := resolveEditedMounts(before, after, controllerPathTestDiskID)
	if want := map[string]string{link + "/sub": real + "/sub"}; err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("resolved %q, %v, want %q", got, err, want)
	}
	cfg := &agentbox.Config{Workdir: agentbox.NewEphemeralWorkdir(), Mounts: []agentbox.Mount{{Source: link + "/sub", Target: "/new"}, {Source: old, Target: "/moved"}}}
	if err := settleEditedBinds(&agentbox.Config{Workdir: cfg.Workdir}, cfg, "", got); err != nil || cfg.Mounts[0].Source != real+"/sub" || cfg.Mounts[1].Source != old {
		t.Errorf("settled %+v, %v", cfg.Mounts, err)
	}
	managed := doc("  - {source: " + layout.AccountDiskMount(controllerPathTestDiskID) + ", target: /x}\n")
	if _, err := resolveEditedMounts(before, managed, controllerPathTestDiskID); err == nil || !strings.Contains(err.Error(), "intersects") {
		t.Errorf("managed storage: %v", err)
	}
	if got, err := resolveEditedMounts(before, []byte("["), controllerPathTestDiskID); err != nil || got != nil {
		t.Errorf("a text that the controller refuses: %q, %v", got, err)
	}
}

// The VM doesn't have the symlink. What the computer found behind it is saved.
func TestAnEditedMountIsSavedAsTheComputerResolvedIt(t *testing.T) {
	sessionStepFixture(t, "opencode")
	path, err := layout.BoxPath("work", "coder")
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := agentbox.ParseManifest(before)
	if err != nil {
		t.Fatal(err)
	}
	folder, link := canonicalTempDir(t), filepath.Join(canonicalTempDir(t), "link")
	if err := os.Symlink(folder, link); err != nil {
		t.Fatal(err)
	}
	cfg.Mounts = append(cfg.Mounts, agentbox.Mount{Source: link, Target: "/linked"})
	after, err := strictyaml.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	editFixture(t, before)
	writeFailingEditFixture(t, after, "0", false)
	cmd := &cobra.Command{}
	cmd.SetContext(t.Context())
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	target := controllerTarget{Space: "work", DiskID: controllerPathTestDiskID, Call: func(ctx context.Context, req controller.Request, streams controller.ClientIO) error {
		if req.Method == "box.edit.get" {
			return json.NewEncoder(streams.Out).Encode(editDocument{Revision: "current", Data: before})
		}
		if err := os.Remove(link); err != nil {
			t.Fatal(err)
		}
		ctx = controller.WithEffectGate(ctx, func(context.Context, controller.EffectIntent) error { return nil })
		_, err := runControllerDocument(ctx, req, "")
		return err
	}}
	err = editThroughController(cmd, target, "box.edit", []string{"coder"})
	saved, readErr := os.ReadFile(path)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if !strings.Contains(string(saved), "source: "+folder+"\n") || strings.Contains(string(saved), link) {
		t.Errorf("saved after %v, want the mount from %s:\n%s", err, folder, saved)
	}
}

// Up to its permission an attach ends with its client. What it opens after that
// has the fail-safe, because the client can be gone.
func TestAnAttachOutlivesItsClientOnlyAfterThePermission(t *testing.T) {
	cfg, client, _ := nativeStartCallerFixture(t, false)
	outlives := func(ctx context.Context) bool { return strings.Contains(fmt.Sprint(ctx), "outlivesClientKey") }
	unit, probe, binary, check, prepare := holderUnitStateFn, probeVMMarkerFn, ensureVMBinaryFn, container.CheckFolderFn, prepareNativeExistingStart
	t.Cleanup(func() {
		holderUnitStateFn, probeVMMarkerFn, ensureVMBinaryFn, container.CheckFolderFn, prepareNativeExistingStart = unit, probe, binary, check, prepare
	})
	holderUnitStateFn = func(context.Context, *container.Client, string) (bool, error) { return false, nil }
	probeVMMarkerFn = func(context.Context, *container.Client, string) (session.Marker, bool, error) {
		return session.Marker{}, false, nil
	}
	ensureVMBinaryFn = func(context.Context, *container.Client) error { return nil }
	var steps []string
	permitted := false
	container.CheckFolderFn = func(ctx context.Context, _ *spaceconfig.Config, _ string, _ bool) error {
		if outlives(ctx) != permitted {
			t.Errorf("a check with permission %v outlives its client: %v", permitted, !permitted)
		}
		steps = append(steps, fmt.Sprintf("check %v", permitted))
		return nil
	}
	stop := errors.New("the start was reached")
	prepareNativeExistingStart = func(context.Context, *container.Client, *agentbox.Config, bool) (nativePreparedStart, bool, error) {
		return &preparedStartFixture{startCtx: func(ctx context.Context) error {
			if !outlives(ctx) {
				t.Error("the start ends with its client")
			}
			return stop
		}}, true, nil
	}
	ctx := context.WithValue(held(t.Context()), controllerOwnedSetupKey{}, true)
	ctx = context.WithValue(ctx, warmGateKey{}, func() error { permitted = true; return nil })
	ctx = context.WithValue(ctx, warmKey{}, &imageWarmState{enabled: true, entries: map[string]warmImage{}, call: func(context.Context, controller.ImageRequest) (controller.ImageReply, error) {
		return controller.ImageReply{}, nil
	}})
	_, err := ensureAgentSession(ctx, client, cfg.Space, cfg.Name, io.Discard, true, nil, sessionStartOptions{})
	if !errors.Is(err, stop) || !permitted || !slices.Contains(steps, "check false") {
		t.Errorf("%v, steps %q", err, steps)
	}
}

// In the VM a folder of the computer keeps its name: the VM has something else
// there, or a symlink to another place. Whether it exists, only the opener says.
func TestInTheVMAFolderKeepsItsName(t *testing.T) {
	const child = "YOLOCTL_TEST_FOLDER_NAMES_IN_THE_VM"
	if os.Getenv(child) != "1" {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestInTheVMAFolderKeepsItsName$")
		cmd.Env = append(os.Environ(), child+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return
	}
	disk, code, elsewhere := canonicalTempDir(t), canonicalTempDir(t), canonicalTempDir(t)
	if err := spaceenv.Configure(spaceenv.Context{Schema: 1, Space: "work", DiskID: strings.Repeat("a", 32), DiskUUID: "fixture", DiskMount: disk, ConfigDir: filepath.Join(disk, "config"), CatalogDir: spaceenv.CatalogRoot, HostConfigRoot: filepath.Join(disk, "host"), UID: 1000, GID: 1000, Bundle: "fixture", Generation: "fixture", Mounts: []spaceenv.Mount{{Source: code, Writable: true}}}); err != nil {
		t.Fatal(err)
	}
	if err := (&spaceconfig.Config{Name: "work", DefaultAccount: "me", AccountDiskID: strings.Repeat("a", 32), AccountDiskUUID: "fixture", DefaultWorkdir: code, Mounts: []spaceconfig.Mount{{Source: code, Writable: true}}}).Save(); err != nil {
		t.Fatal(err)
	}
	symlink, only := filepath.Join(code, "app"), filepath.Join(code, "only-in-the-vm")
	if err := errors.Join(os.Symlink(elsewhere, symlink), os.Mkdir(only, 0o755)); err != nil {
		t.Fatal(err)
	}
	shared := filepath.Join(code, "shared") // the VM has nothing at this name
	asked := checkFolders(t, only, &container.FolderError{Path: only})
	for folder, message := range map[string]string{symlink + "/": "", shared: "", only: "does not exist on a live space mount"} {
		wd, err := resolveHostWorkdir(t.Context(), "work", folder, false)
		if message == "" && (err != nil || wd.Canonical != filepath.Clean(folder)) || message != "" && (err == nil || !strings.Contains(err.Error(), message)) {
			t.Errorf("%s: %+v, %v", folder, wd, err)
		}
	}
	if len(*asked) != 3 {
		t.Errorf("asked for %q", *asked)
	}
	var made []string
	container.MakeFolderFn = func(_ context.Context, _ *spaceconfig.Config, folder string) error {
		made = append(made, folder)
		return nil
	}
	if _, err := resolveHostWorkdir(t.Context(), "work", only, true); err != nil || !slices.Equal(made, []string{only}) {
		t.Errorf("made %q, %v", made, err)
	}
	// A folder of the VM itself is still resolved.
	if got, _, err := agentbox.ResolveFolder(symlink); err != nil || got != elsewhere {
		t.Errorf("the VM's own: %q, %v", got, err)
	}
}
