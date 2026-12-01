package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spaceenv"
	vmhost "github.com/leogr/yoloctl/internal/vm"
)

func TestBoxRoleAssignRequiresAppliedACLButCanPrecedeContainer(t *testing.T) {
	const child = "YOLOCTL_TEST_TEMPLATE_ROLE_BEFORE_CONTAINER"
	if os.Getenv(child) != "1" {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestBoxRoleAssignRequiresAppliedACLButCanPrecedeContainer$")
		cmd.Env = append(os.Environ(), child+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("native fixture: %v\n%s", err, out)
		}
		return
	}
	store, inv := roomRuntimeFixture(t)
	if store.UID == 0 {
		store.UID = 1000
	}
	if store.GID == 0 {
		store.GID = 1000
	}
	if err := spaceenv.Configure(spaceenv.Context{
		Schema: 1, Space: "work", DiskID: store.DiskID, DiskUUID: "fixture", DiskMount: store.Disk,
		ConfigDir: filepath.Join(store.Disk, "config"), CatalogDir: spaceenv.CatalogRoot, HostConfigRoot: filepath.Join(store.Disk, "host"),
		UID: store.UID, GID: store.GID, Bundle: "fixture", Generation: "fixture",
	}); err != nil {
		t.Fatal(err)
	}
	cfg := &agentbox.Config{Name: "ivy", ID: managedchat.NewID(), Space: "work", Agent: "none", Account: "none",
		Image: "fixture", Workdir: agentbox.NewEphemeralWorkdir("ivy")}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	inv.Declarations[cfg.Name] = cfg.ID
	room, err := ensureManagedRoom(store, chatRuntimeRequest{DefaultHuman: "person", backend: managedchat.ServerBackendFirecracker}, inv)
	if err != nil {
		t.Fatal(err)
	}
	room, err = store.Enroll(managedchat.Box{Name: cfg.Name, ID: cfg.ID}, room.Generation, inv)
	if err != nil {
		t.Fatal(err)
	}
	proof, err := store.Render(room)
	if err != nil {
		t.Fatal(err)
	}
	fake := &fakeChatControl{applied: proof, features: []string{"unix-listeners", "control-reload", "acl-revoke", "server-presence"}}
	fake.applied.Generation--
	control := fake.serve(t, store)
	locked := false
	acquireBoxRoleLock = func(_ context.Context, space string, exclusive bool) (func(), error) {
		if space != cfg.Space || !exclusive || locked {
			t.Fatalf("incorrect native role lock: %s exclusive=%v held=%v", space, exclusive, locked)
		}
		locked = true
		return func() { locked = false }, nil
	}
	statusServiceControlFn = func(context.Context, string, *managedchat.Room) (managedchat.Control, error) {
		if !locked {
			t.Fatal("server ACL was checked outside the role lock")
		}
		return control, nil
	}
	nativeChatStoreFn = func() (managedchat.Store, error) { return store, nil }
	newBoxStateResolver = func() boxstate.Resolver {
		return boxstate.Resolver{
			ListSpaces: func(context.Context) ([]vmhost.Instance, error) {
				return []vmhost.Instance{{Name: "work", Status: "Running"}}, nil
			},
			ListContainers: func(context.Context, string) ([]container.Container, error) { return nil, nil },
		}
	}
	gateCalls := 0
	run := func(boxID string, gateErr error) (boxRoleReceipt, error) {
		t.Helper()
		ctx := controller.WithEffectGate(t.Context(), func(_ context.Context, intent controller.EffectIntent) error {
			gateCalls++
			if !locked || !reflect.DeepEqual(intent, chatIntent("", cfg.Name)) {
				t.Fatalf("role effect gate requires the lock and chat scope: locked=%v intent=%+v", locked, intent)
			}
			return gateErr
		})
		cmd := newRootCmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetArgs([]string{"box", "role", "assign", cfg.Name, "--space", cfg.Space, "--channel", "#space",
			"--role", "builtin/chat-reviewer", "--expect-channel", room.ChannelCatalog()[0].ID, "--expect-member", room.Members[0].ID, "--expect-box", boxID, "--json"})
		err := cmd.ExecuteContext(ctx)
		var receipt boxRoleReceipt
		if err == nil {
			if err := json.Unmarshal(out.Bytes(), &receipt); err != nil {
				t.Fatal(err)
			}
		}
		return receipt, err
	}
	if _, err := run(cfg.ID, nil); err == nil || !strings.Contains(err.Error(), "verify applied channel access") {
		t.Fatalf("stale server generation: %v", err)
	}
	fake.mu.Lock()
	fake.applied = proof
	fake.mu.Unlock()
	if _, err := run(managedchat.NewID(), nil); err == nil || !strings.Contains(err.Error(), "declaration changed") {
		t.Fatalf("stale declaration: %v", err)
	}
	if gateCalls != 0 {
		t.Fatal("stale role assignment reached the effect gate")
	}
	refused := errors.New("role assignment effects refused")
	if _, err := run(cfg.ID, refused); !errors.Is(err, refused) || gateCalls != 1 {
		t.Fatalf("role effect refusal: calls=%d err=%v", gateCalls, err)
	}
	before, err := store.Load()
	if err != nil || len(before.ChannelRoles) != 0 {
		t.Fatalf("refusal wrote an assignment: %v", err)
	}
	receipt, err := run(cfg.ID, nil)
	if err != nil || gateCalls != 2 || receipt.Delivery != "applied" || receipt.Generation != room.Generation || receipt.Digest == "" {
		t.Fatalf("pre-start role receipt = %+v, %v", receipt, err)
	}

	room, err = store.CreateChannel(room.ID, "#review", room.Generation, inv)
	if err != nil {
		t.Fatal(err)
	}
	room, err = store.ArchiveChannel(room.ID, room.ChannelCatalog()[1].ID, "5828f45c-8d70-4ecd-83e4-73a24efd1c23", room.Generation, inv)
	if err != nil {
		t.Fatal(err)
	}
	proof, err = store.Render(room)
	if err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	fake.applied = proof
	fake.mu.Unlock()
	if _, err := run(cfg.ID, nil); err == nil || !strings.Contains(err.Error(), "verify applied channel access") || gateCalls != 2 {
		t.Fatalf("matching generation without settled channel state: calls=%d err=%v", gateCalls, err)
	}
	if err := store.SettleChannelLifecycle(room); err != nil {
		t.Fatal(err)
	}
	receipt, err = run(cfg.ID, nil)
	if err != nil || gateCalls != 3 || receipt.Delivery != "applied" || receipt.Generation != room.Generation {
		t.Fatalf("settled generation using fresh room read: %+v, %v", receipt, err)
	}
}
