package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/spf13/cobra"
)

// The real lookup behind "Attach to this session" (observeChatAttachTarget),
// fed by a resolver whose box has a running session and a launch bound to
// its holder, names that launch; an ordinary attach built from its answer
// carries no exact-session guards (archyFable's fixture).
func TestChatAttachLookupNamesTheRunningLaunch(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	store, inventory := roomRuntimeFixture(t)
	room, err := ensureManagedRoom(store, chatRuntimeRequest{backend: managedchat.ServerBackendVM, Human: "person"}, inventory)
	if err != nil {
		t.Fatal(err)
	}
	id := agentbox.NewIdentity()
	inventory.Declarations["worker"] = id
	if _, err := store.Enroll(managedchat.Box{Name: "worker", ID: id}, room.Generation, inventory); err != nil {
		t.Fatal(err)
	}
	cfg := &agentbox.Config{SchemaVersion: agentbox.SchemaVersion, Name: "worker", ID: id, Space: "work", Agent: "codex", Account: "default", Image: "img",
		Features: []string{"codex"}, Workdir: agentbox.Workdir{Mode: agentbox.WorkdirModeHost, Source: "/tmp/repo", Canonical: "/tmp/repo"}}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	old := newBoxStateResolver
	t.Cleanup(func() { newBoxStateResolver = old })
	resolver := boxstate.Resolver{
		ListSpaces: func(context.Context) ([]vmhost.Instance, error) {
			return []vmhost.Instance{{Name: "work", Status: "Running"}}, nil
		},
		ListContainers: func(context.Context, string) ([]container.Container, error) {
			return []container.Container{{Name: "worker", Status: "Up 1 minute"}}, nil
		},
		ProbeSession: func(context.Context, string, string, bool) boxstate.SessionInfo {
			return boxstate.SessionInfo{State: boxstate.SessionRunning, Holder: "41@t"}
		},
		Conversation: func(context.Context, boxstate.Box) *agentsession.Status {
			return &agentsession.Status{Launch: &agentsession.LaunchView{State: agentsession.StateLaunched, Generation: 4, Holder: "41@t"}}
		},
	}
	newBoxStateResolver = func() boxstate.Resolver { return resolver }

	var member string
	for _, m := range loadRoom(t, store).Members {
		if m.Name == "worker" {
			member = m.ID
		}
	}
	target, err := observeChatAttachTarget(t.Context(), "work", store, member, true)
	if err != nil || target.State != "running" || target.Generation != 4 || target.Holder != "41@t" {
		t.Fatalf("lookup: %+v %v", target, err)
	}
	// An ordinary attach keeps the quick lookup: no holder probe, no launch.
	probes := 0
	probe := resolver.ProbeSession
	resolver.ProbeSession = func(ctx context.Context, space, box string, b bool) boxstate.SessionInfo {
		probes++
		return probe(ctx, space, box, b)
	}
	if plain, err := observeChatAttachTarget(t.Context(), "work", store, member, false); err != nil || plain.State != "running" || plain.Generation != 0 || probes != 0 {
		t.Fatalf("ordinary lookup: %+v %v probes %d", plain, err, probes)
	}
	view := attachTargetView("acct", target)
	if view.Generation != 0 || view.Holder != "" || view.Running.Generation != 4 || view.Running.Holder != "41@t" {
		t.Fatalf("an ordinary attach carries no exact guards; the running launch is observed only: %+v", view)
	}
}

// A room edit during either read of an exact-session lookup is noticed: the
// room is checked again after the last read (archyAstra2's fixture).
func TestExactLookupRechecksTheRoomAfterTheLastRead(t *testing.T) {
	for _, order := range []string{"unchanged", "during initial inventory", "during selected summary"} {
		t.Run(order, func(t *testing.T) {
			store, inv, room, cfg := attachObserveFixture(t)
			changed := false
			rename := func() {
				if changed {
					return
				}
				changed = true
				if _, e := store.SetHumanNickname("renamed", room.Generation, inv); e != nil {
					t.Fatal(e)
				}
			}
			newBoxStateResolver = func() boxstate.Resolver {
				r := attachObserveRuntime(func(context.Context) ([]container.Container, error) {
					if order == "during initial inventory" {
						rename()
					}
					return []container.Container{{Name: cfg.Name, Status: "Up 1 minute"}}, nil
				})()
				r.ProbeSession = func(context.Context, string, string, bool) boxstate.SessionInfo {
					if order == "during selected summary" {
						rename()
					}
					return boxstate.SessionInfo{State: boxstate.SessionRunning, Holder: exactHolder}
				}
				r.Conversation = func(context.Context, boxstate.Box) *agentsession.Status {
					return exactBox(3, exactHolder, exactHolder).Conversation
				}
				return r
			}
			got, err := lookupAttachTargetLaunch(t.Context(), room.Members[0].ID, true)
			if order == "unchanged" {
				if err != nil || got.Generation != 3 || got.Holder != exactHolder {
					t.Fatalf("unchanged: %+v %v", got, err)
				}
				return
			}
			if !changed || err == nil {
				t.Fatalf("%s: changed %v, reported %+v %v", order, changed, got, err)
			}
		})
	}
}

// The chat's exact-session lookup asks the controller to prove the launch,
// and its ordinary lookup does not (archyFable's follow-up).
func TestChatSessionLookupAsksForTheLaunch(t *testing.T) {
	var asked []chatAttachTargetRequest
	old := chatAttachTargetCall
	t.Cleanup(func() { chatAttachTargetCall = old })
	chatAttachTargetCall = func(_ context.Context, _ *cobra.Command, method string, input, _ any) error {
		asked = append(asked, input.(chatAttachTargetRequest))
		return errors.New("stop here")
	}
	s := &chatSession{ctx: t.Context(), members: map[string]string{"acct": managedchat.NewID()}}
	attach, session := s.attachResolvers(&cobra.Command{})
	session("acct")()
	attach("acct")()
	if len(asked) != 2 || !asked[0].Launch || asked[1].Launch {
		t.Fatalf("requests %+v", asked)
	}
	// The ordinary lookup sends what main sends.
	if raw, _ := json.Marshal(asked[1]); string(raw) != `{"member_id":"`+asked[1].MemberID+`"}` {
		t.Fatalf("ordinary payload %s", raw)
	}
}

// Only chat.attach-target takes the launch field; every other method's
// strict decoder refuses it in any form, before reaching the store.
func TestOnlyTheAttachLookupTakesTheLaunchField(t *testing.T) {
	for _, method := range []string{"chat.ensure", "chat.status", "chat.enroll", "chat.revoke", "chat.nickname"} {
		for _, payload := range []string{`{"launch":true}`, `{"launch":false}`, `{"launch":null}`, `{"nickname":"n","launch":null}`} {
			if handled, err := runControllerChatRuntime(t.Context(), controller.Request{Method: method, Space: "work", Payload: []byte(payload)}, io.Discard, io.Discard); !handled || err == nil || err.Error() != "invalid managed chat request" {
				t.Fatalf("%s %s: handled %v err %v", method, payload, handled, err)
			}
		}
	}
}
