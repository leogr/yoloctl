package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/container"
)

// box restart's start acts only on the run its completed stop retired. The
// stop here changes what the box's name selects; the start's first lookup
// then refuses before any effect: no preparation, no forward or runtime
// change, no start. Without a completed retirement the restart starts what it
// finds, as before. The comparison itself is CheckRestartTarget's, tested in
// internal/agentbox; this test substitutes it to prove where the command
// makes it and that nothing follows a refusal.
func TestRestartStartRefusesAnotherRunBeforeAnyEffect(t *testing.T) {
	original, replacement := strings.Repeat("f", 64), strings.Repeat("c", 64)
	for _, tc := range []struct {
		name    string
		after   string // what the name selects after the stop
		retired bool   // the stop completed a native retirement
		seen    string // what the start's first lookup read
		refused string
	}{
		{name: "the retired run", after: "same", retired: true, seen: original + " stopped"},
		{name: "replaced, stopped", after: "stopped replacement", retired: true, seen: replacement + " stopped", refused: changedTarget},
		{name: "replaced, running", after: "running replacement", retired: true, seen: replacement + " running", refused: changedTarget},
		{name: "removed", after: "removed", retired: true, seen: "none stopped", refused: changedTarget},
		{name: "no completed retirement", after: "stopped replacement"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := setupExistingStartFixture(t, "none")
			dir := filepath.Dir(calls)
			// The command fixture omits HostConfig; the ordinary runtime has it.
			for _, file := range []string{"same.json", "same-running.json"} {
				editInspectFixture(t, filepath.Join(dir, file), func(entry map[string]any) {
					entry["HostConfig"] = map[string]any{"Privileged": false}
				})
			}
			restore := prepareNativeExistingStart
			prepares := 0
			prepareNativeExistingStart = func(ctx context.Context, c *container.Client, cfg *agentbox.Config, observed bool) (nativePreparedStart, bool, error) {
				prepares++
				return restore(ctx, c, cfg, observed)
			}
			oldStop, oldPresent, oldCheck := lifecycleTryNativeStop, restartRetirementPresent, restartTargetCheck
			t.Cleanup(func() {
				prepareNativeExistingStart = restore
				lifecycleTryNativeStop, restartRetirementPresent, restartTargetCheck = oldStop, oldPresent, oldCheck
			})
			// The restart's preflight prepares once before its stop; count the start's.
			stopped, callsAtStop, preparesAtStop := false, 0, 0
			lifecycleTryNativeStop = func(_ context.Context, _ *container.Client, name string, _ bool) (bool, *agentbox.NativeRetirement, error) {
				stopped, preparesAtStop = true, prepares
				switch tc.after {
				case "stopped replacement", "running replacement":
					for _, file := range []string{"same.json", "same-running.json"} {
						editInspectFixture(t, filepath.Join(dir, file), func(entry map[string]any) { entry["Id"] = replacement })
					}
					if tc.after == "running replacement" {
						copyFixture(t, filepath.Join(dir, "same-running.json"), filepath.Join(dir, "same.json"))
						withCompletionResolver(t, []container.Container{{Name: name, Status: "Up 1 minute"}})
					}
				case "removed":
					withCompletionResolver(t, nil)
				}
				raw, _ := os.ReadFile(calls)
				callsAtStop = len(raw)
				return true, nil, nil
			}
			restartRetirementPresent = func(context.Context) bool { return tc.retired }
			seen := ""
			restartTargetCheck = func(_ context.Context, space, name string, d *container.Details, running bool) error {
				id, state := "none", "stopped"
				if d != nil {
					id = d.ID
				}
				if running || d != nil && d.Running {
					state = "running"
				}
				seen = id + " " + state
				if id != original || state == "running" {
					return agentbox.RestartTargetChanged(space, name)
				}
				return nil
			}

			cmd := newAgentboxRestartCmd()
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(&out)
			cmd.SetArgs([]string{"coder", "--space", "default", "--no-attach", "--no-autoupdate"})
			err := cmd.Execute()
			_, startErr := os.Stat(filepath.Join(dir, "started"))
			prepares -= preparesAtStop
			if !stopped || seen != tc.seen {
				t.Fatalf("stopped %t, the start's first lookup read %q, want %q (err %v)", stopped, seen, tc.seen, err)
			}
			if tc.refused == "" {
				if err != nil || startErr != nil || prepares != 1 {
					t.Fatalf("err %v, started %t, prepares %d; want the start as before", err, startErr == nil, prepares)
				}
				return
			}
			raw, _ := os.ReadFile(calls)
			var effects []string
			for _, line := range strings.Split(strings.TrimSpace(string(raw[callsAtStop:])), "\n") {
				if line != "" && !strings.Contains(line, "nerdctl inspect") && !strings.Contains(line, "nerdctl ps") {
					effects = append(effects, line)
				}
			}
			if err == nil || !strings.Contains(err.Error(), tc.refused) || startErr == nil || prepares != 0 || len(effects) != 0 {
				t.Fatalf("err %v, started %t, prepares %d, calls after the stop %q; want %q before any effect",
					err, startErr == nil, prepares, effects, tc.refused)
			}
			var user userError
			if !errors.As(err, &user) {
				t.Fatalf("the refusal is not the person's: %T", err)
			}
		})
	}
}

const changedTarget = "box coder changed (its container was replaced or launched again) after this restart stopped it, so the restart changed nothing more; " +
	"to start it as it is now: yoloctl box start coder --space default"

func editInspectFixture(t *testing.T, file string, edit func(map[string]any)) {
	t.Helper()
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var entries []map[string]any
	if err := json.Unmarshal(raw, &entries); err != nil {
		t.Fatal(err)
	}
	edit(entries[0])
	if raw, err = json.Marshal(entries); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func copyFixture(t *testing.T, from, to string) {
	t.Helper()
	raw, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(to, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

// The restart starts a box whose container is gone. A stop that failed with
// "not found" proves nothing: the box may still run, so the restart ends with
// that error instead of saying that there was nothing to stop.
func TestRestartNeedsProofThatTheContainerIsGone(t *testing.T) {
	const notice = "has no running container to stop"
	for _, tc := range []struct {
		name, stderr string
		starts       bool
	}{
		{"lookup fails", "snapshot not found", false},
		{"gone", "1 errors: [no such object coder]", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := setupExistingStartFixture(t, "none")
			dir := filepath.Dir(calls)
			for _, file := range []string{"same.json", "same-running.json"} {
				editInspectFixture(t, filepath.Join(dir, file), func(entry map[string]any) {
					entry["HostConfig"] = map[string]any{"Privileged": false}
				})
			}
			exit := exec.Command("sh", "-c", "exit 1").Run()
			failure := fmt.Errorf("inspect coder: %w (%s)", exit, tc.stderr)
			old := lifecycleTryNativeStop
			t.Cleanup(func() { lifecycleTryNativeStop = old })
			lifecycleTryNativeStop = func(context.Context, *container.Client, string, bool) (bool, *agentbox.NativeRetirement, error) {
				return false, nil, failure
			}
			var out bytes.Buffer
			defer bindCLITestLogger(t, &out)()
			cmd := newAgentboxRestartCmd()
			cmd.SetOut(&out)
			cmd.SetErr(&out)
			cmd.SetArgs([]string{"coder", "--space", "default", "--no-attach", "--no-autoupdate"})
			err := cmd.Execute()
			_, startErr := os.Stat(filepath.Join(dir, "started"))
			if tc.starts {
				if err != nil || startErr != nil || !strings.Contains(out.String(), notice) {
					t.Fatalf("err %v, started %t\n%s", err, startErr == nil, out.String())
				}
				return
			}
			if !errors.Is(err, failure) || startErr == nil || strings.Contains(out.String(), notice) {
				t.Fatalf("err %v, started %t\n%s", err, startErr == nil, out.String())
			}
		})
	}
}
