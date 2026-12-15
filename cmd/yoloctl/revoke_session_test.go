package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/session"
	vmhost "github.com/leogr/yoloctl/internal/vm"
)

// Revoke --recreate prepares the session from the locked declaration whose
// ID matched the member, before the teardown; an agentless member prepares
// nothing.
func TestRevokeRecreatePreparesFromTheLockedDeclaration(t *testing.T) {
	f := newReplacementFixture(t)
	var seen *agentbox.Config
	result, err := recreateChatMember(held(t.Context()), "work", managedchat.Member{ID: managedchat.NewID(), Name: "coder", BoxID: f.cfg.ID}, io.Discard,
		func(cfg *agentbox.Config) error {
			if f.cleanups != 0 || len(f.inner.calls) != 0 {
				t.Fatal("the allocation callback ran after the teardown")
			}
			seen = cfg
			return nil
		})
	if err != nil || !result.ContainerRecreated || seen == nil || seen.ID != f.cfg.ID || seen.Name != "coder" || !slices.Equal(f.inner.calls, []string{"recreate"}) {
		t.Fatalf("result=%+v declaration=%+v calls=%v: %v", result, seen, f.inner.calls, err)
	}
}

// The revoked member's session is the ordinary detached start: no enrollment
// target or connection, and a failure names the confirmed revocation before
// its typed cause.
func TestRevokedAgentSessionKeepsTheRevocationInFront(t *testing.T) {
	for _, tc := range []struct {
		name  string
		cause error
	}{
		{"started", nil},
		{"failed", errors.New("holder refused")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newReplacementFixture(t)
			oldConnect := connectStartedChatParticipantFn
			t.Cleanup(func() { connectStartedChatParticipantFn = oldConnect })
			connectStartedChatParticipantFn = func(context.Context, *agentbox.Config, io.Writer) {
				t.Error("the revoked member was connected")
			}
			f.onSession = func(ctx context.Context, _, _ string) error {
				if _, ok := ctx.Value(enrollmentSessionKey{}).(chatEnrollmentSessionTarget); ok {
					t.Fatal("the revoked member's session carried an enrollment target")
				}
				return tc.cause
			}
			member := managedchat.NewID()
			ctx := container.WithExpectedRuns(held(t.Context()))
			err := startRevokedAgentSession(ctx, f.cfg, member, io.Discard)
			if f.sessions != 1 {
				t.Fatalf("sessions=%d", f.sessions)
			}
			if tc.cause == nil {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			var startErr *agentSessionStartError
			want := "Chat membership " + member + " for box coder is revoked. "
			if !errors.Is(err, tc.cause) || !errors.As(err, &startErr) || classifyError(err) != exitRuntime || !strings.HasPrefix(err.Error(), want) {
				t.Fatalf("error %v, want prefix %q", err, want)
			}
		})
	}
}

// The revoke worker through publication: the replacement's own run is bound
// after member unlock and publication, the status is printed first, the
// detached request starts one holder on that run with no connect, and a stop
// or a new start in the gap is not revived. A failed publication, a revoke
// without recreation, an in-sync member and an agentless replacement start
// nothing.
func TestChatRevokeWorkerStartsTheReplacementRun(t *testing.T) {
	for _, tc := range []struct {
		name, outcome               string
		recreate, synced, agentless bool
		publishFails                bool
		holders                     int
	}{
		{name: "same run", outcome: "same run", recreate: true, holders: 1},
		{name: "stopped in the gap", outcome: "stopped", recreate: true},
		{name: "started again in the gap", outcome: "changed start time", recreate: true},
		{name: "publication fails", recreate: true, publishFails: true},
		{name: "without recreate"},
		{name: "in sync with recreate", recreate: true, synced: true},
		{name: "agentless replacement", recreate: true, agentless: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := setupAgentStartFixture(t)
			cfg, err := agentbox.Load("default", "coder")
			if err != nil {
				t.Fatal(err)
			}
			if cfg.ID == "" {
				cfg.ID = agentbox.NewIdentity()
			}
			if tc.agentless {
				cfg.Agent, cfg.Account, cfg.AgentSession = "none", "none", nil
			}
			if err := cfg.Save(); err != nil {
				t.Fatal(err)
			}
			preparations := 0
			swapBinarySeams(t, false, false, func(context.Context, *container.Client) error {
				preparations++
				return nil
			})
			store, inventory := roomRuntimeFixture(t)
			inventory.Declarations[cfg.Name] = cfg.ID
			room, err := ensureManagedRoom(store, chatRuntimeRequest{Human: "human"}, inventory)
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
			started := filepath.Join(dir, "started")
			var steps []string
			var allocated container.Run
			replacement := &chatMemberEventApplier{start: func(ctx context.Context) error {
				steps = append(steps, "allocation")
				if err := container.New("default").Start(ctx, "coder"); err != nil {
					return err
				}
				allocated, _ = container.ExpectedRunsFrom(ctx).Started("coder")
				return nil
			}}
			published := errors.New("server reload failed")
			oldStore, oldResolver, oldApply, oldObserve, oldSync := nativeChatStoreFn, newBoxStateResolver, applyManagedMembershipFn, observeManagedChatFn, synchronizeChatRolesFn
			oldRuntime, oldPreflight, oldConnect, oldHolder, oldTail := managedReconcileRuntime, preflightManagedReconcile, connectStartedChatParticipantFn, startHolderUnitFn, startSessionWithoutAttachFn
			t.Cleanup(func() {
				nativeChatStoreFn, newBoxStateResolver, applyManagedMembershipFn, observeManagedChatFn, synchronizeChatRolesFn = oldStore, oldResolver, oldApply, oldObserve, oldSync
				managedReconcileRuntime, preflightManagedReconcile, connectStartedChatParticipantFn, startHolderUnitFn, startSessionWithoutAttachFn = oldRuntime, oldPreflight, oldConnect, oldHolder, oldTail
			})
			nativeChatStoreFn = func() (managedchat.Store, error) { return store, nil }
			fixtureResolver := newBoxStateResolver
			newBoxStateResolver = func() boxstate.Resolver {
				r := fixtureResolver()
				r.ListSpaces = func(context.Context) ([]vmhost.Instance, error) {
					return []vmhost.Instance{{Name: "default", Status: "Running"}}, nil
				}
				return r
			}
			applyManagedMembershipFn = func(context.Context, managedchat.Store, *managedchat.Room, managedchat.Rendered, []boxstate.Box) error {
				steps = append(steps, "publication")
				if tc.publishFails {
					return published
				}
				return nil
			}
			synchronizeChatRolesFn = func(context.Context, string, managedchat.Store, []boxstate.Box, io.Writer) error { return nil }
			observeManagedChatFn = func(context.Context, managedchat.Store, []boxstate.Box) (managedchat.Status, error) {
				steps = append(steps, "status")
				return managedchat.Status{}, nil
			}
			actual := agentbox.ActualState{Exists: true, Image: "img:old"}
			if tc.synced {
				image, _, err := agentbox.ResolvedImage(cfg)
				if err != nil {
					t.Fatal(err)
				}
				policy, err := agentbox.ComposePolicy(cfg)
				if err != nil {
					t.Fatal(err)
				}
				actual = agentbox.ActualState{Exists: true, Image: image, PolicyContent: policy, ReadOnlyWD: !cfg.WorkdirWritable(), BrowserMountVerified: true}
			}
			status, err := json.Marshal(managedchat.Status{})
			if err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			managedReconcileRuntime = func(*container.Client, io.Writer) (agentbox.StateInspector, agentbox.Applier) {
				return fixedInspector{state: &actual}, replacement
			}
			preflightManagedReconcile = func(context.Context, *container.Client, *agentbox.Config) (func(bool) error, error) {
				return nil, nil
			}
			connectStartedChatParticipantFn = func(context.Context, *agentbox.Config, io.Writer) { steps = append(steps, "connect") }
			holders := 0
			startHolderUnitFn = func(_ context.Context, _ *container.Client, spec session.UnitSpec) error {
				holders++
				steps = append(steps, "holder")
				return writeStartFixtureHolder(dir, spec.LaunchToken)
			}
			startSessionWithoutAttachFn = func(ctx context.Context, c *container.Client, space, name string, w io.Writer, noAutoupdate, updated bool) error {
				steps = append(steps, "session")
				if out.String() != string(status)+"\n" {
					t.Fatalf("the session started before the ordinary status alone was printed: %q", out.String())
				}
				if run, ok := container.ExpectedRunsFrom(ctx).Started(name); !ok || run != allocated || allocated.StartedAt == "" {
					t.Fatalf("the session lost the replacement run: %+v, want %+v", run, allocated)
				}
				lock, err := agentsession.LockBox(space, name) // the member lock was released
				if err != nil {
					t.Fatal(err)
				}
				lock.Release()
				switch tc.outcome {
				case "stopped":
					if err := os.Remove(started); err != nil {
						t.Fatal(err)
					}
				case "changed start time":
					path := filepath.Join(dir, "same-running.json")
					raw, err := os.ReadFile(path)
					if err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(path, bytes.ReplaceAll(raw, []byte("2026-12-10T00:00:00Z"), []byte("2026-12-10T01:00:00Z")), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				return oldTail(ctx, c, space, name, w, noAutoupdate, updated)
			}
			payload, err := json.Marshal(chatRuntimeRequest{MemberID: member.ID, Recreate: tc.recreate})
			if err != nil {
				t.Fatal(err)
			}
			ctx := controller.WithEffectGate(t.Context(), func(context.Context, controller.EffectIntent) error { return nil })
			handled, err := runControllerChatRuntime(ctx, controller.Request{Space: "default", Method: "chat.revoke", Payload: payload}, &out, io.Discard)
			got := strings.Join(steps, " ")
			switch {
			case tc.publishFails:
				if !errors.Is(err, published) || got != "publication" || holders != 0 {
					t.Fatalf("steps=%q holders=%d: %v", got, holders, err)
				}
			case !tc.recreate || tc.synced:
				if err != nil || got != "publication status" || holders != 0 || preparations != 0 {
					t.Fatalf("steps=%q holders=%d preparations=%d: %v", got, holders, preparations, err)
				}
			case tc.agentless:
				if err != nil || got != "publication allocation status" || holders != 0 || preparations != 0 {
					t.Fatalf("steps=%q holders=%d preparations=%d: %v", got, holders, preparations, err)
				}
			case tc.outcome == "same run":
				if !handled || err != nil || got != "publication allocation status session holder" || out.String() != string(status)+"\n" || preparations != 1 {
					t.Fatalf("steps=%q: %v\n%s", got, err, out.String())
				}
			default:
				want := "Chat membership " + member.ID + " for box coder is revoked. "
				if !stoppedDuring(err) || !strings.HasPrefix(err.Error(), want) || got != "publication allocation status session" {
					t.Fatalf("the session escaped the run check: steps=%q: %v", got, err)
				}
				if _, statErr := os.Stat(started); tc.outcome == "stopped" && !os.IsNotExist(statErr) {
					t.Fatalf("the stopped run was started again: %v", statErr)
				}
			}
		})
	}
}
