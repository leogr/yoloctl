package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/legacychat"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spaceenv"
	vmhost "github.com/leogr/yoloctl/internal/vm"
)

const destroyFenceChild = "YOLOCTL_TEST_DESTROY_FENCE"

// Before the first move record, an exact active member of a room that still
// has to move keeps its declaration, login files and membership: both destroy
// forms get the one remedy before any stop, removal or declaration change.
// The native controller is configured once per process, so a child runs it.
func TestDestroyKeepsAMemberOfARoomThatHasToMove(t *testing.T) {
	if os.Getenv(destroyFenceChild) != "" {
		destroyFenceNative(t)
		return
	}
	runNativeChild(t, "TestDestroyKeepsAMemberOfARoomThatHasToMove", destroyFenceChild)
}

// nativeChatFenceSpace configures this child process as the native
// controller of space "work" on a fresh store, with every runtime call
// failing loudly and an empty running space.
func nativeChatFenceSpace(t *testing.T) (managedchat.Store, managedchat.Inventory) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	store, inventory := roomRuntimeFixture(t)
	store.Space = "work"
	uid, gid := os.Geteuid(), os.Getegid()
	if uid == 0 {
		uid = 1000
	}
	if gid == 0 {
		gid = 1000
	}
	if err := spaceenv.Configure(spaceenv.Context{
		Schema: 1, Space: "work", DiskID: store.DiskID, DiskUUID: "fixture", DiskMount: store.Disk,
		ConfigDir: filepath.Join(store.Disk, "config"), CatalogDir: spaceenv.CatalogRoot,
		HostConfigRoot: filepath.Join(store.Disk, "host"), UID: uid, GID: gid,
		Bundle: "fixture", Generation: "fixture",
	}); err != nil {
		t.Fatal(err)
	}
	oldStore, oldResolver := nativeChatStoreFn, newBoxStateResolver
	t.Cleanup(func() { nativeChatStoreFn, newBoxStateResolver = oldStore, oldResolver })
	nativeChatStoreFn = func() (managedchat.Store, error) { return store, nil }
	newBoxStateResolver = func() boxstate.Resolver {
		return boxstate.Resolver{
			ListSpaces: func(context.Context) ([]vmhost.Instance, error) {
				return []vmhost.Instance{{Name: "work", Status: "Running"}}, nil
			},
			ListContainers: func(context.Context, string) ([]container.Container, error) { return nil, nil },
		}
	}
	dir := t.TempDir()
	for _, tool := range []string{"nerdctl", "limactl"} {
		if err := os.WriteFile(filepath.Join(dir, tool), []byte("#!/bin/sh\necho unexpected runtime call >&2\nexit 97\n"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return store, inventory
}

// runNativeChild runs name again in a child process with env set, and
// requires its PASS line.
func runNativeChild(t *testing.T, name, env string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^"+name+"$", "-test.v")
	cmd.Env = append(os.Environ(), env+"=1")
	if out, err := cmd.CombinedOutput(); err != nil || !bytes.Contains(out, []byte("--- PASS: "+name)) {
		t.Fatalf("native child %s: %v\n%s", name, err, out)
	}
}

func destroyFenceNative(t *testing.T) {
	store, inventory := nativeChatFenceSpace(t)
	room, err := ensureManagedRoom(store, chatRuntimeRequest{backend: managedchat.ServerBackendVM, Human: "person"}, inventory)
	if err != nil {
		t.Fatal(err)
	}
	worker := &agentbox.Config{Name: "worker", Space: "work", ID: agentbox.NewIdentity(), Agent: "none", Account: "none",
		Image: defaultAgentboxImage, Workdir: agentbox.NewEphemeralWorkdir("worker")}
	if err := worker.Save(); err != nil {
		t.Fatal(err)
	}
	inventory.Declarations["worker"] = worker.ID
	if _, err := store.Enroll(managedchat.Box{Name: "worker", ID: worker.ID}, room.Generation, inventory); err != nil {
		t.Fatal(err)
	}
	room = rewriteLegacyRoom(t, store, loadRoom(t, store))
	declaration, err := layout.BoxPath("work", "worker")
	if err != nil {
		t.Fatal(err)
	}
	savedDeclaration, err := os.ReadFile(declaration)
	if err != nil {
		t.Fatal(err)
	}
	savedManifest, err := store.VerifiedManifest()
	if err != nil {
		t.Fatal(err)
	}
	want := legacychat.Remedy("work")
	for _, args := range [][]string{{"worker", "--space", "work", "--force"}, {"worker", "--space", "work", "--force", "--keep-manifest"}} {
		cmd := newAgentboxDestroyCmd()
		cmd.SetArgs(args)
		cmd.SetOut(&bytes.Buffer{})
		cmd.SetErr(&bytes.Buffer{})
		cmd.SilenceUsage, cmd.SilenceErrors = true, true
		if err := cmd.ExecuteContext(t.Context()); err == nil || err.Error() != want {
			t.Fatalf("box destroy %v: %v", args, err)
		}
		if got, err := os.ReadFile(declaration); err != nil || !bytes.Equal(got, savedDeclaration) {
			t.Fatalf("box destroy %v changed the declaration: %v", args, err)
		}
		if got, err := store.VerifiedManifest(); err != nil || !bytes.Equal(got, savedManifest) {
			t.Fatalf("box destroy %v changed the room: %v", args, err)
		}
		if err := store.Verify(loadRoom(t, store)); err != nil {
			t.Fatalf("box destroy %v touched the login files the move verifies: %v", args, err)
		}
	}
	// Controls: an unrelated box and another identity under the name pass.
	if err := checkChatDestroyMigration("other", agentbox.NewIdentity()); err != nil {
		t.Fatalf("an unrelated box was fenced: %v", err)
	}
	if err := checkChatDestroyMigration("worker", agentbox.NewIdentity()); err != nil {
		t.Fatalf("another identity under the member's name was fenced: %v", err)
	}
	if !legacychat.Is(room) {
		t.Fatal("the fixture room is not a room that has to move")
	}
}
