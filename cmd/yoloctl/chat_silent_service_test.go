package main

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/leogr/yoloctl/internal/vmwire"
)

// The chat service never answers. Chat ensure names the restart to
// whoever can run it. A cancelled command keeps its own result, and the restart
// itself never advises another restart.
func TestChatEnsureNamesRestartForASilentService(t *testing.T) {
	const (
		fact     = "The chat service in work did not answer within two minutes. "
		host     = fact + "To restart it, run yoloctl chat ensure --restart --space work. This disconnects everyone and keeps the room's history, memberships and credentials."
		operator = fact + "Ask the person on the host to run yoloctl chat ensure --restart --space work for the affected space."
	)
	for _, tc := range []struct {
		name   string
		roles  bool // publishing the roles reaches the silent service first
		cancel bool
		want   string
	}{
		{name: "host", want: host},
		{name: "host, while roles are published", roles: true, want: host},
		{name: "cancelled", cancel: true, want: context.Canceled.Error()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			store, inventory := roomRuntimeFixture(t)
			store.Space = "work"
			if _, err := ensureManagedRoom(store, chatRuntimeRequest{backend: managedchat.ServerBackendVM, Human: "human"}, inventory); err != nil {
				t.Fatal(err)
			}
			oldStore, oldResolver, oldSync, oldPortable := nativeChatStoreFn, newBoxStateResolver, synchronizeChatRolesFn, portableChatSupported
			oldObserve, oldPair, oldControl := observeEnsureChatService, requireInstalledChatPairFn, ensureChatServiceControl
			oldReady, oldAttempt := managedServerReadyTimeout, managedServerStatusAttempt
			t.Cleanup(func() {
				nativeChatStoreFn, newBoxStateResolver, synchronizeChatRolesFn, portableChatSupported = oldStore, oldResolver, oldSync, oldPortable
				observeEnsureChatService, requireInstalledChatPairFn, ensureChatServiceControl = oldObserve, oldPair, oldControl
				managedServerReadyTimeout, managedServerStatusAttempt = oldReady, oldAttempt
			})
			managedServerReadyTimeout, managedServerStatusAttempt = 300*time.Millisecond, 50*time.Millisecond
			nativeChatStoreFn = func() (managedchat.Store, error) { return store, nil }
			portableChatSupported = func(context.Context, *container.Client) (bool, error) { return true, nil }
			requireInstalledChatPairFn = func(context.Context) error { return nil }
			observeEnsureChatService = func(context.Context, *container.Client, *managedchat.Room) (vmwire.UnitProcess, error) {
				return vmwire.UnitProcess{Name: "chat", State: "active", PID: 42, LaunchID: managedchat.NewID()}, nil
			}
			silent := silentChatControl(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			ensureChatServiceControl = func(context.Context, string, *managedchat.Room) (managedchat.Control, error) {
				if tc.cancel {
					cancel()
				}
				return silent, nil
			}
			newBoxStateResolver = func() boxstate.Resolver {
				return boxstate.Resolver{
					ListSpaces: func(context.Context) ([]vmhost.Instance, error) {
						return []vmhost.Instance{{Name: "work", Status: "Running"}}, nil
					},
					ListContainers: func(context.Context, string) ([]container.Container, error) { return nil, nil },
				}
			}
			synchronizeChatRolesFn = func(ctx context.Context, _ string, _ managedchat.Store, _ []boxstate.Box, _ io.Writer) error {
				if !tc.roles {
					return nil
				}
				_, err := waitManagedServer(ctx, silent)
				return errors.Join(errors.New("channel roles saved; runtime application pending"), err)
			}
			ctx = controller.WithEffectGate(ctx, func(context.Context, controller.EffectIntent) error { return nil })
			if _, err := runControllerChatRuntime(ctx, controller.Request{Method: "chat.ensure", Space: "work"}, io.Discard, io.Discard); err == nil || err.Error() != tc.want {
				t.Fatalf("got  %v\nwant %s", err, tc.want)
			}
		})
	}
	ctx := withControllerPrincipal(t.Context(), controller.Principal{Box: "helper", Incarnation: "tested"})
	if err := chatEnsureSilentRemedy(ctx, "work", chatServiceSilent{}); err == nil || err.Error() != operator {
		t.Errorf("operator box: got  %v\nwant %s", err, operator)
	}
	other := errors.New("other failure")
	if err := chatEnsureSilentRemedy(ctx, "work", other); err != other {
		t.Errorf("another failure became %v", err)
	}
	if err := chatEnsureSilentRemedy(ctx, "work", nil); err != nil {
		t.Errorf("success became %v", err)
	}
}

// silentChatControl is a service that listens and never answers.
func silentChatControl(t *testing.T) managedchat.Control {
	t.Helper()
	dir, err := os.MkdirTemp("", "silent") // short enough for a macOS socket path
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	return managedchat.Control{Socket: socket, VerifyPeer: func(*net.UnixConn) error { return nil }}
}

// Only the wait's own end is a silent service. Every other caller of the wait,
// chat ensure --restart among them, keeps the text it had.
func TestManagedServerWaitKeepsTheCallersOwnEnd(t *testing.T) {
	ready, attempt := managedServerReadyTimeout, managedServerStatusAttempt
	t.Cleanup(func() { managedServerReadyTimeout, managedServerStatusAttempt = ready, attempt })
	managedServerReadyTimeout, managedServerStatusAttempt = 300*time.Millisecond, 50*time.Millisecond
	control := silentChatControl(t)
	absent := control
	absent.Socket += "-absent"
	var silent chatServiceSilent

	for name, c := range map[string]managedchat.Control{"silent": control, "not listening": absent} {
		if _, err := waitManagedServer(t.Context(), c); !errors.As(err, &silent) || !errors.Is(err, context.DeadlineExceeded) || err.Error() != "context deadline exceeded" {
			t.Errorf("%s: %v", name, err)
		}
	}
	short, stop := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer stop()
	if _, err := waitManagedServer(short, control); errors.As(err, &silent) || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("caller's deadline: %v", err)
	}
}
