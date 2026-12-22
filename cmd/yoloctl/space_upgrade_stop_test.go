package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/spf13/cobra"
)

func TestBoundUpgradeStopUsesSessionAwareResultPath(t *testing.T) {
	run := container.Run{ID: strings.Repeat("a", 64), StartedAt: "2026-12-18T10:00:00Z", PID: 42}
	running := boxTarget{Present: true, Running: true, Native: true, ID: run.ID, Run: run}
	stopped := running
	stopped.Running, stopped.RunStopped, stopped.Run.PID = false, true, 0
	changed := running
	changed.Run.StartedAt = "2026-12-18T11:00:00Z"
	failure := errors.New("stop refused by engine")
	uncertain := &agentbox.NativeEffectsUncertain{Cause: errors.New("stop reply lost")}
	cases := []struct {
		name                  string
		before, after         boxTarget
		stopErr, holderErr    error
		wantReport, wantError bool
		wantCalls             []string
	}{
		{"same run", running, stopped, nil, nil, true, false, []string{"read", "holder", "forwards", "stop", "endpoint", "session", "read"}},
		{"already stopped", stopped, stopped, nil, nil, false, false, []string{"read"}},
		{"already absent", boxTarget{Absent: true}, boxTarget{Absent: true}, nil, nil, false, false, []string{"read"}},
		{"new run same cid", changed, changed, nil, nil, false, true, []string{"read"}},
		{"container disappeared after stop", running, boxTarget{Absent: true}, nil, nil, false, false, []string{"read", "holder", "forwards", "stop", "endpoint", "session", "read"}},
		{"concurrent stop", running, stopped, &container.StoppedDuringOperation{Box: "worker"}, nil, false, false, []string{"read", "holder", "forwards", "stop"}},
		{"engine failure", running, running, failure, nil, false, true, []string{"read", "holder", "forwards", "stop", "endpoint", "session", "read"}},
		{"uncertain engine", running, stopped, uncertain, nil, false, true, []string{"read", "holder", "forwards", "stop"}},
		{"uncertain holder", running, stopped, nil, uncertain, false, true, []string{"read", "holder"}},
		{"ambiguous final", running, boxTarget{Present: true, ID: run.ID, RunUncertain: true}, nil, nil, false, true, []string{"read", "holder", "forwards", "stop", "endpoint", "session", "read"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			target := upgradeFinalStopTarget{Name: "worker", Target: upgradeTarget{Run: run, Running: true}}
			var calls []string
			readCount := 0
			step := func(name string) func(context.Context) error {
				return func(context.Context) error { calls = append(calls, name); return nil }
			}
			steps := boxStopSteps{
				read: func(context.Context) (boxTarget, error) {
					calls = append(calls, "read")
					readCount++
					if readCount == 1 {
						return tc.before, nil
					}
					return tc.after, nil
				},
				holder:   func(context.Context, bool) error { calls = append(calls, "holder"); return tc.holderErr },
				forwards: func(context.Context, bool) error { calls = append(calls, "forwards"); return nil },
				stop: func(ctx context.Context, target boxTarget) error {
					calls = append(calls, "stop")
					if target.Run != run || !container.RequiresStopRun(ctx) {
						t.Fatalf("unbound engine stop %+v", target)
					}
					d := &container.Details{Name: "worker", ID: run.ID, Running: true, PID: run.PID, StartedAt: run.StartedAt}
					if err := container.CheckRequiredStopRun(ctx, d); err != nil {
						t.Fatal(err)
					}
					return tc.stopErr
				},
				endpoint: step("endpoint"), sessionState: step("session"), reapNamespaces: step("namespace"),
			}
			reply, err := boundUpgradeStop(t.Context(), target, steps)
			if reply.Stopped != tc.wantReport || (err != nil) != tc.wantError || !reflect.DeepEqual(calls, tc.wantCalls) {
				t.Fatalf("stop %+v, %v, calls %v, expected %v", reply, err, calls, tc.wantCalls)
			}
			if tc.stopErr == uncertain || tc.holderErr == uncertain {
				if !workerEffectsUncertain(err) {
					t.Fatal("uncertainty was lost")
				}
			}
		})
	}
}

func TestFinalUpgradeStopsRetainUnattemptedRowsAfterReplacementFailure(t *testing.T) {
	boxes := []boxstate.Box{
		upgradeTestBox("first", boxstate.RuntimeRunning, boxstate.SessionBuildCurrent),
		upgradeTestBox("second", boxstate.RuntimeRunning, boxstate.SessionBuildCurrent),
		upgradeTestBox("third", boxstate.RuntimeRunning, boxstate.SessionBuildCurrent),
		upgradeTestBox("unchanged", boxstate.RuntimeRunning, boxstate.SessionBuildCurrent),
		upgradeTestBox("stopped", boxstate.RuntimeStopped, boxstate.SessionBuildCurrent),
	}
	for _, tc := range []struct {
		name    string
		failure error
		want    []string
	}{
		{"definite", errors.New("fixture replacement failed"), []string{"recreate first", "recreate second", "stop second", "stop third"}},
		{"lost reply", &controller.OutcomeUnknown{ID: "fixture", Method: "box.recreate", Space: "test", Cause: io.EOF}, []string{"recreate first", "recreate second"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []string
			ops := spaceUpgradeOps{
				sessionRestartOffer: sessionRestartOffer{
					interactive: true, in: strings.NewReader("all\n"), errw: io.Discard,
					inventory: func(context.Context) ([]boxstate.Box, error) { return boxes, nil },
					drift: func(_ context.Context, names []string) ([]boxDriftView, error) {
						var view []boxDriftView
						for _, name := range names {
							for _, box := range boxes {
								if box.Name == name {
									drift := boxstate.DriftNeedsRecreate
									if name == "unchanged" {
										drift = boxstate.DriftInSync
									}
									view = append(view, upgradeTestDrift(t, box, drift))
								}
							}
						}
						return view, nil
					},
				},
				room: upgradeNoRoom,
				recreate: func(_ context.Context, row spaceUpgradeRow) error {
					calls = append(calls, "recreate "+row.box.Name)
					if row.box.Name == "second" {
						return tc.failure
					}
					return nil
				},
				stop: func(_ context.Context, target upgradeFinalStopTarget) (upgradeFinalStopResult, error) {
					calls = append(calls, "stop "+target.Name)
					if target.Target.Run.PID != 42 || target.Target.Run.StartedAt == "" {
						t.Fatalf("unbound final target %+v", target)
					}
					return upgradeFinalStopResult{Stopped: true}, nil
				},
			}
			err := runSpaceUpgrade(t.Context(), "test", ops)
			if !errors.Is(err, tc.failure) || !slices.Equal(calls, tc.want) {
				t.Fatalf("calls %v, error %v, want %v", calls, err, tc.want)
			}
		})
	}
}

func TestUpgradeParticipantFailureKeepsTheOriginalRuns(t *testing.T) {
	for _, scenario := range []string{"decline", "unattended", "partial", "agent not started"} {
		t.Run(scenario, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			root, err := layout.SpaceBundleDir("work")
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(root, 0700); err != nil {
				t.Fatal(err)
			}
			boot := &spaceconfig.Bootstrap{Name: "work", DiskID: managedchat.NewID()}
			room := &managedchat.Room{ID: managedchat.NewID(), Generation: 5, DiskID: boot.DiskID, Server: managedchat.Box{Name: "chat", ID: managedchat.NewID()}}
			plan := chatDataUpgradePlan{Disk: boot.DiskID, Room: room.ID, RoomGeneration: room.Generation}
			var inventory []controllerBoxView
			views := map[string]boxDriftView{}
			var targets []upgradeFinalStopTarget
			// The server and this ordinary workload have identical command lines.
			workload, err := agentbox.ParseUpgradeManifest(upgradeFixtureBytes(t, "base/declarations/ordinary.yaml"))
			if err != nil {
				t.Fatal(err)
			}
			for i, name := range []string{"first", "second", "chat", "ordinary"} {
				b := upgradeTestBox(name, boxstate.RuntimeRunning, "")
				b.Space, b.Config.Space, b.Config.ID = boot.Name, boot.Name, managedchat.NewID()
				b.Container.ID = strings.Repeat(string("abcd"[i]), 64)
				if i >= 2 {
					b.Config.SessionCommand = workload.SessionCommand
				}
				if name == "chat" {
					b.Config.ID = room.Server.ID
				}
				view := upgradeTestDrift(t, b, boxstate.DriftNeedsRecreate)
				views[name] = view
				inventory = append(inventory, controllerBoxView{State: b, Config: b.Config, Container: b.Container})
				if i < 2 {
					member := managedchat.NewID()
					room.Members = append(room.Members, managedchat.Member{Name: name, BoxID: b.Config.ID, ID: member})
					target := chatDataUpgradeTarget{Box: name, BoxID: b.Config.ID, Member: member, Run: view.Upgrade.Run, Running: true}
					target.ChatFolders[0].Inode = uint64(i + 1)
					plan.Targets = append(plan.Targets, target)
					targets = append(targets, upgradeFinalStopTarget{Name: name, ID: b.Config.ID, Target: *view.Upgrade, Participant: &upgradeParticipantStop{Room: room.ID, Member: member, Generation: room.Generation}})
				}
			}
			oldCall, oldRead, oldSend, oldTerminal := callControllerView, readRetainedChatInventory, sendChatDataUpgrade, spaceUpgradeVMInteractive
			t.Cleanup(func() {
				callControllerView, readRetainedChatInventory, sendChatDataUpgrade, spaceUpgradeVMInteractive = oldCall, oldRead, oldSend, oldTerminal
			})
			spaceUpgradeVMInteractive = func(*cobra.Command) bool { return scenario != "unattended" }
			readRetainedChatInventory = func(context.Context, *retainedChatReader, *spaceconfig.Bootstrap, bool, chatDataUpgradePlan, io.Writer) (chatUpgradeInventory, error) {
				return chatUpgradeInventory{Plan: plan, StopTargets: targets}, nil
			}
			var stopped []string
			moved, converted := 0, 0
			failure := errors.New("second participant conversion failed")
			sendChatDataUpgrade = func(_ context.Context, _ *spaceconfig.Bootstrap, request chatDataUpgradeRequest, out, _ io.Writer) error {
				if scenario != "partial" && scenario != "agent not started" || !slices.Equal(request.Targets, plan.Targets) {
					t.Fatal("unapproved conversion")
				}
				converted++
				inventory[0].Container.ID = strings.Repeat("e", 64)
				if scenario == "agent not started" {
					inventory[1].Container.ID = strings.Repeat("f", 64)
					return json.NewEncoder(out).Encode([]chatAgentNotStarted{{Box: "first", Reason: "provider credentials expired"}})
				}
				return failure
			}
			callControllerView = func(_ context.Context, _ *spaceconfig.Bootstrap, req controller.Request, streams controller.ClientIO) error {
				reply := json.NewEncoder(streams.Out)
				switch req.Method {
				case upgradeDeclarationsMethod:
					if scenario == "partial" {
						return reply.Encode(declarationUpgradeResult{Boxes: []upgradedDeclaration{{Name: "kept", Kept: "kept settings"}}})
					}
					return reply.Encode(declarationUpgradeResult{})
				case upgradeReviewInventoryMethod:
					if !slices.Equal(req.Args, []string{"kept"}) {
						t.Fatalf("unexpected kept targets %v", req.Args)
					}
					return reply.Encode(upgradeReviewInventoryReply{Boxes: inventory, KeptStopErrors: map[string]string{"kept": "cannot inspect run"}})
				case chatMigrateMethod:
					moved++
					room.Backend = managedchat.ServerBackendVM
					return reply.Encode(chatUpgradeResult{ServiceMoved: true})
				case "box.inventory":
					return reply.Encode(inventory)
				case "chat.status":
					return reply.Encode(managedchat.Status{Room: room})
				case boxDriftMethod:
					var drift []boxDriftView
					for _, name := range req.Args {
						if name != "chat" && name != "ordinary" {
							t.Fatalf("participant reviewed twice: %s", name)
						}
						drift = append(drift, views[name])
					}
					return reply.Encode(drift)
				case upgradeStopMethod:
					var target upgradeFinalStopTarget
					if err := json.Unmarshal([]byte(req.Flags[upgradeStopFlag][0]), &target); err != nil {
						t.Fatal(err)
					}
					if target.Name == "chat" || target.Target.Run != views[target.Name].Upgrade.Run {
						t.Fatalf("retargeted final stop: %+v", target)
					}
					if target.Name != "ordinary" {
						member, err := room.RevokeTarget(target.Name)
						if err != nil || target.Participant == nil || target.Participant.Member != member.ID || target.ID != member.BoxID {
							t.Fatalf("lost membership: %+v", target)
						}
					}
					// The old ID of the completed replacement has retired.
					if target.Name == "first" && converted != 0 {
						return reply.Encode(upgradeFinalStopResult{})
					}
					stopped = append(stopped, target.Name)
					return reply.Encode(upgradeFinalStopResult{Stopped: true})
				default:
					t.Fatalf("unexpected operation %s", req.Method)
					return nil
				}
			}
			var log, questions bytes.Buffer
			t.Cleanup(bindCLITestLogger(t, &log))
			cmd := newSpaceUpgradeCmd()
			cmd.SetContext(context.WithValue(t.Context(), retainedChatInventoryKey{}, &retainedChatReader{}))
			cmd.SetErr(&questions)
			cmd.SetOut(io.Discard)
			answer := "n\n"
			if scenario == "partial" || scenario == "agent not started" {
				answer = "y\n"
			}
			cmd.SetIn(strings.NewReader(answer))
			err = finishSpaceUpgrade(cmd, boot, spaceUpgradeVMResult{})
			want := []string{"first", "ordinary", "second"}
			if scenario == "partial" {
				want = want[1:]
				if !errors.Is(err, failure) || strings.Count(err.Error(), "box kept final upgrade stop: cannot inspect run") != 1 || converted != 1 || !strings.HasPrefix(inventory[0].Container.ID, "e") {
					t.Fatalf("partial conversion: %v", err)
				}
				data, err := os.ReadFile(filepath.Join(root, chatDataUpgradeCheckpoint))
				var saved chatDataUpgradePlan
				if err != nil || json.Unmarshal(data, &saved) != nil || saved.Targets[1] != plan.Targets[1] {
					t.Fatal("lost unconverted member or folders")
				}
			} else if scenario == "agent not started" {
				want = []string{"ordinary"}
				if err == nil || converted != 1 || strings.Count(log.String(), "first (agent session startup failed): provider credentials expired") != 1 {
					t.Fatalf("migrated agent that did not start: %v\n%s", err, &log)
				}
			} else if (err == nil) != (scenario == "decline") || converted != 0 {
				t.Fatalf("decline or unattended status: %v", err)
			}
			if moved != 1 || !room.Backend.IsService() || !slices.Equal(stopped, want) || strings.Count(log.String(), upgradeStopWarning) != 1 || strings.Contains(questions.String(), "recreate chat") {
				t.Fatalf("moves %d, stopped %v, output %s %s", moved, stopped, &log, &questions)
			}
		})
	}
}
