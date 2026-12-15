package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxendpoint"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/sandbox"
)

func TestSpaceUpgradeEnvRequiresConsentForRunningAndStopped(t *testing.T) {
	oldResolver, oldProbe := resolveStaleSessionsFn, agentbox.PrivilegedMainSession
	t.Cleanup(func() { resolveStaleSessionsFn, agentbox.PrivilegedMainSession = oldResolver, oldProbe })
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("LIMA_HOME", t.TempDir())
	saveSpaceForTest(t, "test", t.TempDir())
	bin := t.TempDir()
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	inspectPath := filepath.Join(bin, "inspect.json")
	t.Setenv("YOLOCTL_TEST_UPGRADE_INSPECT", inspectPath)
	script := `#!/bin/sh
case "$*" in
    *'nerdctl inspect '*) exec /bin/cat "$YOLOCTL_TEST_UPGRADE_INSPECT";;
    *) exit 91;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "limactl"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	probeErr := errors.New("main-session probe unavailable")
	agentbox.PrivilegedMainSession = func(context.Context, string) (bool, error) { return false, probeErr }
	running := upgradeTestBox("running", boxstate.RuntimeRunning, boxstate.SessionBuildOther)
	stopped := upgradeTestBox("stopped", boxstate.RuntimeStopped, "")
	argv := sandbox.PrivilegedEntrypointArgs("")
	var inspected []map[string]any
	for _, b := range []*boxstate.Box{&running, &stopped} {
		b.Config.Agent = "claude"
		b.Config.Privileged = true
		b.Drift = boxstate.DriftInSync
		state := map[string]any{"Status": "exited", "Running": false, "Pid": 0, "StartedAt": "2026-12-10T00:00:00Z"}
		if b.Runtime == boxstate.RuntimeRunning {
			state = map[string]any{"Status": "running", "Running": true, "Pid": 4242, "StartedAt": "2026-12-10T00:00:00Z"}
		}
		labels := map[string]string{
			agentbox.LabelKind: agentbox.KindAgentbox, agentbox.LabelAgentbox: b.Name, agentbox.LabelSpace: b.Space,
			agentbox.LabelRuntimeMode: string(agentbox.RuntimeModePrivileged), agentbox.LabelLauncher: boxendpoint.Launcher,
		}
		inspected = append(inspected, map[string]any{
			"Id": b.Container.ID, "Name": b.Name, "Path": argv[0], "Args": argv[1:], "State": state,
			"HostConfig": map[string]bool{"Privileged": true},
			"Config":     map[string]any{"Labels": labels},
			"Mounts":     []map[string]any{{"Source": boxendpoint.BinaryDir, "Destination": boxendpoint.BinaryDir, "RW": false}},
		})
	}
	raw, err := json.Marshal(inspected)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(inspectPath, raw, 0600); err != nil {
		t.Fatal(err)
	}
	client := container.New(running.Space)
	details, err := client.Inspect(t.Context(), running.Name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := agentbox.BoxLauncher(t.Context(), client, running.Name, details); !errors.Is(err, probeErr) {
		t.Fatalf("launcher error = %v, want failed privileged probe", err)
	}
	inventory := func(context.Context) ([]boxstate.Box, error) { return []boxstate.Box{running, stopped}, nil }
	resolveStaleSessionsFn = func(ctx context.Context, _ string, names []string, each func(context.Context, boxstate.Box)) ([]boxstate.Box, error) {
		var boxes []boxstate.Box
		for _, box := range []boxstate.Box{running, stopped} {
			if slices.Contains(names, box.Name) {
				boxes = append(boxes, box)
				if each != nil {
					each(ctx, box)
				}
			}
		}
		return boxes, nil
	}
	var prompts, logs bytes.Buffer
	t.Cleanup(bindCLITestLogger(t, &logs))
	var recreated []string
	ops := spaceUpgradeOps{
		sessionRestartOffer: sessionRestartOffer{
			interactive: true, errw: &prompts, inventory: inventory,
			drift: func(ctx context.Context, names []string) ([]boxDriftView, error) {
				return collectBoxDriftView(ctx, "test", names, true)
			},
			restart: func(context.Context, string, string, bool) error {
				t.Fatal("upgrade restarted an old allocation")
				return nil
			},
		},
		room: upgradeNoRoom,
		recreate: func(_ context.Context, row spaceUpgradeRow) error {
			if row.drift.Upgrade.Running != (row.box.Name == running.Name) || row.restore && row.box.Name == stopped.Name {
				t.Fatalf("wrong replacement intent: %+v", row)
			}
			recreated = append(recreated, row.box.Name)
			return nil
		},
	}
	const first = "Recreate running to migrate it? Otherwise it might not work. [y/N/all]: "
	const second = "Recreate stopped to migrate it? Otherwise it might not work. [y/N]: "
	for _, tc := range []struct {
		answer string
		want   []string
	}{
		{"n\nn\n", nil},
		{"y\nn\n", []string{"running"}},
		{"n\ny\n", []string{"stopped"}},
		{"all\n", []string{"running", "stopped"}},
	} {
		prompts.Reset()
		logs.Reset()
		recreated = nil
		ops.in = strings.NewReader(tc.answer)
		if err := runSpaceUpgrade(t.Context(), "test", ops); err != nil {
			t.Fatalf("upgrade: %v\nPrompts: %s\nLog: %s", err, &prompts, &logs)
		}
		if strings.Count(prompts.String(), first) != 1 ||
			strings.Contains(prompts.String(), second) != (tc.answer != "all\n") ||
			!strings.Contains(prompts.String(), "stopped —") {
			t.Fatalf("wrong prompts: %q, logs %q", prompts.String(), logs.String())
		}
		if !slices.Equal(recreated, tc.want) {
			t.Fatalf("answer %q recreated %v, want %v", tc.answer, recreated, tc.want)
		}
		if note := "Box " + stopped.Name + ":"; strings.Contains(logs.String(), note) || strings.Contains(prompts.String(), note) {
			t.Fatalf("stopped allocation got conversation advice: %s\n%s", &prompts, &logs)
		}
		if note := "Box " + running.Name + ":"; strings.Count(logs.String(), note) != 1 || !strings.Contains(prompts.String(), note) {
			t.Fatalf("running allocation should get conversation advice in its review: %s\n%s", &prompts, &logs)
		}
	}
}
