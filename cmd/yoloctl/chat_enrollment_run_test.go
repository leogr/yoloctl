package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
)

func TestChatEnrollmentMatchesListedContainerBeforeStop(t *testing.T) {
	cfg := &agentbox.Config{Space: "work", Name: "writer"}
	saveSpaceForTest(t, cfg.Space, t.TempDir())
	id := strings.Repeat("a", 64)
	run := container.Run{ID: id, StartedAt: "run-one", PID: 42}
	bin := t.TempDir()
	t.Setenv("LIMA_HOME", t.TempDir())
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	script := fmt.Sprintf(`#!/bin/sh
case "$*" in
  *'nerdctl inspect'*)
    printf '%%s\n' '[{"Id":"%s","Name":"writer","State":{"Status":"running","Running":true,"Pid":42,"StartedAt":"run-one"}}]' ;;
  *) exit 42 ;;
esac
`, id)
	if err := os.WriteFile(filepath.Join(bin, "limactl"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name      string
		container *container.Container
		admit     bool
	}{
		{"matching engine abbreviation", &container.Container{ID: id[:12]}, true},
		{"matching full identity", &container.Container{ID: id}, true},
		{"different engine abbreviation", &container.Container{ID: strings.Repeat("b", 12)}, false},
		{"different full identity with same prefix", &container.Container{ID: id[:12] + strings.Repeat("b", 52)}, false},
		{"truncated inventory identity", &container.Container{ID: id[:11]}, false},
		{"empty inventory identity", &container.Container{}, false},
		{"missing inventory row", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			oldStop := lifecycleTryNativeStop
			t.Cleanup(func() { lifecycleTryNativeStop = oldStop })
			stop := errors.New("stop fixture reached")
			admitted := false
			lifecycleTryNativeStop = func(ctx context.Context, _ *container.Client, name string, stopContainer bool) (bool, *agentbox.NativeRetirement, error) {
				admitted = true
				expected := container.ExpectedRunsFrom(ctx)
				details := &container.Details{ID: run.ID, StartedAt: run.StartedAt, PID: run.PID, Running: true}
				if name != cfg.Name || !stopContainer || !expected.Has(name) || expected.Check(name, details, "fixture stop") != nil {
					t.Fatalf("stop did not retain the full inspected run: %+v", details)
				}
				details.StartedAt = "replacement-run"
				if expected.Check(name, details, "fixture stop") == nil {
					t.Fatal("stop accepted a later run of the same container")
				}
				return true, nil, stop
			}
			boxes := []boxstate.Box{{Name: cfg.Name, Runtime: boxstate.RuntimeRunning, Container: tc.container}}
			ctx := container.WithExpectedRuns(t.Context())
			err := stopChatEnrollmentRun(ctx, cfg.Space, cfg, boxes, io.Discard)
			if tc.admit {
				if !admitted || !errors.Is(err, stop) {
					t.Fatalf("matching inventory refused before the stop: %v", err)
				}
			} else if admitted || err == nil || !strings.Contains(err.Error(), "box runtime changed before chat enrollment") {
				t.Fatalf("changed or incomplete inventory reached the stop: admitted=%v error=%v", admitted, err)
			}
		})
	}
}

func TestEnrollmentFollowupBindsExactRunningContainer(t *testing.T) {
	saveSpaceForTest(t, "work", t.TempDir())
	bin := t.TempDir()
	t.Setenv("LIMA_HOME", t.TempDir())
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := os.WriteFile(filepath.Join(bin, "limactl"), []byte(`#!/bin/sh
case "$*" in
  *'nerdctl inspect'*) printf '%s\n' "$ENROLLMENT_FIXTURE_INSPECT" ;;
  *) exit 91 ;;
esac
`), 0700); err != nil {
		t.Fatal(err)
	}
	target := chatEnrollmentSessionTarget{Box: "writer", Run: container.Run{ID: strings.Repeat("a", 64), StartedAt: "run-one", PID: 42}}
	for _, tt := range []struct {
		name, box, started string
		pid                int
		running            bool
		allowed            bool
	}{
		{"original", "writer", "run-one", 42, true, true},
		{"same ID started again", "writer", "run-two", 42, true, false},
		{"different PID", "writer", "run-one", 43, true, false},
		{"renamed container", "another", "run-one", 42, true, false},
		{"stopped", "writer", "run-one", 42, false, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("ENROLLMENT_FIXTURE_INSPECT", fmt.Sprintf(`[{"Id":"%s","Name":"%s","State":{"Running":%t,"Pid":%d,"StartedAt":"%s"}}]`, target.Run.ID, tt.box, tt.running, tt.pid, tt.started))
			ctx := withEnrollmentRun(t.Context(), target)
			_, err := inspectSessionRun(ctx, container.New("work"), target.Box, "the enrollment session start")
			var stopped *container.StoppedDuringOperation
			if (err == nil) != tt.allowed || err != nil && !errors.As(err, &stopped) {
				t.Fatalf("bound follow-up = %v, allowed %t", err, tt.allowed)
			}
			if err := container.ExpectedRunsFrom(ctx).StartAllowed(target.Box, "the enrollment session"); err == nil {
				t.Fatal("the bound follow-up could restart the container")
			}
		})
	}
}

func TestChatEnrollmentMatchesListedContainerBeforeStopThroughLifecycle(t *testing.T) {
	cfg := &agentbox.Config{Space: "work", Name: "writer"}
	saveSpaceForTest(t, cfg.Space, t.TempDir())
	id := strings.Repeat("a", 64)
	boxes := []boxstate.Box{{
		Name: cfg.Name, Runtime: boxstate.RuntimeRunning, Container: &container.Container{ID: id[:12]},
	}}
	t.Setenv("LIMA_HOME", t.TempDir())
	oldHolder, oldForward := lifecycleStopHolderUnit, lifecycleUnforwardAgentbox
	oldSession, oldReap := lifecycleCleanupStoppedSessionState, lifecycleReapOrphanedNetns
	t.Cleanup(func() {
		lifecycleStopHolderUnit, lifecycleUnforwardAgentbox = oldHolder, oldForward
		lifecycleCleanupStoppedSessionState, lifecycleReapOrphanedNetns = oldSession, oldReap
	})
	lifecycleUnforwardAgentbox = func(context.Context, *container.Client, string) error { return nil }
	lifecycleCleanupStoppedSessionState = func(context.Context, *container.Client, string) error { return nil }
	lifecycleReapOrphanedNetns = func(context.Context, string, io.Writer) error { return nil }

	for _, tc := range []struct {
		name       string
		driftAt    int
		running    bool
		startedAt  string
		markedMain bool
	}{
		{name: "same run remains live"},
		{name: "privileged marked main would exit on holder close", markedMain: true},
		{name: "run ended before cleanup", driftAt: 2, startedAt: "run-one"},
		{name: "same ID started again before cleanup", driftAt: 2, running: true, startedAt: "run-two"},
		{name: "run ended before engine dispatch", driftAt: 3, startedAt: "run-one"},
		{name: "same ID started again before engine dispatch", driftAt: 3, running: true, startedAt: "run-two"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin := t.TempDir()
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("TEST_INSPECTS", filepath.Join(bin, "inspects"))
			t.Setenv("TEST_ENGINE_STOP", filepath.Join(bin, "stop"))
			t.Setenv("TEST_MARKED_MAIN_EXITED", filepath.Join(bin, "main-exited"))
			script := fmt.Sprintf(`#!/bin/sh
case "$*" in
  *'nerdctl inspect'*)
    count=0
    if test -f "$TEST_INSPECTS"; then count=$(wc -l < "$TEST_INSPECTS"); fi
    for target do :; done
    printf '%%s\n' "$target" >> "$TEST_INSPECTS"
    running=true
    started=run-one
    if test %d -ne 0 && test "$((count + 1))" -ge %d; then
      running=%t
      started='%s'
    fi
    if test -f "$TEST_MARKED_MAIN_EXITED"; then running=false; fi
    printf '[{"Id":"%s","Name":"writer","State":{"Running":%%s,"Pid":42,"StartedAt":"%%s"},"HostConfig":{"Privileged":%t}}]\n' "$running" "$started" ;;
  *'nerdctl stop'*)
    for target do :; done
    if test -f "$TEST_MARKED_MAIN_EXITED"; then exit 43; fi
    printf '%%s\n' "$target" > "$TEST_ENGINE_STOP" ;;
  *) exit 42 ;;
esac
`, tc.driftAt, tc.driftAt, tc.running, tc.startedAt, id, tc.markedMain)
			if err := os.WriteFile(filepath.Join(bin, "limactl"), []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
			holderStopped := false
			lifecycleStopHolderUnit = func(context.Context, *container.Client, string) error {
				holderStopped = true
				if tc.markedMain {
					return os.WriteFile(filepath.Join(bin, "main-exited"), nil, 0o600)
				}
				return nil
			}

			ctx := container.WithExpectedRuns(t.Context())
			target := *cfg
			target.Privileged = tc.markedMain
			err := stopChatEnrollmentRun(ctx, target.Space, &target, boxes, io.Discard)
			stopped, stopErr := os.ReadFile(filepath.Join(bin, "stop"))
			if tc.driftAt == 0 {
				inspected, readErr := os.ReadFile(filepath.Join(bin, "inspects"))
				if err != nil || stopErr != nil || string(stopped) != id+"\n" || !holderStopped || readErr != nil {
					t.Fatalf("same run: holder=%v stop=%q/%v inspect=%q/%v enrollment error=%v", holderStopped, stopped, stopErr, inspected, readErr, err)
				}
				if got := strings.Fields(string(inspected)); len(got) < 3 || got[len(got)-1] != id || got[len(got)-2] != id {
					t.Fatalf("runtime stop did not keep the full selector: %q", inspected)
				}
				return
			}
			var changed *container.StoppedDuringOperation
			if !errors.As(err, &changed) || !errors.Is(stopErr, os.ErrNotExist) || holderStopped {
				t.Fatalf("changed run: holder=%v engine stop=%q/%v enrollment error=%v", holderStopped, stopped, stopErr, err)
			}
		})
	}
}
