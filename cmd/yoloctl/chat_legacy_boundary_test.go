package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/legacychat"
	"github.com/leogr/yoloctl/internal/managedchat"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/leogr/yoloctl/internal/vmwire"
	"github.com/spf13/cobra"
)

// A room an earlier release stored on its server box gets the one remedy at
// every ordinary chat boundary: no effect is admitted, nothing is written and
// the VM is never asked.
func TestLegacyRoomGetsTheOneRemedyAtEveryBoundary(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	store, inventory := roomRuntimeFixture(t)
	room := legacyManagedRoom(t, store, chatRuntimeRequest{DefaultHuman: "person"}, inventory)
	want := legacychat.Remedy("work")
	oldStore, oldResolver, oldPortable, oldStatus, oldObserve := nativeChatStoreFn, newBoxStateResolver, portableChatSupported, statusServiceControlFn, observeEnsureChatService
	t.Cleanup(func() {
		nativeChatStoreFn, newBoxStateResolver, portableChatSupported, statusServiceControlFn, observeEnsureChatService = oldStore, oldResolver, oldPortable, oldStatus, oldObserve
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
	portableChatSupported = func(context.Context, *container.Client) (bool, error) {
		t.Fatal("a legacy room asked the VM for its chat media")
		return false, nil
	}
	statusServiceControlFn = func(context.Context, string, *managedchat.Room) (managedchat.Control, error) {
		t.Fatal("a legacy room reached the service control")
		return managedchat.Control{}, nil
	}
	observeEnsureChatService = func(context.Context, *container.Client, *managedchat.Room) (vmwire.UnitProcess, error) {
		t.Fatal("a legacy room observed the service unit")
		return vmwire.UnitProcess{}, nil
	}
	before, err := os.ReadFile(filepath.Join(store.Disk, layout.ChatManifest))
	if err != nil {
		t.Fatal(err)
	}
	ctx := controller.WithEffectGate(t.Context(), func(_ context.Context, intent controller.EffectIntent) error {
		t.Fatalf("a legacy room admitted an effect: %+v", intent.Scope)
		return nil
	})
	for method, input := range map[string]any{
		"chat.ensure":   chatEnsurePayload{chatRuntimeRequest: chatRuntimeRequest{DefaultHuman: "person"}, ExplicitOpen: true},
		"chat.nickname": chatRuntimeRequest{Nickname: "renamed"},
		"chat.revoke":   chatRuntimeRequest{MemberID: "worker"},
	} {
		payload, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := runControllerChatRuntime(ctx, controller.Request{Method: method, Space: "work", Payload: payload}, io.Discard, io.Discard); err == nil || err.Error() != want {
			t.Errorf("%s: %v", method, err)
		}
	}
	if _, err := selectChatRoomBackend(ctx, "work", store); err == nil || err.Error() != want {
		t.Errorf("restart selection: %v", err)
	}
	if _, err := openManagedChatConnection(ctx, "work", store); err == nil || err.Error() != want {
		t.Errorf("chat connection: %v", err)
	}
	if _, err := chatSystemControl(ctx, "work"); !errors.Is(err, legacychat.ErrRoom) {
		t.Errorf("Activity delivery: %v", err)
	}

	// Status stays readable: the room, the remedy once, no claims.
	status, err := observeManagedChatRoom(ctx, "work", store, room, nil)
	if err != nil || status.Room == nil || status.Room.ID != room.ID || status.ServerReady || status.SetupRequired || status.RuntimeApplied ||
		len(status.Pending) != 1 || status.Pending[0] != want || status.UploadIDs != managedchat.UploadIDsUnknown {
		t.Fatalf("legacy status %+v, %v", status, err)
	}
	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&out)
	if err := writeChatStatus(cmd, status); err != nil {
		t.Fatal(err)
	}
	if strings.Count(out.String(), want) != 1 || strings.Contains(out.String(), "chat ensure") || strings.Contains(out.String(), "recreate") {
		t.Fatalf("human status:\n%s", out.String())
	}
	if err := legacychat.FromStatus(status); err == nil || err.Error() != want {
		t.Fatalf("the status does not carry the remedy to its readers: %v", err)
	}
	after, err := os.ReadFile(filepath.Join(store.Disk, layout.ChatManifest))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("a legacy room was written: %v", err)
	}
}
