package agentbox

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/openshell"
)

// retiredRunFixture is a run as the restart's stop selected it (running) and
// the same container as the start then observes it (inactive).
func retiredRunFixture() (run, inactive OpenShellRuntime, d *container.Details) {
	started := time.Date(2026, 12, 4, 22, 0, 0, 123, time.UTC)
	run = OpenShellRuntime{ContainerID: strings.Repeat("ab", 32), PID: 4242, StartedAt: started, Running: true,
		ControlRoot: "/var/lib/yoloctl/openshell/coder", RecordSHA256: strings.Repeat("c", 64),
		Launch: openshell.HelperLaunch{Workdir: "/workdir"}}
	run.Record.Generation = "g1"
	inactive = run
	inactive.Running, inactive.PID = false, 0
	d = &container.Details{ID: run.ContainerID, Status: "exited", InactiveTaskFieldsObserved: true, StartedAt: started.Format(time.RFC3339Nano)}
	return run, inactive, d
}

const changedRun = "after this restart stopped it, so the restart changed nothing more"

var restartedBox = &Config{Name: "coder", Space: "dev"}

// The start's retirement is skipped only for this operation's completed stop
// of exactly the run it observes inactive. Without a retirement the start
// stops the run as a standalone start does. A completed stop of another run
// refuses before any stop (archyNino's audit), and a run that is not the
// selected inactive one refuses at the read, as before.
func TestStartSkipsOnlyTheRetiredRun(t *testing.T) {
	for _, tc := range []struct {
		name    string
		change  func(run, selected, current *OpenShellRuntime, d *container.Details) *NativeRetirement
		stopped bool   // the standalone start's stop ran
		refused string // the read refused before any stop
	}{
		{name: "the retired run, history kept", change: func(run, _, _ *OpenShellRuntime, _ *container.Details) *NativeRetirement {
			return newNativeRetirement(*run)
		}},
		{name: "the retired run, history erased", change: func(run, selected, current *OpenShellRuntime, d *container.Details) *NativeRetirement {
			selected.StartedAt, current.StartedAt, d.StartedAt = time.Time{}, time.Time{}, ""
			return newNativeRetirement(*run)
		}},
		{name: "the retired run, stopped before the restart", change: func(run, _, _ *OpenShellRuntime, _ *container.Details) *NativeRetirement {
			stopped := *run
			stopped.Running, stopped.PID = false, 0
			return newNativeRetirement(stopped)
		}},
		{name: "standalone start", stopped: true, change: func(*OpenShellRuntime, *OpenShellRuntime, *OpenShellRuntime, *container.Details) *NativeRetirement {
			return nil
		}},
		{name: "zero retirement", stopped: true, change: func(*OpenShellRuntime, *OpenShellRuntime, *OpenShellRuntime, *container.Details) *NativeRetirement {
			return &NativeRetirement{}
		}},
		{name: "same-name replacement", refused: changedRun, change: func(run, selected, current *OpenShellRuntime, d *container.Details) *NativeRetirement {
			replacement := strings.Repeat("cd", 32)
			selected.ContainerID, current.ContainerID, d.ID = replacement, replacement, replacement
			return newNativeRetirement(*run)
		}},
		{name: "another runtime record", refused: changedRun, change: func(run, _, _ *OpenShellRuntime, _ *container.Details) *NativeRetirement {
			other := *run
			other.RecordSHA256 = strings.Repeat("d", 64)
			return newNativeRetirement(other)
		}},
		{name: "another generation", refused: changedRun, change: func(run, _, _ *OpenShellRuntime, _ *container.Details) *NativeRetirement {
			other := *run
			other.Record.Generation = "g0"
			return newNativeRetirement(other)
		}},
		{name: "another launch since the stop", refused: changedRun, change: func(run, selected, current *OpenShellRuntime, d *container.Details) *NativeRetirement {
			later := run.StartedAt.Add(time.Second)
			selected.StartedAt, current.StartedAt, d.StartedAt = later, later, later.Format(time.RFC3339Nano)
			return newNativeRetirement(*run)
		}},
		{name: "history the stop did not see", refused: changedRun, change: func(run, _, _ *OpenShellRuntime, _ *container.Details) *NativeRetirement {
			unseen := *run
			unseen.StartedAt = time.Time{}
			return newNativeRetirement(unseen)
		}},
		{name: "running again at the handoff", refused: "start identity changed", change: func(run, _, current *OpenShellRuntime, d *container.Details) *NativeRetirement {
			current.Running, current.PID, d.Running, d.PID, d.Status = true, 99, true, 99, "running"
			return newNativeRetirement(*run)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run, selected, d := retiredRunFixture()
			current := selected
			retired := tc.change(&run, &selected, &current, d)
			stops := 0
			err := stopPreviousNativeRun(t.Context(), restartedBox, selected, selected.ContainerID, retired,
				func(context.Context) (OpenShellRuntime, *container.Details, error) { return current, d, nil },
				func(context.Context) error { stops++; return nil })
			switch {
			case tc.refused != "":
				if err == nil || !strings.Contains(err.Error(), tc.refused) || stops != 0 {
					t.Fatalf("err %v, stops %d", err, stops)
				}
			case err != nil || stops != map[bool]int{true: 1, false: 0}[tc.stopped]:
				t.Fatalf("err %v, stops %d, want stopped %t", err, stops, tc.stopped)
			}
		})
	}
}

// A run lost at the handoff ends the start before any effect, and the
// standalone stop's failure is the start's, as before.
func TestStartRetirementKeepsReadAndStopFailures(t *testing.T) {
	run, selected, d := retiredRunFixture()
	gone := errors.New("no such container")
	err := stopPreviousNativeRun(t.Context(), restartedBox, selected, selected.ContainerID, newNativeRetirement(run),
		func(context.Context) (OpenShellRuntime, *container.Details, error) {
			return OpenShellRuntime{}, nil, gone
		},
		func(context.Context) error { t.Fatal("stopped a lost run"); return nil })
	if !errors.Is(err, gone) {
		t.Fatal(err)
	}
	failed := errors.New("engine stop failed")
	err = stopPreviousNativeRun(t.Context(), restartedBox, selected, selected.ContainerID, nil,
		func(context.Context) (OpenShellRuntime, *container.Details, error) { return selected, d, nil },
		func(context.Context) error { return failed })
	if !errors.Is(err, failed) {
		t.Fatal(err)
	}
}

// The restart's start compares the container now behind the name with the
// retired run before any effect, naming the command for what is there now.
func TestCheckRestartTarget(t *testing.T) {
	run, _, _ := retiredRunFixture()
	for _, tc := range []struct {
		name    string
		change  func(d *container.Details) *container.Details
		running bool   // the start's own listing shows it running
		refused string // "" when the retired run is still there
	}{
		{name: "the retired run", change: func(d *container.Details) *container.Details { return d }},
		{name: "the retired run, history erased", change: func(d *container.Details) *container.Details { d.StartedAt = ""; return d }},
		{name: "removed", refused: "was removed after this restart stopped it, so the restart changed nothing more; to start it as it is now: yoloctl box start coder --space dev",
			change: func(*container.Details) *container.Details { return nil }},
		{name: "replaced", refused: "was replaced by another container after this restart stopped it, so the restart changed nothing more; to start it as it is now: yoloctl box start coder --space dev",
			change: func(d *container.Details) *container.Details { d.ID = strings.Repeat("cd", 32); return d }},
		{name: "running again", refused: "yoloctl box restart coder --space dev", change: func(d *container.Details) *container.Details {
			d.Running, d.PID, d.Status = true, 7, "running"
			return d
		}},
		{name: "listed running", running: true, refused: "yoloctl box restart coder --space dev",
			change: func(d *container.Details) *container.Details { return d }},
		{name: "launched again since", refused: "was launched again", change: func(d *container.Details) *container.Details {
			d.StartedAt = run.StartedAt.Add(time.Second).Format(time.RFC3339Nano)
			return d
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, d := retiredRunFixture()
			observed := tc.change(d)
			if err := CheckRestartTarget(t.Context(), "dev", "coder", observed, tc.running); err != nil {
				t.Fatal("a start without a retirement refused:", err)
			}
			ctx := WithNativeRetirement(t.Context(), newNativeRetirement(run))
			err := CheckRestartTarget(ctx, "dev", "coder", observed, tc.running)
			if tc.refused == "" && err != nil || tc.refused != "" && (err == nil || !strings.Contains(err.Error(), tc.refused)) {
				t.Fatalf("err %v, want %q", err, tc.refused)
			}
			if !HasNativeRetirement(ctx) {
				t.Fatal("looking took the retirement from its start")
			}
		})
	}
}

// The restart's start refuses a changed native run when it selects it, before
// the caller withdraws forwards; without a retirement it is a standalone start.
// Looking does not take the retirement from its start.
func TestRestartStartRefusesAChangedRunAtItsFirstLook(t *testing.T) {
	run, selected, _ := retiredRunFixture()
	if err := refuseChangedRetiredRun(t.Context(), restartedBox, selected); err != nil {
		t.Fatal("a standalone start refused:", err)
	}
	retired := newNativeRetirement(run)
	ctx := WithNativeRetirement(t.Context(), retired)
	if err := refuseChangedRetiredRun(ctx, restartedBox, selected); err != nil {
		t.Fatal("the retired run refused:", err)
	}
	replacement := selected
	replacement.ContainerID = strings.Repeat("cd", 32)
	err := refuseChangedRetiredRun(ctx, restartedBox, replacement)
	if err == nil || !strings.Contains(err.Error(), changedRun) || !strings.Contains(err.Error(), "yoloctl box start coder --space dev") {
		t.Fatalf("a replacement: %v", err)
	}
	running := selected
	running.Running, running.PID = true, 7
	if refuseChangedRetiredRun(ctx, restartedBox, running) == nil {
		t.Fatal("a run started again was accepted")
	}
	if takeNativeRetirement(ctx) != retired {
		t.Fatal("looking took the retirement from its start")
	}
}

// A changed run ends the start transaction at its previous-run step: no
// stop, no preparation and nothing after it, not even cleanup. The retired
// run skips only the stop; a standalone start stops. Both reach preparation,
// where the fixture ends them.
func TestChangedRunHasNoSubsequentEffect(t *testing.T) {
	for _, tc := range []struct {
		name    string
		change  func(run, selected *OpenShellRuntime, d *container.Details) *NativeRetirement
		effects string
	}{
		{name: "the retired run", effects: "prepare",
			change: func(run, _ *OpenShellRuntime, _ *container.Details) *NativeRetirement {
				return newNativeRetirement(*run)
			}},
		{name: "standalone", effects: "stop prepare",
			change: func(*OpenShellRuntime, *OpenShellRuntime, *container.Details) *NativeRetirement { return nil }},
		{name: "same-name replacement", change: func(run, selected *OpenShellRuntime, d *container.Details) *NativeRetirement {
			selected.ContainerID, d.ID = strings.Repeat("cd", 32), strings.Repeat("cd", 32)
			return newNativeRetirement(*run)
		}},
		{name: "a later launch of the same container", change: func(run, selected *OpenShellRuntime, d *container.Details) *NativeRetirement {
			selected.StartedAt = run.StartedAt.Add(time.Second)
			d.StartedAt = selected.StartedAt.Format(time.RFC3339Nano)
			return newNativeRetirement(*run)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run, selected, d := retiredRunFixture()
			ctx := WithNativeRetirement(t.Context(), tc.change(&run, &selected, d))
			var effects []string
			effect := func(name string) { effects = append(effects, name) }
			step := func(name string) func(context.Context, *nativeStartedGeneration) error {
				return func(context.Context, *nativeStartedGeneration) error { effect(name); return nil }
			}
			prepared := errors.New("fixture reached generation preparation")
			err := completeNativeGenerationStart(ctx, nativeGenerationStartActions{
				preflight: func(context.Context) error { return nil },
				stopPrevious: func(ctx context.Context) error {
					return stopPreviousNativeRun(ctx, restartedBox, selected, selected.ContainerID, takeNativeRetirement(ctx),
						func(context.Context) (OpenShellRuntime, *container.Details, error) { return selected, d, nil },
						func(context.Context) error { effect("stop"); return nil })
				},
				retireSuperseded: func(context.Context) error { return nil },
				prepare: func(context.Context) (*nativeStartedGeneration, error) {
					effect("prepare")
					return nil, prepared
				},
				beforeStart: step("beforeStart"), start: step("start"), activate: step("activate"), ready: step("ready"), forwards: step("forwards"),
				cleanup: func(*detachedCleanup, *nativeStartedGeneration) error { effect("cleanup"); return nil },
			})
			got := strings.Join(effects, " ")
			if tc.effects == "" && (err == nil || !strings.Contains(err.Error(), changedRun) || got != "") || tc.effects != "" && (!errors.Is(err, prepared) || got != tc.effects) {
				t.Fatalf("err %v, effects %q, want %q", err, got, tc.effects)
			}
		})
	}
}

// The real stop entry retires nothing when it fails.
func TestFailedNativeStopRetiresNothing(t *testing.T) {
	previous := nativeVMRootAdmitted
	nativeVMRootAdmitted = func() bool { return true }
	t.Cleanup(func() { nativeVMRootAdmitted = previous })
	for _, verify := range []func(context.Context) error{nil, func(context.Context) error { return nil }} {
		client, _ := resultStopFixture(t, resultTargetJSON("coder", "fixture", true))
		retired, err := LiveApplier{Client: client, VerifyStorage: verify}.stopNativeRuntimeRetiring(t.Context(), "coder", resultTargetID)
		if err == nil || retired != nil {
			t.Fatalf("retired %v after %v", retired, err)
		}
	}
}
