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
	"github.com/leogr/yoloctl/internal/managedchat"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/leogr/yoloctl/internal/vmservice"
	"github.com/leogr/yoloctl/internal/vmwire"
)

func TestChatServiceBackendRequiresAnExplicitQualifiedOpen(t *testing.T) {
	enabled, supported := newChatServiceRoomsEnabled, chatServiceSupported
	newChatServiceRoomsEnabled = true
	t.Cleanup(func() { newChatServiceRoomsEnabled, chatServiceSupported = enabled, supported })
	uncertain := errors.New("capability reply lost")
	for _, tc := range []struct {
		name          string
		explicit      bool
		room          string
		capabilityErr error
		calls         int
		want          managedchat.ServerBackend
		wantErr       error
	}{
		{name: "passive read"},
		{name: "legacy room", explicit: true, room: "legacy"},
		{name: "explicit open", explicit: true, calls: 1, want: managedchat.ServerBackendFirecracker},
		{name: "unqualified new room", explicit: true, capabilityErr: vmservice.ErrChatServiceUnsupported, calls: 1},
		{name: "ambiguous new room", explicit: true, capabilityErr: uncertain, calls: 1, wantErr: uncertain},
		{name: "unqualified persisted service", room: "service", capabilityErr: vmservice.ErrChatServiceUnsupported, calls: 1, wantErr: vmservice.ErrChatServiceUnsupported},
		{name: "qualified persisted service", room: "service", calls: 1, want: managedchat.ServerBackendFirecracker},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, inventory := roomRuntimeFixture(t)
			var probes int
			chatServiceSupported = func(context.Context, *container.Client) error {
				probes++
				return tc.capabilityErr
			}
			if tc.room != "" {
				var backend managedchat.ServerBackend
				if tc.room == "service" {
					backend = managedchat.ServerBackendFirecracker
				}
				if _, err := store.EnsureBackend("", "person", inventory, backend); err != nil {
					t.Fatal(err)
				}
			}
			backend, err := selectChatRoomBackend(t.Context(), "work", store, tc.explicit)
			if backend != tc.want || probes != tc.calls || !errors.Is(err, tc.wantErr) {
				t.Fatalf("backend %q, %d probes, error %v", backend, probes, err)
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
	if _, err := store.Ensure("", "person", inventory); err == nil {
		t.Fatal("replaced a service reservation with a box-backed room")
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
	enabled, supported := newChatServiceRoomsEnabled, chatServiceSupported
	t.Cleanup(func() {
		nativeChatStoreFn, newBoxStateResolver = oldStore, oldResolver
		newChatServiceRoomsEnabled, chatServiceSupported = enabled, supported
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
	newChatServiceRoomsEnabled = true
	chatServiceSupported = func(context.Context, *container.Client) error { return nil }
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
