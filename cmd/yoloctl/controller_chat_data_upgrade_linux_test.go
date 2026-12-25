package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/session"
)

func TestChatDataUpgradeStartsOnlyTheReplacementSession(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		running, retired     bool
		finishedAfterConsent bool
		stopAfterConnect     bool
		command              bool // no agent, a declared session_command
		workload             bool // the command ran before the upgrade
		blocked              bool
		want                 string
	}{
		{name: "running", running: true, retired: true, want: "prepare allocate connect session holder"},
		{name: "stopped after replacement", running: true, retired: true, stopAfterConnect: true, want: "prepare allocate connect session"},
		{name: "running workload", running: true, retired: true, command: true, workload: true, want: "prepare allocate connect holder"},
		{name: "workload stopped after replacement", running: true, retired: true, stopAfterConnect: true, command: true, workload: true, want: "prepare allocate connect"},
		{name: "workload finished after consent", running: true, command: true, workload: true, finishedAfterConsent: true, want: "prepare"},
		{name: "ended workload", running: true, retired: true, command: true, want: "allocate connect"},
		{name: "previously stopped", retired: true, want: "allocate"},
		{name: "running Pi without provider", running: true, retired: true, blocked: true, want: "allocate"},
		{name: "initially absent"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := setupAgentStartFixture(t)
			cfg, err := agentbox.Load("default", "coder")
			if err != nil {
				t.Fatal(err)
			}
			if tc.blocked {
				cfg.Agent, cfg.Model, cfg.AgentSession = "pi", "bare", nil
			}
			if tc.command {
				cfg.Agent, cfg.Account, cfg.AgentSession = "none", "none", nil
				cfg.SessionCommand = []string{"my-service"}
				if err := cfg.Save(); err != nil {
					t.Fatal(err)
				}
			}
			store, inventory := roomRuntimeFixture(t)
			room, err := ensureManagedRoom(store, chatRuntimeRequest{DefaultHuman: "person", backend: managedchat.ServerBackendVM}, inventory)
			if err != nil {
				t.Fatal(err)
			}
			inventory.Declarations[cfg.Name] = cfg.ID
			room, err = store.Enroll(managedchat.Box{Name: cfg.Name, ID: cfg.ID}, room.Generation, inventory)
			if err != nil {
				t.Fatal(err)
			}
			member := room.Members[0]
			plan := chatDataUpgradePlan{Disk: store.DiskID, Room: room.ID}
			target := chatDataUpgradeTarget{Box: cfg.Name, BoxID: cfg.ID, Member: member.ID, Running: tc.running, Workload: tc.workload, Retired: tc.retired}
			retirements := managedchat.UpgradeRetirements{Dir: t.TempDir()}
			if tc.retired {
				target.Run = container.Run{ID: strings.Repeat("a", 64), StartedAt: "2026-12-10T00:00:00Z", PID: 41}
				if err := retirements.Record(plan.retirement(target)); err != nil {
					t.Fatal(err)
				}
			}
			if err := checkMissingChatDataUpgradeRuntime(plan, target, retirements); err != nil {
				t.Fatal(err)
			}

			// The existing engine fixture has a stopped container ready to
			// start. Expose it only once migration allocates the replacement.
			limactl := filepath.Join(dir, "limactl")
			if err := os.Rename(limactl, limactl+"-fixture"); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(limactl, []byte(`#!/bin/sh
case "$*" in
  *'systemctl is-active'*) printf 'inactive\n'; exit 3 ;;
  *'nerdctl inspect'*)
    if [ -f "$START_TEST_FIXTURE/old-running.json" ]; then
      cat "$START_TEST_FIXTURE/old-running.json"
      exit 0
    fi
    if [ ! -f "$START_TEST_FIXTURE/allocated" ]; then
      printf 'no such container\n' >&2
      exit 1
    fi ;;
esac
exec "$START_TEST_FIXTURE/limactl-fixture" "$@"
`), 0700); err != nil {
				t.Fatal(err)
			}
			var steps []string
			swapBinarySeams(t, false, false, func(context.Context, *container.Client) error {
				steps = append(steps, "prepare")
				return nil
			})
			verify, runtime, preflight := verifyChatDataUpgradeStorage, managedReconcileRuntime, preflightManagedReconcile
			connect, start, holder := connectStartedChatParticipantFn, startSessionWithoutAttachFn, startHolderUnitFn
			t.Cleanup(func() {
				verifyChatDataUpgradeStorage, managedReconcileRuntime, preflightManagedReconcile = verify, runtime, preflight
				connectStartedChatParticipantFn, startSessionWithoutAttachFn, startHolderUnitFn = connect, start, holder
			})
			verifyChatDataUpgradeStorage = func(context.Context) error { return nil }
			preflightManagedReconcile = func(context.Context, *container.Client, *agentbox.Config) (func(bool) error, error) {
				return nil, nil
			}
			managedReconcileRuntime = func(c *container.Client, _ io.Writer) (agentbox.StateInspector, agentbox.Applier) {
				return fixedInspector{state: &agentbox.ActualState{}}, &chatMemberEventApplier{start: func(ctx context.Context) error {
					steps = append(steps, "allocate")
					if err := os.WriteFile(filepath.Join(dir, "allocated"), nil, 0600); err != nil {
						return err
					}
					if agentbox.StoppedCreation(ctx) != (!tc.running || tc.blocked) {
						t.Fatal("replacement lost approved running or stopped intent")
					}
					if agentbox.StoppedCreation(ctx) {
						return nil
					}
					return c.Start(ctx, cfg.Name)
				}}
			}
			connectStartedChatParticipantFn = func(context.Context, *agentbox.Config, io.Writer) {
				steps = append(steps, "connect")
				if tc.stopAfterConnect {
					if err := os.Remove(filepath.Join(dir, "started")); err != nil {
						t.Fatal(err)
					}
				}
			}
			startSessionWithoutAttachFn = func(ctx context.Context, c *container.Client, space, box string, out io.Writer, noAutoupdate, updated bool, launch sessionStartOptions) error {
				steps = append(steps, "session")
				if !spaceOperationHeld(ctx) || ctx.Value(preparedSessionBinaryKey{}) != space || !noAutoupdate || reportDetachedStartup(ctx) == nil {
					t.Fatal("detached launch lost the space lock, preparation or upgrade options")
				}
				lock, err := agentsession.LockBox(space, box)
				if err != nil {
					return err
				}
				lock.Release()
				return start(ctx, c, space, box, out, noAutoupdate, updated, launch)
			}
			startHolderUnitFn = func(_ context.Context, _ *container.Client, spec session.UnitSpec) error {
				steps = append(steps, "holder")
				return writeStartFixtureHolder(dir, spec.LaunchToken)
			}
			client := container.New(cfg.Space)
			var old *container.Details
			if tc.finishedAfterConsent {
				// A pre-launcher container continues to run after its job exits.
				// Consent saw a live holder. Before this participant's turn,
				// the job finished. The holder is now inactive (swapBinarySeams).
				raw, err := os.ReadFile(filepath.Join(dir, "same-running.json"))
				if err != nil {
					t.Fatal(err)
				}
				legacy := filepath.Join(dir, "old-running.json")
				raw = []byte(strings.ReplaceAll(string(raw), strings.Repeat("f", 64), strings.Repeat("e", 64)))
				if err := os.WriteFile(legacy, raw, 0600); err != nil {
					t.Fatal(err)
				}
				old, err = client.Inspect(t.Context(), cfg.Name)
				if err != nil || old == nil || !old.Running || old.ID != strings.Repeat("e", 64) {
					t.Fatalf("old participant: %+v, %v", old, err)
				}
				target.Run = container.RunOf(old)
				retire := retireChatDataUpgradeRun
				t.Cleanup(func() { retireChatDataUpgradeRun = retire })
				retireChatDataUpgradeRun = func(_ context.Context, _ *container.Client, _ *agentbox.Config, current *container.Details, _ io.Writer) error {
					if container.RunOf(current) != target.Run {
						t.Fatal("expected the approved container run")
					}
					return os.Rename(legacy, filepath.Join(dir, "old-retired.json"))
				}
			}
			if tc.finishedAfterConsent {
				// Another container run than the approved one is refused with the
				// same remedy.
				other := target
				other.Run.ID = strings.Repeat("d", 64)
				err := migrateOneChatDataBox(held(t.Context()), client, store, room, member, plan, other, cfg, old, retirements, io.Discard)
				if want := "box " + cfg.Name + " runtime changed since migration consent; run yoloctl space upgrade " + cfg.Space + " again to review the current targets"; err == nil || err.Error() != want {
					t.Fatalf("another run: %v, want %q", err, want)
				}
				steps = nil
			}
			err = migrateOneChatDataBox(held(t.Context()), client, store, room, member, plan, target, cfg, old, retirements, io.Discard)
			if tc.finishedAfterConsent {
				// Refused before the retirement: a saved one would let a retry
				// start the finished command again.
				_, kept := os.Stat(filepath.Join(dir, "old-running.json"))
				if err == nil || !strings.Contains(err.Error(), "changed since migration consent; run yoloctl space upgrade") ||
					strings.Join(steps, " ") != tc.want || kept != nil || retirements.Read(cfg.ID) != nil {
					t.Fatalf("finished command: steps=%v, error=%v, old container %v", steps, err, kept)
				}
				wantMovedInvites(t, store)
				return
			}
			// Its channels are gone with the old container.
			wantMovedInvites(t, store, member.ID)
			var stopped *container.StoppedDuringOperation
			if strings.Join(steps, " ") != tc.want || tc.stopAfterConnect && !errors.As(err, &stopped) || !tc.stopAfterConnect && err != nil {
				t.Fatalf("migration steps=%v, error=%v, want %q", steps, err, tc.want)
			}
			if !tc.running || tc.blocked || tc.stopAfterConnect {
				if _, err := os.Stat(filepath.Join(dir, "started")); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("ineligible replacement started: %v", err)
				}
			}
		})
	}
}
