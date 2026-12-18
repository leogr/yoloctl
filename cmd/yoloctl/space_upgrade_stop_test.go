package main

import (
	"context"
	"errors"
	"io"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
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
