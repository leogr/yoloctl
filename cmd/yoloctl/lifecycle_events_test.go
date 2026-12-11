package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/session"
	"github.com/leogr/yoloctl/internal/trigger"
)

func TestStoppedRunEvidenceRequiresAStopRequestAndAnExactTerminalRead(t *testing.T) {
	run := container.Run{ID: besideT, StartedAt: "start-one", PID: 42}
	running := boxTarget{ID: run.ID, Present: true, Running: true, Run: run}
	stopped := boxTarget{ID: run.ID, Present: true, RunStopped: true, Run: container.Run{ID: run.ID, StartedAt: run.StartedAt}}
	for _, tc := range []struct {
		name          string
		before, after boxTarget
		requested     bool
		want          container.Run
	}{
		{"commanded stop", running, stopped, true, run},
		{"commanded stop and removal", running, boxTarget{Absent: true}, true, run},
		{"idempotent stop", stopped, stopped, true, container.Run{}},
		{"unsolicited exit or missing acknowledgement", running, stopped, false, container.Run{}},
		{"unverified absence", running, boxTarget{}, true, container.Run{}},
		{"ambiguous terminal fields", running, boxTarget{ID: run.ID, Run: run, RunStopped: true, RunUncertain: true}, true, container.Run{}},
		{"paused after signal", running, boxTarget{ID: run.ID, Present: true, Run: run}, true, container.Run{}},
		{"replacement still running", running, running, true, container.Run{}},
		{"same container ran again", running, boxTarget{ID: run.ID, Run: container.Run{ID: run.ID, StartedAt: "start-two"}}, true, container.Run{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := stoppedRunEvidence(tc.before, tc.after, tc.requested); got != tc.want {
				t.Fatalf("ending run = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func captureLifecycleForTest(t *testing.T, events *[]controller.LifecycleFact) context.Context {
	t.Helper()
	return controller.WithLifecycleRecorder(t.Context(), controller.LifecycleCapture{
		DiskID: "fixture-disk", Record: func(_ context.Context, fact controller.LifecycleFact) error {
			*events = append(*events, fact)
			return nil
		},
	})
}

func TestBoxStartPublishesOnlyANewRunThatSurvivedTheResultPolicy(t *testing.T) {
	for _, drift := range []string{"none", "after start"} {
		t.Run(drift, func(t *testing.T) {
			setupExistingStartFixture(t, drift)
			recordStartFixtureStops(t)
			cfg, err := agentbox.Load("default", "coder")
			if err != nil {
				t.Fatal(err)
			}
			cfg.ID = agentbox.NewIdentity()
			cfg.Triggers = trigger.List{{Name: "fixture", On: trigger.BoxStarted,
				Run: trigger.Action{Command: []string{"box", "show", cfg.Name}}}}
			if err := cfg.Save(); err != nil {
				t.Fatal(err)
			}
			prepare := prepareNativeExistingStart
			t.Cleanup(func() { prepareNativeExistingStart = prepare })
			prepareNativeExistingStart = func(_ context.Context, c *container.Client, _ *agentbox.Config, _ bool) (nativePreparedStart, bool, error) {
				return &preparedStartFixture{startCtx: func(ctx context.Context) error {
					return c.Start(ctx, strings.Repeat("f", 64))
				}}, true, nil
			}
			var events []controller.LifecycleFact
			ctx := captureLifecycleForTest(t, &events)
			start := func() error {
				cmd := newAgentboxStartCmd()
				cmd.SetOut(io.Discard)
				cmd.SetErr(io.Discard)
				cmd.SetArgs([]string{cfg.Name, "--space", cfg.Space, "--no-attach", "--no-autoupdate"})
				return cmd.ExecuteContext(container.WithExpectedRuns(ctx))
			}
			err = start()
			if drift == "after start" {
				if err == nil || !strings.Contains(err.Error(), "start failed") || len(events) != 0 {
					t.Fatalf("rolled-back start: facts=%+v error=%v", events, err)
				}
				return
			}
			if err != nil || len(events) != 1 || events[0].Event != controller.BoxStarted ||
				events[0].DeclarationID != cfg.ID || events[0].Run.StartedAt != "2026-12-10T00:00:00Z" {
				t.Fatalf("first start: facts=%+v error=%v", events, err)
			}
			withCompletionResolver(t, []container.Container{{Name: cfg.Name, Image: cfg.Image, Status: "Up"}})
			if err := start(); err != nil || len(events) != 1 {
				t.Fatalf("repeated start: facts=%+v error=%v", events, err)
			}
		})
	}
}

func TestManagedSessionCommandPublishesItsFreshHolderOnly(t *testing.T) {
	calls := setupExistingStartFixture(t, "none")
	cfg, err := agentbox.Load("default", "coder")
	if err != nil {
		t.Fatal(err)
	}
	cfg.ID = agentbox.NewIdentity()
	cfg.Triggers = trigger.List{{Name: "fixture", On: trigger.SessionStarted,
		Run: trigger.Action{Command: []string{"box", "show", cfg.Name}}}}
	cfg.SessionCommand = []string{"fixture-workload"}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	withCompletionResolver(t, []container.Container{{Name: cfg.Name, Image: cfg.Image, Status: "Up"}})
	dir := filepath.Dir(calls)
	if err := os.WriteFile(filepath.Join(dir, "started"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	swapBinarySeams(t, true, false, func(context.Context, *container.Client) error { return nil })
	oldStart, oldMarker := startHolderUnitFn, readVMMarkerFn
	oldActive, oldMode := holderUnitActiveFn, sessionStartModeFn
	t.Cleanup(func() {
		startHolderUnitFn, readVMMarkerFn = oldStart, oldMarker
		holderUnitActiveFn, sessionStartModeFn = oldActive, oldMode
	})
	var marker session.Marker
	holderUnitActiveFn = func(context.Context, *container.Client, string) bool { return marker.LaunchToken != "" }
	readVMMarkerFn = func(context.Context, *container.Client, string) (session.Marker, bool) {
		return marker, marker.LaunchToken != ""
	}
	sessionStartModeFn = func(context.Context, *container.Client, string) (sessionStartMode, session.RunIdentity, agentbox.HostPrograms, error) {
		return startExec, session.RunIdentity{}, agentbox.HostPrograms{}, nil
	}
	startHolderUnitFn = func(_ context.Context, _ *container.Client, spec session.UnitSpec) error {
		if !slices.Contains(spec.Argv, cfg.SessionCommand[0]) || !session.ValidLaunchToken(spec.LaunchToken) {
			t.Fatalf("managed command did not get its own holder token: %+v", spec)
		}
		marker = session.Marker{LaunchToken: spec.LaunchToken, HolderPID: 41, StartedAt: time.Unix(1, 0)}
		return os.WriteFile(filepath.Join(dir, "holder"), nil, 0o600)
	}
	var events []controller.LifecycleFact
	capture := captureLifecycleForTest(t, &events)
	for range 2 {
		ctx := container.WithExpectedRuns(held(capture))
		if _, err := ensureAgentSession(ctx, container.New(cfg.Space), cfg.Space, cfg.Name, io.Discard, true, nil, sessionStartOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	if len(events) != 1 || events[0].Event != controller.SessionStarted ||
		events[0].LaunchToken != marker.LaunchToken || events[0].Holder != marker.Identity() || events[0].Generation != 0 {
		t.Fatalf("agentless managed holder facts = %+v", events)
	}
}

func TestTrackedLaunchPublishesNewAndResumedHolderEvidence(t *testing.T) {
	f := newIdentityFixture(t)
	cfg := claudeBox()
	cfg.ID = agentbox.NewIdentity()
	cfg.Triggers = trigger.List{{Name: "fixture", On: trigger.SessionStarted,
		Run: trigger.Action{Command: []string{"box", "show", cfg.Name}}}}
	var events []controller.LifecycleFact
	run := captureTrackedLaunchLifecycle(t, f, cfg, &events)
	for i, mode := range []string{"new", "resume"} {
		entries := cfg.Triggers
		foreground := trigger.Entry{Name: "foreground", On: trigger.AgentSessionStarted,
			Run: trigger.Action{Command: []string{"box", "show", cfg.Name}}}
		if i == 0 {
			cfg.Triggers = trigger.List{foreground}
		} else {
			cfg.Triggers = append(slices.Clone(entries), foreground)
		}
		rec, err := f.launchOnce(cfg, sessionStartOptions{})
		if err != nil {
			t.Fatal(err)
		}
		want := []trigger.Event{trigger.AgentSessionStarted}
		if i > 0 {
			want = []trigger.Event{trigger.SessionStarted, trigger.AgentSessionStarted}
		}
		if len(events) != len(want) {
			t.Fatalf("%s emitted %d facts, want %d", mode, len(events), len(want))
		}
		for j, event := range want {
			got := events[j]
			if got.Event != event || got.Mode != mode || got.Generation != rec.Launch.Generation ||
				got.LaunchToken != rec.Launch.Token || got.Holder != rec.Launch.Holder || got.Run != run ||
				len(got.Entries) != 1 || got.Entries[0].On != event {
				t.Fatalf("holder fact = %+v, launch = %+v", got, rec.Launch)
			}
		}
		events = nil
		cfg.Triggers = entries
		f.exit(cfg.Name, 0)
		f.noteExit(cfg)
	}
}

func captureTrackedLaunchLifecycle(t *testing.T, f *identityFixture, cfg *agentbox.Config, events *[]controller.LifecycleFact) container.Run {
	t.Helper()
	saveSpaceForTest(t, cfg.Space, t.TempDir())
	bin := t.TempDir()
	t.Setenv("LIMA_HOME", t.TempDir())
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	run := container.Run{ID: firstID, StartedAt: "2026-12-10T00:00:00Z", PID: 41}
	script := fmt.Sprintf(`#!/bin/sh
case "$*" in
  *'nerdctl inspect'*)
    printf '%%s\n' '[{"Id":"%s","Name":"coder","State":{"Status":"running","Running":true,"Pid":%d,"StartedAt":"%s"}}]' ;;
  *) exit 42 ;;
esac
`, run.ID, run.PID, run.StartedAt)
	if err := os.WriteFile(filepath.Join(bin, "limactl"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	f.launchCtx = container.WithExpectedRuns(captureLifecycleForTest(t, events))
	container.ExpectedRunsFrom(f.launchCtx).Expect(cfg.Name, run)
	return run
}

func TestTrackedLaunchPublishesHolderWithoutForegroundReporter(t *testing.T) {
	for _, agent := range []string{"agy", "opencode"} {
		t.Run(agent, func(t *testing.T) {
			f := newIdentityFixture(t)
			cfg := claudeBox()
			cfg.Agent, cfg.ID = agent, agentbox.NewIdentity()
			cfg.Triggers = trigger.List{
				{Name: "holder", On: trigger.SessionStarted},
				{Name: "hook", On: trigger.AgentSessionStarted},
			}
			var events []controller.LifecycleFact
			run := captureTrackedLaunchLifecycle(t, f, cfg, &events)
			if _, err := f.launchOnce(cfg, sessionStartOptions{}); err != nil {
				t.Fatal(err)
			}
			if len(events) != 1 || events[0].Event != trigger.SessionStarted || events[0].Run != run {
				t.Fatalf("holder events without a foreground reporter: %+v", events)
			}
		})
	}
}

// Both explicit stop routes publish the observed transition when the
// selected task exits after the initial running read but before nerdctl acts.
func TestStopPublishesWhenTheSelectedRunExitsBeforeTheEngineActs(t *testing.T) {
	setupExistingStartFixture(t, "none")
	cfg, err := agentbox.Load("default", "coder")
	if err != nil {
		t.Fatal(err)
	}
	cfg.ID = agentbox.NewIdentity()
	cfg.Triggers = trigger.List{{Name: "fixture", On: trigger.BoxStopped,
		Run: trigger.Action{Command: []string{"box", "show", cfg.Name}}}}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	script := `#!/bin/sh
case "$*" in
  *'nerdctl stop'*) printf '%s\n' '` + firstID + `' ;;
  *) exit 42 ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "limactl"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	engine := container.NewWithOutput(cfg.Space, io.Discard, io.Discard)
	run := container.Run{ID: firstID, StartedAt: "2026-12-10T00:00:00Z", PID: 41}
	for _, beside := range []bool{false, true} {
		var events []controller.LifecycleFact
		ctx := captureLifecycleForTest(t, &events)
		reads := 0
		read := func(context.Context) (boxTarget, error) {
			reads++
			if reads == 1 {
				return boxTarget{ID: run.ID, Present: true, Running: true, Run: run}, nil
			}
			return boxTarget{ID: run.ID, Present: true, RunStopped: true, Run: container.Run{ID: run.ID, StartedAt: run.StartedAt}}, nil
		}
		stop := func(ctx context.Context, id string) error { return engine.StopContainerID(ctx, id, false) }
		if beside {
			err = stopTargetBeside(ctx, cfg.Name, besideSteps{space: cfg.Space, read: read, stop: stop})
		} else {
			steps := (&fakeStop{}).steps()
			steps.space, steps.read = cfg.Space, read
			steps.stop = func(ctx context.Context, t boxTarget) error { return stop(ctx, t.ID) }
			err = runBoxStop(ctx, cfg.Name, steps)
		}
		if err != nil {
			t.Errorf("beside=%v ordinary stop result changed: %v", beside, err)
		}
		if len(events) != 1 || events[0].Event != controller.BoxStopped ||
			events[0].Run != run || events[0].DeclarationID != cfg.ID || events[0].State != "stopped" {
			t.Errorf("beside=%v stop request did not publish the exact observed run: %+v", beside, events)
		}
	}
}
