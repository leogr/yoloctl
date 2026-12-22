package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/leogr/yoloctl/internal/vmwire"
)

// After an import the grants belong to the new accounts, but no invitation is
// open and the boxes' clients are empty.
func TestImportedBoxesAreInvitedOnceToTheChannelsTheyHaveAGrantFor(t *testing.T) {
	store, room := liveAccessRoomFixture(t, true)
	in, gone, revoked, without := managedchat.Member{Name: "in"}, managedchat.Member{Name: "gone"},
		managedchat.Member{Name: "revoked", Revoked: true}, managedchat.Member{Name: "without"}
	accounts := make(map[string]string)
	inventory := managedchat.Inventory{Complete: true, Declarations: map[string]string{}}
	for _, member := range []*managedchat.Member{&in, &gone, &revoked, &without} {
		member.ID, member.BoxID = managedchat.NewID(), managedchat.NewID()
		if member.Name != "gone" {
			inventory.Declarations[member.Name] = member.BoxID
		}
		account, err := managedchat.AuthAccount(member.ID)
		if err != nil {
			t.Fatal(err)
		}
		accounts[member.Name] = account
		room.Members = append(room.Members, *member)
	}
	writeLiveAccessFixture(t, store, room)
	if err := store.Prepare(room); err != nil {
		t.Fatal(err)
	}
	applied := importedRoomApplied(t, store, room)
	human, err := managedchat.AuthAccount(room.Human.ID)
	if err != nil {
		t.Fatal(err)
	}

	mode, yes, no, zero := managedchat.ChannelClosed, true, false, uint64(0)
	channel := room.Channels[0]
	status := managedchat.ChannelStatus{Channel: channel.Name, ID: channel.AIRCID, State: "active", Generation: applied.Generation,
		Digest: applied.ConfigSHA256, Incarnation: applied.Incarnation, Mode: &mode, Joined: []managedchat.ChannelJoined{}}
	for _, account := range []string{human, accounts["in"], accounts["gone"], accounts["revoked"]} {
		status.Grants = append(status.Grants, managedchat.ChannelGrant{Account: account, Pending: &no})
	}
	slices.SortFunc(status.Grants, func(a, b managedchat.ChannelGrant) int { return strings.Compare(a.Account, b.Account) })
	invited := managedchat.ChannelAccessResult{Channel: channel.Name, ID: channel.AIRCID, Action: managedchat.ChannelInvite, Mode: mode,
		Generation: applied.Generation, Digest: applied.ConfigSHA256, Incarnation: applied.Incarnation, Account: accounts["in"],
		Granted: &yes, Readable: &yes, Pending: &yes, JoinedSessions: &zero, KickedSessions: &zero}

	run := func(replies ...string) ([]string, error) {
		control, calls, _ := posterControlFixture(t, replies...)
		old := openChannelAccessControlFn
		defer func() { openChannelAccessControlFn = old }()
		openChannelAccessControlFn = func(context.Context, string, *managedchat.Room, []boxstate.Box) (managedchat.Control, error) {
			return control, nil
		}
		// An unexpected request finds nobody who answers it.
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		err := inviteImportedMembers(ctx, store, inventory, nil)
		var requests []string
		for len(calls) != 0 {
			requests = append(requests, <-calls)
		}
		return requests, err
	}

	if _, err := run(); err != nil {
		t.Fatalf("a space without an import: %v", err)
	}
	recordFinishedImport(t, store)
	refusal := "{\"ok\":false,\"error\":\"fixture refusal\",\"code\":\"INVALID_ACCOUNT\"}\n"
	if _, err := run(controlReply(t, applied), controlReply(t, status), refusal); err == nil || !strings.Contains(err.Error(), channel.Name+": ") {
		t.Fatalf("a refused invitation: %v", err)
	}
	requests, err := run(controlReply(t, applied), controlReply(t, status), controlReply(t, invited))
	if err != nil {
		t.Fatalf("invite again after the refusal: %v", err)
	}
	if len(requests) != 3 || !strings.Contains(requests[2], `"channel_access"`) || !strings.Contains(requests[2], accounts["in"]) {
		t.Fatalf("the box with a grant was not the only one invited: %s", requests)
	}
	if _, err := run(); err != nil {
		t.Fatalf("a finished import was invited twice: %v", err)
	}
}

// chat ensure sends the invitations as its last step, when the room is ready.
func TestChatEnsureInvitesImportedBoxesLast(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	store, room := liveAccessRoomFixture(t, true)
	store.Space = "work"
	applied := importedRoomApplied(t, store, room)
	oldStore, oldResolver, oldSync, oldPortable := nativeChatStoreFn, newBoxStateResolver, synchronizeChatRolesFn, portableChatSupported
	oldPair, oldLimit, oldService, oldObserve := requireInstalledChatPairFn, newChatArtifactLimitFn, observeEnsureChatService, observeManagedChatFn
	oldControl, oldAccess := ensureChatServiceControl, openChannelAccessControlFn
	t.Cleanup(func() {
		nativeChatStoreFn, newBoxStateResolver, synchronizeChatRolesFn, portableChatSupported = oldStore, oldResolver, oldSync, oldPortable
		requireInstalledChatPairFn, newChatArtifactLimitFn, observeEnsureChatService, observeManagedChatFn = oldPair, oldLimit, oldService, oldObserve
		ensureChatServiceControl, openChannelAccessControlFn = oldControl, oldAccess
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
	synchronizeChatRolesFn = func(context.Context, string, managedchat.Store, []boxstate.Box, io.Writer) error { return nil }
	portableChatSupported = func(context.Context, *container.Client) (bool, error) { return true, nil }
	requireInstalledChatPairFn = func(context.Context) error { return nil }
	newChatArtifactLimitFn = func(context.Context, string, managedchat.Store, managedchat.ServerBackend) (int, error) {
		return 0, nil
	}
	observeEnsureChatService = func(context.Context, *container.Client, *managedchat.Room) (vmwire.UnitProcess, error) {
		return vmwire.UnitProcess{Name: "chat", State: "active", PID: 42, LaunchID: managedchat.NewID()}, nil
	}
	ensureChatServiceControl = func(context.Context, string, *managedchat.Room) (managedchat.Control, error) {
		control, _, _ := posterControlFixture(t, controlReply(t, applied), controlReply(t, applied))
		return control, nil
	}
	ready := false
	observeManagedChatFn = func(context.Context, managedchat.Store, []boxstate.Box) (managedchat.Status, error) {
		ready = true
		return managedchat.Status{Room: room}, nil
	}
	inviting := errors.New("fixture stopped at the first invitation")
	openChannelAccessControlFn = func(context.Context, string, *managedchat.Room, []boxstate.Box) (managedchat.Control, error) {
		if !ready {
			t.Error("the invitations came before the room was ready")
		}
		return managedchat.Control{}, inviting
	}
	ensure := func() error {
		ready = false
		ctx := controller.WithEffectGate(t.Context(), func(context.Context, controller.EffectIntent) error { return nil })
		_, err := runControllerChatRuntime(ctx, controller.Request{Method: "chat.ensure", Space: "work"}, io.Discard, io.Discard)
		return err
	}
	if err := ensure(); err != nil {
		t.Fatalf("a space without an import: %v", err)
	}
	recordFinishedImport(t, store)
	if err := ensure(); !errors.Is(err, inviting) {
		t.Fatalf("chat ensure after an import: %v", err)
	}
}

// recordFinishedImport writes what a finished import leaves on the new disk.
func recordFinishedImport(t *testing.T, store managedchat.Store) {
	t.Helper()
	meta := filepath.Join(store.Disk, ".controller")
	if err := os.Mkdir(meta, 0700); err != nil {
		t.Fatal(err)
	}
	record := `{"payload_sha256":"","source_disk":"","destination_disk":"","source_room":"","destination_room":"","has_database":true,"finished":true,"invite_again":true}`
	if err := os.WriteFile(filepath.Join(meta, "chat-import.json"), []byte(record), 0600); err != nil {
		t.Fatal(err)
	}
}

// importedRoomApplied is the state of a server that runs the room as saved.
func importedRoomApplied(t *testing.T, store managedchat.Store, room *managedchat.Room) managedchat.Applied {
	t.Helper()
	proof, err := store.Render(room)
	if err != nil {
		t.Fatal(err)
	}
	return managedchat.Applied{
		Features: managedchat.Features{Protocol: 1, Features: []string{"unix-listeners", "control-reload", "server-presence",
			"channel-add-reload", "acl-revoke", "invite-access", "control-invite-access"}},
		Schema: managedchat.InviteAccessSchema, Incarnation: "live-fixture-0123456", ConfigSHA256: proof.ConfigSHA256, Generation: proof.Generation,
		Listeners: managedchat.Listeners{IRC: "unix", Artifacts: "unix"}, ConfiguredAccounts: uint64(len(proof.Accounts)),
	}
}

func controlReply(t *testing.T, result any) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"ok": true, "result": result})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw) + "\n"
}
