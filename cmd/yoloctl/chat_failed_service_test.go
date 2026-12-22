package main

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/operator"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/spaceenv"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/leogr/yoloctl/internal/vmwire"
	"gopkg.in/yaml.v3"
)

func TestFailedChatServiceIsNotReportedAsStopped(t *testing.T) {
	for state, want := range map[string]error{"inactive": errChatServiceStopped, "failed": errChatServiceFailed, "deactivating": nil} {
		_, err := chatServiceControlForProcess(nil, &managedchat.Room{}, vmwire.UnitProcess{State: state})
		if errors.Is(err, errChatServiceStopped) != (want == errChatServiceStopped) || errors.Is(err, errChatServiceFailed) != (want == errChatServiceFailed) {
			t.Errorf("%s service: %v", state, err)
		}
		if state != "inactive" && !strings.Contains(err.Error(), "managed chat service state is "+state) {
			t.Errorf("%s service lost its state: %v", state, err)
		}
	}
}

// The chat service crashed, and an operator box ended by itself, so the saved
// operator grant is out of date. One explicit chat ensure publishes the role
// and starts the service, as it does for a stopped one. The same role change
// at the end of a box command starts nothing and does not fail the command.
func TestOneEnsureStartsAFailedServiceAfterARoleChange(t *testing.T) {
	const child = "YOLOCTL_TEST_FAILED_SERVICE"
	state, call, _ := strings.Cut(os.Getenv(child), "/")
	if state == "" { // the native environment is set once per process
		for _, name := range []string{"inactive/ensure", "failed/ensure", "inactive/box", "failed/box"} {
			t.Run(name, func(t *testing.T) {
				cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestOneEnsureStartsAFailedServiceAfterARoleChange$")
				cmd.Env = append(os.Environ(), child+"="+name)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("%v\n%s", err, out)
				}
			})
		}
		return
	}

	store, inventory := roomRuntimeFixture(t)
	store.Space = "work"
	cfg := &agentbox.Config{SchemaVersion: agentbox.SchemaVersion, Name: "lead", ID: managedchat.NewID(), Space: store.Space,
		Agent: "none", Account: "none", Image: defaultAgentboxImage, Workdir: agentbox.NewEphemeralWorkdir(),
		Features: []string{"yolo.chat.skill"}, Capabilities: []string{operator.Capability}}
	inventory.Declarations[cfg.Name] = cfg.ID
	if err := os.Mkdir(filepath.Join(store.Disk, "config", "accounts"), 0o700); err != nil {
		t.Fatal(err)
	}
	manifest, err := yaml.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := safepath.WriteFile(store.Disk, "config/boxes/lead.yaml", manifest, 0o600); err != nil {
		t.Fatal(err)
	}
	room, err := ensureManagedRoom(store, chatRuntimeRequest{backend: managedchat.ServerBackendVM, DefaultHuman: "person", pairedRoomAccess: true}, inventory)
	if err != nil {
		t.Fatal(err)
	}
	if room, err = store.Enroll(managedchat.Box{Name: cfg.Name, ID: cfg.ID}, room.Generation, inventory); err != nil {
		t.Fatal(err)
	}
	if _, err = store.SetOperators(map[string]bool{room.Members[0].ID: true}, room.Generation, inventory); err != nil {
		t.Fatal(err)
	}
	if err := spaceenv.Configure(spaceenv.Context{Schema: 1, Space: store.Space, DiskID: store.DiskID, DiskUUID: "fixture", DiskMount: store.Disk,
		ConfigDir: filepath.Join(store.Disk, "config"), CatalogDir: spaceenv.CatalogRoot, HostConfigRoot: filepath.Join(store.Disk, "host"),
		UID: store.UID, GID: store.GID, Bundle: "fixture", Generation: "fixture"}); err != nil {
		t.Fatal(err)
	}
	spaceenv.UseCatalogSnapshot(filepath.Join(store.Disk, "catalogs"))
	nativeChatStoreFn = func() (managedchat.Store, error) { return store, nil }
	acquireChatRuntimeLock = func(context.Context, string, bool) (func(), error) { return func() {}, nil }
	requireInstalledChatPairFn = func(context.Context) error { return nil }
	portableChatSupported = func(context.Context, *container.Client) (bool, error) { return true, nil }
	newChatArtifactLimitFn = func(context.Context, string, managedchat.Store, managedchat.ServerBackend) (int, error) {
		return 0, nil
	}
	newBoxStateResolver = func() boxstate.Resolver {
		return boxstate.Resolver{
			ListSpaces: func(context.Context) ([]vmhost.Instance, error) {
				return []vmhost.Instance{{Name: store.Space, Status: "Running"}}, nil
			},
			ListContainers: func(context.Context, string) ([]container.Container, error) { return nil, nil }, // the box ended
		}
	}
	// The role publication observes the service first. The next observation is
	// the first step of starting it.
	starting, observations := errors.New("the service start began"), 0
	observeEnsureChatService = func(context.Context, *container.Client, *managedchat.Room) (vmwire.UnitProcess, error) {
		if observations++; observations > 1 {
			return vmwire.UnitProcess{}, starting
		}
		return vmwire.UnitProcess{State: state}, nil
	}
	notices := captureNotices(t)
	if call == "ensure" {
		ctx := controller.WithEffectGate(t.Context(), func(context.Context, controller.EffectIntent) error { return nil })
		_, err = runControllerChatRuntime(ctx, controller.Request{Method: "chat.ensure", Space: store.Space, Payload: []byte(`{}`)}, io.Discard, io.Discard)
		if !errors.Is(err, starting) {
			t.Fatalf("one chat ensure did not start the %s service: %v", state, err)
		}
	} else {
		boxes, err := newBoxStateResolver().ResolveSpace(t.Context(), store.Space, boxstate.RuntimeInventory)
		if err != nil {
			t.Fatal(err)
		}
		// This publication supersedes one that failed earlier in the operation.
		roles := chatRoleOutcome{failed: errors.New("an earlier role was not applied")}
		for range 2 { // the second one finds no change
			if err := synchronizeChatRoles(roles.in(t.Context()), store.Space, store, boxes, io.Discard); err != nil || observations != 1 {
				t.Fatalf("role change with a %s service: %v, %d observations", state, err, observations)
			}
		}
	}
	saved, err := store.Load()
	if err != nil || saved.Members[0].ChannelOperator {
		t.Fatalf("the ended box kept its operator role: %+v, %v", saved, err)
	}
	if want := map[string]string{"inactive": "is stopped", "failed": "has failed"}[state]; !strings.Contains(notices.String(), want) {
		t.Fatalf("notice does not say that the service %s: %q", want, notices.String())
	}
}
