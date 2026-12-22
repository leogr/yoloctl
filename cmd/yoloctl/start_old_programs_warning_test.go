package main

import (
	"context"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/spf13/cobra"
)

// A box stopped during a space upgrade keeps the box programs of the previous
// build. Its later start says once that it needs recreation, as it does for an
// older launcher.
func TestStartWarnsAboutOlderBoxPrograms(t *testing.T) {
	for _, tc := range []struct {
		name     string
		launcher agentbox.LauncherSupport
		programs bool
		want     int
	}{
		{"older launcher", agentbox.LauncherSupport{NeedsRecreate: true}, false, 1},
		{"older box programs", agentbox.LauncherSupport{}, true, 1},
		{"current", agentbox.LauncherSupport{}, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupExistingStartFixture(t, "none")
			recordStartFixtureStops(t)
			swapBinarySeams(t, false, false, func(context.Context, *container.Client) error { return nil })
			launcher, older, active := boxLauncherFn, olderProgramSetFn, startModeWarningsActive
			t.Cleanup(func() { boxLauncherFn, olderProgramSetFn, startModeWarningsActive = launcher, older, active })
			startModeWarningsActive = func() bool { return true }
			boxLauncherFn = func(context.Context, *container.Client, string, *container.Details) (agentbox.LauncherSupport, error) {
				return tc.launcher, nil
			}
			olderProgramSetFn = func(*container.Details) bool { return tc.programs }
			root := &cobra.Command{Use: "yoloctl", SilenceUsage: true, SilenceErrors: true}
			box := &cobra.Command{Use: "box"}
			box.AddCommand(newAgentboxStartCmd())
			root.AddCommand(box)
			registerStartModeWarnings(root)
			out := runStartCommand(t, root, []string{"box", "start", "coder", "--space", "default", "--no-autoupdate", "--no-attach"})
			if out.err != nil {
				t.Fatalf("start: %v\n%s", out.err, out.output)
			}
			if got := strings.Count(out.output, "recreate it (yoloctl box recreate coder --space default)"); got != tc.want {
				t.Errorf("%d recreation warnings, want %d:\n%s", got, tc.want, out.output)
			}
		})
	}
}

// Older box programs need a recreation even when an older endpoint alone would
// need only a restart. The choice of the warning does not change how the
// session starts.
func TestSessionStartWarnsRecreateBeforeRestart(t *testing.T) {
	launcher, older := boxLauncherFn, olderProgramSetFn
	t.Cleanup(func() { boxLauncherFn, olderProgramSetFn = launcher, older })
	const recreate, restart = "recreate it (yoloctl box recreate coder --space work)", "restart it (yoloctl box restart coder --space work)"
	for _, tc := range []struct {
		name     string
		support  agentbox.LauncherSupport
		programs bool
		mode     sessionStartMode
		want     string
	}{
		{"older endpoint and programs", agentbox.LauncherSupport{NeedsRestart: true, Privileged: true}, true, startExec, recreate},
		{"older endpoint", agentbox.LauncherSupport{NeedsRestart: true, Privileged: true}, false, startExec, restart},
		{"older programs, privileged", agentbox.LauncherSupport{Privileged: true}, true, startMarked, recreate},
		{"older programs, confined", agentbox.LauncherSupport{}, true, startMain, recreate},
		{"older runtime", agentbox.LauncherSupport{RuntimeNeedsRecreate: true}, false, startMain, recreate},
		{"current", agentbox.LauncherSupport{}, false, startMain, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, c, _ := expectingRun(t, `"Id":"`+expectedRunID+`","State":{"Status":"running","Running":true,"Pid":42,"StartedAt":"2026-11-14T10:00:00.1Z"}`)
			var out strings.Builder
			t.Cleanup(bindCLITestLogger(t, &out))
			boxLauncherFn = func(context.Context, *container.Client, string, *container.Details) (agentbox.LauncherSupport, error) {
				return tc.support, nil
			}
			olderProgramSetFn = func(*container.Details) bool { return tc.programs }
			run, err := sessionStartModeOf(ctx, c, "coder")
			if err != nil || run.mode != tc.mode {
				t.Fatalf("mode %v, want %v, error %v", run.mode, tc.mode, err)
			}
			for _, words := range []string{recreate, restart} {
				want := 0
				if words == tc.want {
					want = 1
				}
				if got := strings.Count(out.String(), words); got != want {
					t.Errorf("%q shown %d times, want %d:\n%s", words, got, want, out.String())
				}
			}
		})
	}
}
