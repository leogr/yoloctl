package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/legacychat"
	"github.com/leogr/yoloctl/internal/managedchat"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/leogr/yoloctl/internal/vmservice"
	"github.com/leogr/yoloctl/internal/vmwire"
)

// A new room always selects the VM service the media answer for; an
// existing service room keeps its spelling; a room an earlier release
// stored names space upgrade and asks the VM nothing.
func TestChatServiceBackendSelection(t *testing.T) {
	supported := portableChatSupported
	t.Cleanup(func() { portableChatSupported = supported })
	uncertain := errors.New("capability reply lost")
	for _, tc := range []struct {
		name          string
		room          string
		legacyMedia   bool
		capabilityErr error
		calls         int
		want          managedchat.ServerBackend
		wantErr       error
	}{
		{name: "legacy room", room: "legacy", wantErr: legacychat.ErrRoom},
		{name: "new room", calls: 1, want: managedchat.ServerBackendVM},
		{name: "new room on older Firecracker media", legacyMedia: true, calls: 1, want: managedchat.ServerBackendFirecracker},
		{name: "portable room on older media", room: "portable", legacyMedia: true, calls: 1, wantErr: vmservice.ErrChatServiceUnsupported},
		{name: "new room without the service", capabilityErr: vmservice.ErrChatServiceUnsupported, calls: 1, wantErr: vmservice.ErrChatServiceUnsupported},
		{name: "ambiguous new room", capabilityErr: uncertain, calls: 1, wantErr: uncertain},
		{name: "unqualified persisted service", room: "service", capabilityErr: vmservice.ErrChatServiceUnsupported, calls: 1, wantErr: vmservice.ErrChatServiceUnsupported},
		{name: "qualified persisted service", room: "service", calls: 1, want: managedchat.ServerBackendFirecracker},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, inventory := roomRuntimeFixture(t)
			var probes int
			portableChatSupported = func(context.Context, *container.Client) (bool, error) {
				probes++
				return !tc.legacyMedia, tc.capabilityErr
			}
			switch tc.room {
			case "legacy":
				legacyManagedRoom(t, store, chatRuntimeRequest{DefaultHuman: "person"}, inventory)
			case "service", "portable":
				backend := managedchat.ServerBackendFirecracker
				if tc.room == "portable" {
					backend = managedchat.ServerBackendVM
				}
				if _, err := store.EnsureBackend("", "person", inventory, backend); err != nil {
					t.Fatal(err)
				}
			}
			backend, err := selectChatRoomBackend(t.Context(), "work", store)
			if backend != tc.want || probes != tc.calls || !errors.Is(err, tc.wantErr) || (tc.wantErr == nil && err != nil) {
				t.Fatalf("backend %q, %d probes, error %v", backend, probes, err)
			}
			if tc.room == "legacy" && err.Error() != legacychat.Remedy("work") {
				t.Fatalf("legacy remedy: %v", err)
			}
			if tc.room == "" {
				if _, err := store.Load(); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("qualification wrote room state: %v", err)
				}
			}
		})
	}
}

func TestChatServiceReservationAndUnsupportedOpener(t *testing.T) {
	store, inventory := roomRuntimeFixture(t)
	room, err := ensureManagedRoom(store, chatRuntimeRequest{DefaultHuman: "person", backend: managedchat.ServerBackendFirecracker}, inventory)
	if err != nil {
		t.Fatal(err)
	}
	if room.Backend != managedchat.ServerBackendFirecracker || room.Schema != 2 || len(room.Channels) != 1 || !room.Prepared || !room.RuntimeEnabled {
		t.Fatalf("service reservation: %+v", room)
	}
	again, err := ensureManagedRoom(store, chatRuntimeRequest{backend: managedchat.ServerBackendFirecracker}, inventory)
	if err != nil || again.ID != room.ID || again.Server != room.Server {
		t.Fatalf("service reservation changed: %+v, %v", again, err)
	}
	if _, err := store.EnsureBackend("", "person", inventory, managedchat.ServerBackendVM); err == nil {
		t.Fatal("replaced a service reservation with another spelling")
	}
	_, err = inspectOrEnsureChat(t.Context(), chatRuntimeRequest{}, false, func(_ context.Context, method string, _ chatRuntimeRequest) (managedchat.Status, error) {
		if method != "chat.status" {
			t.Fatalf("unsupported service asked for %s", method)
		}
		return managedchat.Status{Room: room, VMImageRequired: true}, nil
	})
	if !errors.Is(err, vmservice.ErrChatServiceUnsupported) {
		t.Fatalf("open error: %v", err)
	}
}

func TestChatServiceExplicitOpenReachesEffectGateWithoutAnImageRequest(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	store, _ := roomRuntimeFixture(t)
	oldStore, oldResolver := nativeChatStoreFn, newBoxStateResolver
	supported := portableChatSupported
	t.Cleanup(func() {
		nativeChatStoreFn, newBoxStateResolver = oldStore, oldResolver
		portableChatSupported = supported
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
	state := &imageWarmState{enabled: true}
	ctx := context.WithValue(t.Context(), warmKey{}, state)
	beforeWrite := errors.New("fixture stopped before a native mutation")
	ctx = controller.WithEffectGate(ctx, func(context.Context, controller.EffectIntent) error { return beforeWrite })
	payload, err := json.Marshal(chatEnsurePayload{chatRuntimeRequest: chatRuntimeRequest{DefaultHuman: "person"}, ExplicitOpen: true})
	if err != nil {
		t.Fatal(err)
	}
	handled, err := runControllerChatRuntime(ctx, controller.Request{Method: "chat.ensure", Space: "work", Payload: payload}, io.Discard, io.Discard)
	if !handled || !errors.Is(err, beforeWrite) || state.box != "" {
		t.Fatalf("ensure did not bypass image preparation: handled=%v err=%v warm box=%q", handled, err, state.box)
	}
	if _, err := store.Load(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("room was reserved before the effect gate: %v", err)
	}
}

func TestChatServiceOpenOnlyEnsuresAnInactiveUnit(t *testing.T) {
	previous := statusServiceControlFn
	t.Cleanup(func() { statusServiceControlFn = previous })
	store, inventory := roomRuntimeFixture(t)
	room, err := ensureManagedRoom(store, chatRuntimeRequest{DefaultHuman: "person", backend: managedchat.ServerBackendFirecracker}, inventory)
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{"failed", "inactive", "activating"} {
		t.Run(state, func(t *testing.T) {
			statusServiceControlFn = func(context.Context, string, *managedchat.Room) (managedchat.Control, error) {
				return chatServiceControlForProcess(nil, room, vmwire.UnitProcess{State: state})
			}
			status, err := observeManagedChatRoom(t.Context(), "work", store, room, nil)
			if err != nil {
				t.Fatal(err)
			}
			called := false
			_, _ = inspectOrEnsureChat(t.Context(), chatRuntimeRequest{}, false, func(_ context.Context, method string, _ chatRuntimeRequest) (managedchat.Status, error) {
				if method == "chat.status" {
					return status, nil
				}
				called = true
				return managedchat.Status{}, errors.New("fixture stopped before ensure")
			})
			if called != (state == "inactive") || !strings.Contains(strings.Join(status.Pending, " "), stateLabel(state)) {
				t.Fatalf("%s gave setup=%v, pending=%v, ensure=%v", state, status.SetupRequired, status.Pending, called)
			}
		})
	}
}

func stateLabel(state string) string {
	if state == "inactive" {
		return "stopped"
	}
	return state
}

func TestChatExplicitOpenFieldOnlyBelongsToEnsure(t *testing.T) {
	for _, method := range []string{"chat.status", "chat.nickname", "chat.attach-target", "chat.enroll", "chat.revoke"} {
		for _, value := range []string{"false", "null", "true"} {
			t.Run(method+"/"+value, func(t *testing.T) {
				handled, err := runControllerChatRuntime(t.Context(), controller.Request{
					Method: method, Space: "work", Payload: []byte(`{"explicit_open":` + value + `}`),
				}, io.Discard, io.Discard)
				if !handled || err == nil || err.Error() != "invalid managed chat request" {
					t.Fatalf("method accepted the ensure-only field: handled=%v error=%v", handled, err)
				}
			})
		}
	}
}

func TestChatOpenKeepsMediaRemedyWithAnUnsettledArchive(t *testing.T) {
	store, inventory := roomRuntimeFixture(t)
	room, err := ensureManagedRoom(store, chatRuntimeRequest{DefaultHuman: "person", backend: managedchat.ServerBackendVM}, inventory)
	if err != nil {
		t.Fatal(err)
	}
	room, err = store.CreateChannel(room.ID, "#review", room.Generation, inventory)
	if err != nil {
		t.Fatal(err)
	}
	room, err = store.ArchiveChannel(room.ID, room.ChannelCatalog()[1].ID, "5828f45c-8d70-4ecd-83e4-73a24efd1c23", room.Generation, inventory)
	if err != nil {
		t.Fatal(err)
	}
	previous := statusServiceControlFn
	t.Cleanup(func() { statusServiceControlFn = previous })
	const remedy = "recreate the Lima space to install its chat profile"
	statusServiceControlFn = func(context.Context, string, *managedchat.Room) (managedchat.Control, error) {
		return managedchat.Control{}, chatUnsupportedStatus{message: remedy}
	}
	status, err := observeManagedChatRoom(t.Context(), "work", store, room, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(status.Pending) != 2 || !strings.Contains(status.Pending[0], "explicit chat ensure") || status.Pending[1] != remedy {
		t.Fatalf("expected both status observations, got %+v", status.Pending)
	}
	raw, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	var observed managedchat.Status
	if err := json.Unmarshal(raw, &observed); err != nil {
		t.Fatal(err)
	}
	for _, passive := range []bool{false, true} {
		_, err := inspectOrEnsureChat(t.Context(), chatRuntimeRequest{}, passive,
			func(_ context.Context, method string, _ chatRuntimeRequest) (managedchat.Status, error) {
				if method != "chat.status" {
					t.Fatalf("open attempted %s with unsupported media", method)
				}
				return observed, nil
			})
		if !errors.Is(err, vmservice.ErrChatServiceUnsupported) || err.Error() != remedy {
			t.Fatalf("passive=%v open returned %v, want %q", passive, err, remedy)
		}
	}
}

func TestChatFileLimitWithoutRoomRefusesBeforeImageWarmup(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	store, _ := roomRuntimeFixture(t)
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
	ctx := context.WithValue(t.Context(), warmKey{}, &imageWarmState{enabled: true})
	ctx = controller.WithEffectGate(ctx, func(context.Context, controller.EffectIntent) error {
		t.Fatal("changing the limit without a room reached the effect gate")
		return nil
	})
	payload, err := json.Marshal(chatRuntimeRequest{ArtifactMaxBytes: vmwire.ChatArtifactLimit})
	if err != nil {
		t.Fatal(err)
	}
	handled, err := runControllerChatRuntime(ctx, controller.Request{Method: "chat.ensure", Space: "work", Payload: payload}, io.Discard, io.Discard)
	if !handled || err == nil || err.Error() != "create the room first with yoloctl chat ensure --space work" {
		t.Fatalf("handled=%v, error=%v, want the ordinary chat ensure remedy", handled, err)
	}
	if _, err := store.Load(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("changing the limit wrote room state: %v", err)
	}
}

// The controller creates a room only on a selected service: without one
// nothing is written, and a service room is created with its catalog.
func TestNewRoomRequiresASelectedService(t *testing.T) {
	store, inventory := roomRuntimeFixture(t)
	if _, err := ensureServiceRoom(store, "", "person", inventory, "", 0); err == nil {
		t.Fatal("a first write without a selected service was accepted")
	}
	if _, err := store.Load(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a refused first write left a manifest: %v", err)
	}
	room, err := ensureServiceRoom(store, "", "person", inventory, managedchat.ServerBackendVM, 0)
	if err != nil || room.Schema != 2 || room.Backend != managedchat.ServerBackendVM || len(room.Channels) == 0 {
		t.Fatalf("new service room: %+v, %v", room, err)
	}
}
