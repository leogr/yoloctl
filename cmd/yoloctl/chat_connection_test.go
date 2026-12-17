package main

import (
	"context"
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/vmwire"
)

// serviceChatFixture is a prepared VM service room. The native manifest and
// its rendered proof are real; the verified service status and the guest's
// typed client are substituted, so this is not a VM validation.
type serviceChatFixture struct {
	store managedchat.Store
	room  *managedchat.Room
	// humanLive is the human account's live connection count in status.
	humanLive atomic.Uint64
	// features replaces the client's feature probe reply when set.
	features atomic.Pointer[string]
	// system is the guest's answer to the SYSTEM capability query.
	system atomic.Bool

	mu       sync.Mutex
	requests []vmwire.ChatClientRequest
}

const serviceChatProbe = `{"protocol":1,"features":["client-unix","jsonl-v2","client-presence","client-topic","nick-regain"]}`

func newServiceChatFixture(t *testing.T) *serviceChatFixture {
	t.Helper()
	store, inventory := roomRuntimeFixture(t)
	room, err := ensureManagedRoom(store, chatRuntimeRequest{Human: "human", backend: managedchat.ServerBackendVM}, inventory)
	if err != nil {
		t.Fatal(err)
	}
	proof, err := store.Render(room)
	if err != nil {
		t.Fatal(err)
	}
	f := &serviceChatFixture{store: store, room: room}
	f.system.Store(true)
	applied := managedchat.Applied{Features: managedchat.Features{Protocol: 1, Features: []string{"unix-listeners", "control-reload", "acl-revoke", "server-presence"}},
		Incarnation: strings.Repeat("b", 32), Generation: room.Generation, ConfigSHA256: proof.ConfigSHA256,
		Listeners: managedchat.Listeners{IRC: "unix", Artifacts: "unix"}, ConfiguredAccounts: uint64(len(proof.Accounts))}
	humanAccount, err := managedchat.AuthAccount(room.Human.ID)
	if err != nil {
		t.Fatal(err)
	}
	oldStore, oldOpen, oldVerify := nativeChatStoreFn, openManagedChatConnectionFn, verifyChatServiceConnectionFn
	oldAsk, oldRun := chatClientSystemMessagesFn, runChatClientFn
	t.Cleanup(func() {
		nativeChatStoreFn, openManagedChatConnectionFn, verifyChatServiceConnectionFn = oldStore, oldOpen, oldVerify
		chatClientSystemMessagesFn, runChatClientFn = oldAsk, oldRun
	})
	nativeChatStoreFn = func() (managedchat.Store, error) { return f.store, nil }
	openManagedChatConnectionFn = func(ctx context.Context, space string, store managedchat.Store) (*managedChatConnection, error) {
		room, err := store.ReadManifestSnapshot()
		if err != nil {
			return nil, err
		}
		if err := requireServiceChatRoom(space, store, room); err != nil {
			return nil, err
		}
		c := &managedChatConnection{Room: room, store: store, space: space,
			service: &vmwire.UnitProcess{Name: "yoloctl-chat-fixture.service", LaunchID: strings.Repeat("3", 32)}}
		return c, c.Verify(ctx)
	}
	verifyChatServiceConnectionFn = func(c *managedChatConnection, _ context.Context, _ *managedchat.Room) error {
		reply := applied
		if live := f.humanLive.Load(); live > 0 {
			reply.Accounts = map[string]managedchat.Connections{humanAccount: {Connections: live}}
		}
		c.applied, c.live = reply, reply.Accounts
		return nil
	}
	chatClientSystemMessagesFn = func(context.Context, *container.Client, string) (bool, error) { return f.system.Load(), nil }
	runChatClientFn = func(_ context.Context, _ *container.Client, req vmwire.ChatClientRequest, _ *os.File, out, _ io.Writer) error {
		f.mu.Lock()
		f.requests = append(f.requests, req)
		f.mu.Unlock()
		if req.Operation == vmwire.ChatClientFeatures {
			probe := serviceChatProbe
			if p := f.features.Load(); p != nil {
				probe = *p
			}
			_, err := io.WriteString(out, probe+"\n")
			return err
		}
		return nil
	}
	return f
}

// sent returns the typed client requests since the last call.
func (f *serviceChatFixture) sent() []vmwire.ChatClientRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	got := f.requests
	f.requests = nil
	return got
}
