package main

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxendpoint"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/sandbox"
)

func TestBughuntLC2AutoRestartSaysRestartedBeforeItIsRefused(t *testing.T) {
	args := sandbox.PrivilegedEntrypointArgs("/workdir")
	raw, err := json.Marshal(map[string]any{
		"Id": expectedRunID, "Path": args[0], "Args": args[1:],
		"State":      map[string]any{"Status": "running", "Running": true, "Pid": 42, "StartedAt": "2026-11-14T10:00:00.1Z"},
		"Config":     map[string]any{"Labels": map[string]string{agentbox.LabelRuntimeMode: "privileged", agentbox.LabelLauncher: boxendpoint.Launcher}},
		"HostConfig": map[string]any{"Privileged": true},
		"Mounts":     []map[string]any{{"Type": "bind", "Source": boxendpoint.BinaryDir, "Destination": boxendpoint.BinaryDir, "RW": false}},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, c, calls := expectingRun(t, strings.TrimSuffix(strings.TrimPrefix(string(raw), "{"), "}"))
	cfg := savedNoneBox(t, "coder")
	cfg.Privileged = true
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	// The same declared box on an image from before the update.
	actual, err := agentbox.ExpectedActual(cfg)
	if err != nil {
		t.Fatal(err)
	}
	actual.Image = "yoloctl/agentbox-composed:old"
	fakeDriftResolver(t, cfg, "Up 1 minute", "", "")
	resolver := newBoxStateResolver
	newBoxStateResolver = func() boxstate.Resolver {
		r := resolver()
		r.InspectActual = func(context.Context, *agentbox.Config) (agentbox.ActualState, error) { return actual, nil }
		r.ComposePolicy, r.ResolvedImage = agentbox.ComposePolicy, agentbox.ResolvedImage
		return r
	}
	previousLauncher, previousCount := boxLauncherFn, otherContainerProcessesFn
	t.Cleanup(func() { boxLauncherFn, otherContainerProcessesFn = previousLauncher, previousCount })
	boxLauncherFn = func(context.Context, *container.Client, string, *container.Details) (agentbox.LauncherSupport, error) {
		return agentbox.LauncherSupport{NeedsRestart: true, Privileged: true}, nil
	}
	otherContainerProcessesFn = func(int) (int, error) { return 0, nil }
	var out strings.Builder
	t.Cleanup(bindCLITestLogger(t, &out))
	_, err = restartPrivilegedForMainSession(held(t.Context()), c, "work", "coder", io.Discard)
	if err == nil || !strings.Contains(err.Error(), "requires recreation") {
		t.Fatalf("fixture: the restart was not refused for its drift: %v", err)
	}
	if strings.Contains(calls(), "nerdctl stop") || strings.Contains(calls(), "nerdctl start") {
		t.Fatalf("fixture: the refused restart had effects:\n%s", calls())
	}
	if strings.Contains(out.String(), "was restarted") {
		t.Fatalf("nothing was restarted, but the person reads %q before the refusal %q", strings.TrimSpace(out.String()), err)
	}

	// A success still reports the restart, after the restart function returns.
	previousRestart := restartForMainSessionFn
	t.Cleanup(func() { restartForMainSessionFn = previousRestart })
	out.Reset()
	restartForMainSessionFn = func(context.Context, *container.Client, string, string, io.Writer) error {
		if strings.Contains(out.String(), "was restarted") {
			t.Fatal("success announced before restart returned")
		}
		return nil
	}
	restarted, err := restartPrivilegedForMainSession(held(t.Context()), c, "work", "coder", io.Discard)
	if err != nil || !restarted || !strings.Contains(out.String(), "was restarted") {
		t.Fatalf("successful restart: %v %v %q", restarted, err, out.String())
	}
}
