package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/session"
	vmhost "github.com/leogr/yoloctl/internal/vm"
)

func TestChatRevokeWorkerLeavesTheParticipantRunInPlace(t *testing.T) {
	for _, publishFails := range []bool{false, true} {
		name := "publication applied"
		if publishFails {
			name = "publication pending"
		}
		t.Run(name, func(t *testing.T) {
			setupAgentStartFixture(t)
			cfg, err := agentbox.Load("default", "coder")
			if err != nil {
				t.Fatal(err)
			}
			if cfg.ID == "" {
				cfg.ID = agentbox.NewIdentity()
				if err := cfg.Save(); err != nil {
					t.Fatal(err)
				}
			}
			store, inventory := roomRuntimeFixture(t)
			inventory.Declarations[cfg.Name] = cfg.ID
			room, err := ensureManagedRoom(store, chatRuntimeRequest{backend: managedchat.ServerBackendVM, Human: "human"}, inventory)
			if err != nil {
				t.Fatal(err)
			}
			room, err = store.Enroll(managedchat.Box{Name: cfg.Name, ID: cfg.ID}, room.Generation, inventory)
			if err != nil {
				t.Fatal(err)
			}
			member, err := room.RevokeTarget(cfg.Name)
			if err != nil {
				t.Fatal(err)
			}

			oldStore, oldResolver, oldApply, oldObserve, oldSync := nativeChatStoreFn, newBoxStateResolver, applyManagedMembershipFn, observeManagedChatFn, synchronizeChatRolesFn
			oldRuntime, oldConnect, oldHolder := managedReconcileRuntime, connectStartedChatParticipantFn, startHolderUnitFn
			t.Cleanup(func() {
				nativeChatStoreFn, newBoxStateResolver, applyManagedMembershipFn, observeManagedChatFn, synchronizeChatRolesFn = oldStore, oldResolver, oldApply, oldObserve, oldSync
				managedReconcileRuntime, connectStartedChatParticipantFn, startHolderUnitFn = oldRuntime, oldConnect, oldHolder
			})
			nativeChatStoreFn = func() (managedchat.Store, error) { return store, nil }
			newBoxStateResolver = func() boxstate.Resolver {
				r := oldResolver()
				r.ListSpaces = func(context.Context) ([]vmhost.Instance, error) {
					return []vmhost.Instance{{Name: "default", Status: "Running"}}, nil
				}
				return r
			}
			publications, observations := 0, 0
			published := errors.New("server reload failed")
			applyManagedMembershipFn = func(_ context.Context, _ managedchat.Store, next *managedchat.Room, _ managedchat.Rendered, _ []boxstate.Box) error {
				publications++
				revoked, err := next.RevokeTarget(member.ID)
				if err != nil || !revoked.Revoked || revoked.BoxID != cfg.ID {
					t.Fatalf("publication addressed the wrong membership: %+v, %v", revoked, err)
				}
				if publishFails {
					return published
				}
				return nil
			}
			synchronizeChatRolesFn = func(context.Context, string, managedchat.Store, []boxstate.Box, io.Writer) error { return nil }
			observeManagedChatFn = func(context.Context, managedchat.Store, []boxstate.Box) (managedchat.Status, error) {
				observations++
				return managedchat.Status{}, nil
			}
			managedReconcileRuntime = func(*container.Client, io.Writer) (agentbox.StateInspector, agentbox.Applier) {
				t.Fatal("revocation tried to reconcile the participant")
				return nil, nil
			}
			connectStartedChatParticipantFn = func(context.Context, *agentbox.Config, io.Writer) {
				t.Fatal("revocation tried to connect the participant")
			}
			startHolderUnitFn = func(context.Context, *container.Client, session.UnitSpec) error {
				t.Fatal("revocation tried to launch a holder")
				return nil
			}
			payload, err := json.Marshal(chatRuntimeRequest{MemberID: member.ID})
			if err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			ctx := controller.WithEffectGate(t.Context(), func(context.Context, controller.EffectIntent) error { return nil })
			handled, err := runControllerChatRuntime(ctx, controller.Request{Space: "default", Method: "chat.revoke", Payload: payload}, &out, io.Discard)
			if !handled || publications != 1 {
				t.Fatalf("handled=%t publications=%d: %v", handled, publications, err)
			}
			if publishFails {
				if !errors.Is(err, published) || observations != 0 || out.Len() != 0 {
					t.Fatalf("pending revocation returned status: %v, %s", err, &out)
				}
			} else if err != nil || observations != 1 || !json.Valid(out.Bytes()) {
				t.Fatalf("applied revocation status: %v, %s", err, &out)
			}
		})
	}
}
