package main

import (
	"context"
	"errors"
	"io"
	"os"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/leogr/yoloctl/internal/vmwire"
)

func TestManagedChatStateRegistryIsAdminOnlyAndReceipted(t *testing.T) {
	for _, method := range []string{"chat.state.get", "chat.state.ensure", "chat.state.enroll", "chat.state.revoke"} {
		op, ok := controllerOperations[method]
		if !ok || op.BoxAllowed || op.Mutates != (method != "chat.state.get") {
			t.Fatal("unsafe chat operation classification", method)
		}
		req := controller.Request{ID: "0123456789abcdef", Method: method, Space: "work"}
		if err := controller.Authorize(controller.Principal{Box: "operator", Incarnation: "live"}, req, "work", controllerOperations); err == nil {
			t.Fatal("operator reached unfinished chat state API")
		}
		if err := controller.Authorize(controller.Principal{}, req, "work", controllerOperations); err != nil {
			t.Fatal(err)
		}
	}
	for _, cmd := range newRootCmd().Commands() {
		if cmd.Name() == "chat" {
			t.Fatal("worker CLI exposed host-only chat orchestration")
		}
	}
}

func TestManagedChatInventoryRefusesPartialRuntime(t *testing.T) {
	valid := boxstate.Box{Name: "coder", Declaration: boxstate.DeclarationDeclared, Runtime: boxstate.RuntimeMissing,
		Config: &agentbox.Config{Name: "coder", ID: agentbox.NewIdentity()}}
	if _, err := chatInventory([]boxstate.Box{valid}); err != nil {
		t.Fatal(err)
	}
	for _, runtime := range []boxstate.RuntimeState{boxstate.RuntimeUnknown, boxstate.RuntimeUnavailable} {
		bad := valid
		bad.Runtime = runtime
		if _, err := chatInventory([]boxstate.Box{bad}); err == nil {
			t.Fatal("partial runtime accepted", runtime)
		}
	}
	if _, err := chatInventory([]boxstate.Box{valid, valid}); err == nil {
		t.Fatal("duplicate inventory accepted")
	}
	valid.Declaration = boxstate.DeclarationInvalid
	if _, err := chatInventory([]boxstate.Box{valid}); err == nil {
		t.Fatal("partial declarations accepted")
	}
}

func TestBoxCopyDoesNotCloneChatDeclarationIdentity(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	source := &agentbox.Config{Name: "source", Space: "work", ID: agentbox.NewIdentity(),
		Agent: "none", Account: "none", Image: "img:1", Workdir: agentbox.Workdir{Mode: agentbox.WorkdirModeEphemeral}}
	opts, _, err := copyOptionsFromSource(copyChanged(), agentboxCreateOptions{}, source, "work", "copy")
	if err != nil {
		t.Fatal(err)
	}
	opts.workdir = agentbox.NewEphemeralWorkdir(opts.Name)
	copy, _, err := buildAgentboxConfig(t.Context(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if copy.ID != "" {
		t.Fatal("box copy inherited a chat enrollment identity")
	}
}

// The private first write qualifies the installed pair and saves the cap that
// public ensure selects. Without the pair nothing is written.
func TestPrivateChatEnsureQualifiesTheFirstWrite(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	store, _ := roomRuntimeFixture(t)
	oldStore, oldResolver, oldPortable, oldLimit, oldPair := nativeChatStoreFn, newBoxStateResolver, portableChatSupported, newChatArtifactLimitFn, requireInstalledChatPairFn
	t.Cleanup(func() {
		nativeChatStoreFn, newBoxStateResolver, portableChatSupported, newChatArtifactLimitFn, requireInstalledChatPairFn = oldStore, oldResolver, oldPortable, oldLimit, oldPair
	})
	nativeChatStoreFn = func() (managedchat.Store, error) { return store, nil }
	newBoxStateResolver = func() boxstate.Resolver {
		return boxstate.Resolver{
			ListSpaces: func(context.Context) ([]vmhost.Instance, error) {
				return []vmhost.Instance{{Name: "work", Status: "Running"}}, nil
			},
			ListContainers: func(context.Context, string) ([]container.Container, error) { return nil, nil },
		}
	}
	portableChatSupported = func(context.Context, *container.Client) (bool, error) { return true, nil }
	newChatArtifactLimitFn = func(_ context.Context, _ string, s managedchat.Store, _ managedchat.ServerBackend) (int, error) {
		if _, err := s.Load(); !errors.Is(err, os.ErrNotExist) {
			return 0, err
		}
		return vmwire.ChatArtifactLimit, nil
	}
	missing := errors.New("the installed chat pair is missing")
	requireInstalledChatPairFn = func(context.Context) error { return missing }
	ensure := func() error {
		req := controller.Request{Method: "chat.state.ensure", Space: "work", Payload: []byte(`{"human":"person"}`)}
		_, err := runControllerChatState(effectCtx(t), req, io.Discard)
		return err
	}
	if err := ensure(); !errors.Is(err, missing) {
		t.Fatalf("a first write without the pair: %v", err)
	}
	if _, err := store.Load(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a refused first write left a manifest: %v", err)
	}
	requireInstalledChatPairFn = func(context.Context) error { return nil }
	if err := ensure(); err != nil {
		t.Fatal(err)
	}
	room, err := store.Load()
	if err != nil || room.Backend != managedchat.ServerBackendVM || room.ArtifactMaxBytes != vmwire.ChatArtifactLimit {
		t.Fatalf("private first write %+v, %v", room, err)
	}
}
