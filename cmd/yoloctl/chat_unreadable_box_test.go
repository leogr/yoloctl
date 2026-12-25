package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/leogr/yoloctl/internal/vmwire"
)

// stubChatEnsure answers for the chat service and the space's containers, of
// which there are none. Without load the box files are read.
func stubChatEnsure(t *testing.T, store managedchat.Store, applied managedchat.Applied, load func(space, name string) (*agentbox.Config, error)) {
	t.Helper()
	oldStore, oldResolver, oldPortable, oldPair := nativeChatStoreFn, newBoxStateResolver, portableChatSupported, requireInstalledChatPairFn
	oldLimit, oldService, oldObserve, oldControl := newChatArtifactLimitFn, observeEnsureChatService, observeManagedChatFn, ensureChatServiceControl
	t.Cleanup(func() {
		nativeChatStoreFn, newBoxStateResolver, portableChatSupported, requireInstalledChatPairFn = oldStore, oldResolver, oldPortable, oldPair
		newChatArtifactLimitFn, observeEnsureChatService, observeManagedChatFn, ensureChatServiceControl = oldLimit, oldService, oldObserve, oldControl
	})
	nativeChatStoreFn = func() (managedchat.Store, error) { return store, nil }
	newBoxStateResolver = func() boxstate.Resolver {
		return boxstate.Resolver{
			LoadDeclaration: load,
			ListSpaces: func(context.Context) ([]vmhost.Instance, error) {
				return []vmhost.Instance{{Name: "work", Status: "Running"}}, nil
			},
			ListContainers: func(context.Context, string) ([]container.Container, error) { return nil, nil },
		}
	}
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
}

// One box whose settings can't be read costs that box, and nobody else's chat:
// the upgrade starts the chat, chat ensure opens it, and the step after a box
// start finds the channel roles.
func TestUnreadableBoxLeavesTheChatToTheOthers(t *testing.T) {
	head := func(schema, name, agent, account string) string {
		return "schema_version: " + schema + "\nid: " + managedchat.NewID() + "\nname: " + name + "\nspace: work\nagent: " + agent +
			"\naccount: " + account + "\nimage: img:1\nworkdir:\n    mode: ephemeral\n"
	}
	for name, other := range map[string]string{
		"kept by the upgrade": head("1", "other", "gemini", "qa"),
		"unknown setting":     head("2", "other", "none", "none") + "no_such_setting: 1\n",
		"no YAML":             "{{{",
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			for box, text := range map[string]string{"good": head("2", "good", "none", "none"), "other": other} {
				path, err := layout.BoxPath("work", box)
				if err != nil {
					t.Fatal(err)
				}
				if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0700), os.WriteFile(path, []byte(text), 0600)); err != nil {
					t.Fatal(err)
				}
			}
			store, room := liveAccessRoomFixture(t, true)
			store.Space = "work"
			applied := importedRoomApplied(t, store, room)
			stubChatEnsure(t, store, applied, nil)
			observeManagedChatFn = func(context.Context, managedchat.Store, []boxstate.Box) (managedchat.Status, error) {
				return managedchat.Status{Room: room}, nil
			}
			ctx := controller.WithEffectGate(t.Context(), func(context.Context, controller.EffectIntent) error { return nil })
			upgrade, err := json.Marshal(chatRuntimeRequest{ExpectedRoom: room.ID})
			if err != nil {
				t.Fatal(err)
			}
			for who, payload := range map[string][]byte{"space upgrade": upgrade, "chat ensure": nil} {
				if _, err := runControllerChatRuntime(ctx, controller.Request{Method: "chat.ensure", Space: "work", Payload: payload}, io.Discard, io.Discard); err != nil {
					t.Errorf("%s: %v", who, err)
				}
			}
			boxes, err := newBoxStateResolver().ResolveSpace(ctx, "work", boxstate.RuntimeInventory)
			if err != nil {
				t.Fatal(err)
			}
			if err := synchronizeChatRoles(ctx, "work", store, boxes, io.Discard); err != nil {
				t.Errorf("the roles after a box start: %v", err)
			}
		})
	}
}

// The unreadable box itself gets nothing, although it is a member and still
// runs. Its membership stays, and nobody is told to revoke it.
func TestUnreadableBoxGetsNothingInTheChat(t *testing.T) {
	store, inventory, room := choiceOperatorFixture(t)
	goodID := managedchat.NewID()
	inventory.Declarations["good"] = goodID
	room, err := store.Enroll(managedchat.Box{Name: "good", ID: goodID}, room.Generation, inventory)
	if err != nil {
		t.Fatal(err)
	}
	lost := room.Members[0]
	room, err = store.SetOperators(map[string]bool{lost.ID: true}, room.Generation, inventory)
	if err != nil {
		t.Fatal(err)
	}
	const cause = "field bogus not found"
	boxes := []boxstate.Box{
		{Name: lost.Name, Declaration: boxstate.DeclarationInvalid, ConfigError: cause, Runtime: boxstate.RuntimeRunning, Container: &container.Container{}},
		{Name: "good", Declaration: boxstate.DeclarationDeclared, Runtime: boxstate.RuntimeRunning, Container: &container.Container{},
			Config: &agentbox.Config{Name: "good", ID: goodID}},
	}
	inventory, err = chatInventory(boxes)
	if err != nil {
		t.Fatal(err)
	}
	if id, listed := inventory.Declarations[lost.Name]; !listed || id != "" || !inventory.Runtime[lost.Name] || inventory.Declarations["good"] != goodID {
		t.Fatalf("inventory: %+v", inventory)
	}

	if _, _, err := resolveChatParticipant(room, boxes, "good"); err != nil {
		t.Fatalf("the other box: %v", err)
	}
	_, _, connect := resolveChatParticipant(room, boxes, lost.Name)
	_, attach := resolveChatAttachTarget(room, boxes, lost.ID)
	room.Prepared = true
	_, enroll := admitChatEnrollment(t.Context(), store, room, room.Generation, lost.Name, boxes, inventory, io.Discard)
	for who, err := range map[string]error{"connect": connect, "attach": attach, "enroll": enroll} {
		if err == nil || err.Error() != `box "coder" declaration is invalid: `+cause {
			t.Errorf("%s: %v", who, err)
		}
	}
	oldControl, oldInspect := statusServiceControlFn, statusInspectFn
	t.Cleanup(func() { statusServiceControlFn, statusInspectFn = oldControl, oldInspect })
	statusServiceControlFn = func(context.Context, string, *managedchat.Room) (managedchat.Control, error) {
		return managedchat.Control{}, errChatServiceStopped
	}
	statusInspectFn = func(*container.Client, context.Context, string) (*container.Details, error) {
		return nil, errors.New("fixture")
	}
	status, err := observeManagedChatRoom(t.Context(), "work", store, room, boxes)
	if err != nil || status.Members[0].Reason != connect.Error() {
		t.Errorf("status: %+v, %v", status.Members, err)
	}
	if _, err := store.Enroll(managedchat.Box{Name: lost.Name, ID: lost.BoxID}, room.Generation, inventory); err == nil {
		t.Error("the unreadable box can be enrolled")
	}
	if _, err := store.SetOperators(map[string]bool{lost.ID: true}, room.Generation, inventory); err == nil {
		t.Error("the unreadable box can be made operator")
	}
	operators, err := desiredChatOperators(t.Context(), room, boxes, func(_ context.Context, box string) (*container.Details, error) {
		t.Errorf("box %s was inspected for a role", box)
		return nil, nil
	})
	if err != nil || len(operators) != 0 {
		t.Fatalf("operators: %v, %v", operators, err)
	}
	room, err = store.SetOperators(operators, room.Generation, inventory)
	if err != nil {
		t.Fatal(err)
	}
	for _, member := range room.Members {
		if member.ChannelOperator || member.Revoked {
			t.Errorf("after the roles were synchronized: %+v", member)
		}
	}
}

// A list that isn't complete stays refused, whoever is unreadable in it.
func TestUnreadableBoxHidesNoIncompleteList(t *testing.T) {
	lost := boxstate.Box{Name: "lost", Declaration: boxstate.DeclarationInvalid, Runtime: boxstate.RuntimeUnknown}
	if inventory, err := chatInventory([]boxstate.Box{lost}); err != nil || inventory.Runtime["lost"] {
		t.Fatalf("no container: %+v, %v", inventory, err)
	}
	unavailable, contradictory := lost, lost
	unavailable.Runtime, contradictory.Container = boxstate.RuntimeUnavailable, &container.Container{}
	good := boxstate.Box{Name: "good", Declaration: boxstate.DeclarationDeclared, Runtime: boxstate.RuntimeUnknown, Config: &agentbox.Config{Name: "good"}}
	for name, boxes := range map[string][]boxstate.Box{"unavailable": {unavailable}, "contradictory": {contradictory}, "twice": {lost, lost}, "good box unknown": {lost, good}} {
		if _, err := chatInventory(boxes); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// An invitation waits for the box to be repaired, after an upgrade as after an
// import, and holds up nobody else's.
func TestInvitationWaitsForAnUnreadableBox(t *testing.T) {
	for name, invite := range map[string]inviteFunc{"upgrade": inviteMovedMembers, "import": inviteImportedMembers} {
		t.Run(name, func(t *testing.T) {
			f := newInviteFixture(t)
			out := captureNotices(t)
			in, also := f.members["in"], f.members["also"]
			room, status := controlReply(t, f.applied), controlReply(t, f.status)
			if name == "upgrade" {
				noteMoved(t, f.store, in, also)
			} else {
				recordFinishedImport(t, f.store)
			}
			good := f.boxes
			f.boxes = slices.Clone(good)
			f.boxes[0] = boxstate.Box{Name: "in", Declaration: boxstate.DeclarationInvalid}
			requests, err := f.run(t, invite, room, status, f.invited("also"))
			if err != nil || !slices.Equal(f.invitedBoxes(requests), []string{"also"}) {
				t.Fatalf("%v, %s", err, requests)
			}
			wantMovedInvites(t, f.store, in.ID)
			if out.Len() != 0 {
				t.Fatalf("a message at each opening of the chat: %s", out)
			}
			f.boxes = good
			requests, err = f.run(t, inviteMovedMembers, room, status, f.invited("in"))
			if err != nil || !slices.Equal(f.invitedBoxes(requests), []string{"in"}) {
				t.Fatalf("after the repair: %v, %s", err, requests)
			}
			wantMovedInvites(t, f.store)
		})
	}
}

// chat ensure reads the boxes twice. If a box can be read only once, the
// second reading alone decides: the box is invited, or its invitation waits.
func TestInvitationTakesOneReadingOfTheBoxes(t *testing.T) {
	for _, path := range []string{"upgrade", "import"} {
		for unreadable, invited := range map[int][]string{1: {"also", "in"}, 2: {"also"}} {
			t.Run(fmt.Sprintf("%s, reading %d fails", path, unreadable), func(t *testing.T) {
				t.Setenv("XDG_CONFIG_HOME", t.TempDir())
				f := newInviteFixture(t)
				captureNotices(t)
				for _, name := range []string{"in", "also"} {
					file, err := layout.BoxPath("work", name)
					if err != nil {
						t.Fatal(err)
					}
					if err := errors.Join(os.MkdirAll(filepath.Dir(file), 0700), os.WriteFile(file, nil, 0600)); err != nil {
						t.Fatal(err)
					}
				}
				readings := 0
				stubChatEnsure(t, f.store, f.applied, func(_, name string) (*agentbox.Config, error) {
					if name == "in" {
						if readings++; readings == unreadable {
							return nil, errors.New("fixture read error")
						}
					}
					return &agentbox.Config{Name: name, ID: f.members[name].BoxID}, nil
				})
				oldSync := synchronizeChatRolesFn
				t.Cleanup(func() { synchronizeChatRolesFn = oldSync })
				observeManagedChatFn = func(context.Context, managedchat.Store, []boxstate.Box) (managedchat.Status, error) {
					room, err := f.store.Load()
					return managedchat.Status{Room: room}, err
				}
				synchronizeChatRolesFn = func(context.Context, string, managedchat.Store, []boxstate.Box, io.Writer) error { return nil }
				if path == "upgrade" {
					noteMoved(t, f.store, f.members["in"], f.members["also"])
				} else {
					recordFinishedImport(t, f.store)
				}
				replies := []string{controlReply(t, f.applied), controlReply(t, f.status)}
				for _, name := range f.grantOrder(slices.Clone(invited)...) {
					replies = append(replies, f.invited(name))
				}
				if path == "import" && unreadable == 2 {
					replies = append(replies, controlReply(t, f.applied), controlReply(t, f.status)) // for the box just noted
				}
				ensure := func(ctx context.Context, _ managedchat.Store, _ []boxstate.Box) error {
					ctx = controller.WithEffectGate(ctx, func(context.Context, controller.EffectIntent) error { return nil })
					_, err := runControllerChatRuntime(ctx, controller.Request{Method: "chat.ensure", Space: "work"}, io.Discard, io.Discard)
					return err
				}
				requests, err := f.run(t, ensure, replies...)
				if err != nil || readings != 2 || !slices.Equal(f.invitedBoxes(requests), invited) {
					t.Fatalf("%v, %d readings, %s", err, readings, requests)
				}
				if unreadable == 2 {
					wantMovedInvites(t, f.store, f.members["in"].ID)
				} else {
					wantMovedInvites(t, f.store)
				}
			})
		}
	}
}
