package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxendpoint"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/sandbox"
)

// restartBesideAStop is a privileged box as a restart finds it after a box
// stop beside it: the operation's first read (the pre-native classifier)
// sees it running, and every read after that sees the same container
// stopped. The operation's record starts empty. It returns the record's
// context, the stop steps the restart ran and the fixture's started marker.
func restartBesideAStop(t *testing.T) (context.Context, *[]string, string) {
	t.Helper()
	calls := setupExistingStartFixture(t, "none")
	legacyRuntimeFirst = actualLegacyRuntimeFirst // the real first read (restored by the fixture's cleanup)
	priorAssetCheck := agentbox.InspectEndpointBinaryFn
	agentbox.InspectEndpointBinaryFn = func(context.Context, *container.Client) (agentbox.EndpointBinary, error) {
		return agentbox.EndpointBinary{SHA256: strings.Repeat("a", 64)}, nil
	}
	t.Cleanup(func() { agentbox.InspectEndpointBinaryFn = priorAssetCheck })
	dir := filepath.Dir(calls)
	cfg, err := agentbox.Load("default", "coder")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Privileged = true
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	image, _, err := agentbox.ResolvedImage(cfg)
	if err != nil {
		t.Fatal(err)
	}
	runtime := privilegedTestRuntime(strings.Repeat("f", 64), boxendpoint.ProtocolVersion, boxendpoint.ProtocolVersion, true)
	command := sandbox.PrivilegedEntrypointArgs(cfg.Workdir.ContainerPath())
	fixtureResolver := newBoxStateResolver
	newBoxStateResolver = func() boxstate.Resolver {
		r := fixtureResolver()
		r.ResolvedImage = agentbox.ResolvedImage
		r.InspectActual = agentbox.LiveInspector{Client: container.New("default")}.Inspect
		return r
	}
	t.Cleanup(func() { newBoxStateResolver = fixtureResolver })
	for _, f := range []string{"same-running.json", "same.json"} {
		path := filepath.Join(dir, f)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var rows []map[string]any
		if err := json.Unmarshal(data, &rows); err != nil {
			t.Fatal(err)
		}
		row := rows[0]
		row["Config"].(map[string]any)["Image"] = image
		row["HostConfig"] = map[string]any{"Privileged": true}
		labels := row["Config"].(map[string]any)["Labels"].(map[string]any)
		for k, v := range runtime.Labels {
			labels[k] = v
		}
		row["Path"], row["Args"] = command[0], command[1:]
		mounts := row["Mounts"].([]any)
		for _, m := range runtime.Mounts {
			mounts = append(mounts, map[string]any{"Source": m.Source, "Destination": m.Destination, "RW": !m.ReadOnly})
		}
		row["Mounts"] = mounts
		row["State"].(map[string]any)["StartedAt"] = "2026-11-29T22:00:00.1Z"
		data, err = json.Marshal(rows)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	shim := filepath.Join(dir, "limactl")
	raw, err := os.ReadFile(shim)
	if err != nil {
		t.Fatal(err)
	}
	old := "*'nerdctl inspect'*)\n    state=''"
	first := "*'nerdctl inspect'*)\n    if [ ! -f \"$START_TEST_FIXTURE/seen-first\" ]; then\n      touch \"$START_TEST_FIXTURE/seen-first\"\n      cat \"$START_TEST_FIXTURE/same-running.json\"\n      exit 0\n    fi\n    state=''"
	if !strings.Contains(string(raw), old) {
		t.Fatal("fixture changed")
	}
	if err := os.WriteFile(shim, []byte(strings.Replace(string(raw), old, first, 1)), 0o700); err != nil {
		t.Fatal(err)
	}
	stops := recordStartFixtureStops(t)
	t.Cleanup(func() {
		if _, err := os.Stat(filepath.Join(dir, "seen-first")); err != nil {
			t.Error("the restart never made its first read", err)
		}
	})
	return container.WithExpectedRuns(t.Context()), stops, filepath.Join(dir, "started")
}

func assertNothingAfterTheStopBeside(t *testing.T, err error, stops *[]string, started string) {
	t.Helper()
	var stopped *container.StoppedDuringOperation
	if !errors.As(err, &stopped) || !strings.Contains(err.Error(), "before the restart's stop") {
		t.Fatalf("restart after a stop beside it: %v", err)
	}
	if _, statErr := os.Stat(started); statErr == nil {
		t.Fatal("the restart started the box a stop beside it had stopped")
	}
	if len(*stops) != 0 {
		t.Fatalf("the restart's own stop ran: %v", *stops)
	}
}

// lifecycle.md: an operation that finds its box's expected run gone performs
// no further effect on it. A box stop beside a box restart stops the run the
// restart's first read saw; the restart then ends before its own stop and
// start (archyAstra's r1 review fixture).
func TestRestartDoesNotStartARunStoppedBesideIt(t *testing.T) {
	ctx, stops, started := restartBesideAStop(t)
	cmd := newAgentboxRestartCmd()
	var output bytes.Buffer
	cmd.SetOut(&output)
	cmd.SetErr(&output)
	cmd.SetArgs([]string{"coder", "--space", "default", "--no-attach", "--no-autoupdate"})
	assertNothingAfterTheStopBeside(t, cmd.ExecuteContext(ctx), stops, started)
}

// The restart a new main session asks for takes the same path.
func TestMainSessionRestartDoesNotStartARunStoppedBesideIt(t *testing.T) {
	ctx, stops, started := restartBesideAStop(t)
	err := restartForMainSession(ctx, container.NewWithOutput("default", io.Discard, io.Discard), "default", "coder", io.Discard)
	assertNothingAfterTheStopBeside(t, err, stops, started)
}

// A policy restart (box apply, a start with policy drift) likewise ends
// before the session cleanup when its plan's run is gone: stopped beside it,
// replaced or started again.
func TestPolicyRestartDoesNotTouchARunGoneBesideIt(t *testing.T) {
	states := map[string]string{
		"stopped": `"Id":"` + expectedRunID + `","State":{"Status":"exited","Running":false,"Pid":0,"StartedAt":"2026-11-14T10:00:00.1Z"}`,
	}
	for label, state := range otherRuns {
		states[label] = state
	}
	for label, state := range states {
		ctx, c, _ := expectingRun(t, state)
		inner := &fakeManagedInner{}
		cleaned := false
		applier := managedApplier{inner: inner, client: c, cleanup: func(context.Context, *agentbox.Config) (bool, error) {
			cleaned = true
			return true, nil
		}}
		err := applier.Restart(ctx, &agentbox.Config{Name: "coder"}, []byte("policy"))
		if !stoppedDuring(err) || !strings.Contains(err.Error(), "before the policy restart") || cleaned || len(inner.calls) != 0 {
			t.Fatalf("%s: %v cleaned=%v inner=%v", label, err, cleaned, inner.calls)
		}
	}
}

func TestManagedRestartDoesNotPublishAfterAStopBeside(t *testing.T) {
	ctx, stops, started := restartBesideAStop(t)
	cmd := newAgentboxRestartCmd()
	cmd.SetContext(ctx)
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	published := false
	outcome, err := restartManaged(cmd, "default", "coder", restartOptions{
		noAttach: true, noAutoupdate: true,
		between: func(context.Context) error {
			published = true
			return nil
		},
	})
	assertNothingAfterTheStopBeside(t, err, stops, started)
	if published || outcome != (restartOutcome{}) {
		t.Fatalf("role publication followed a winning stop: published=%v outcome=%+v", published, outcome)
	}
}

func TestManagedRestartStopsBeforePublication(t *testing.T) {
	calls := setupExistingStartFixture(t, "none")
	oldStop := lifecycleTryNativeStop
	t.Cleanup(func() { lifecycleTryNativeStop = oldStop })
	stopped := false
	lifecycleTryNativeStop = func(context.Context, *container.Client, string, bool) (bool, *agentbox.NativeRetirement, error) {
		stopped = true
		return true, nil, nil
	}
	cause := errors.New("publish role failed")
	cmd := newAgentboxRestartCmd()
	cmd.SetContext(t.Context())
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	outcome, err := restartManaged(cmd, "default", "coder", restartOptions{
		noAttach: true, noAutoupdate: true,
		between: func(context.Context) error {
			if !stopped {
				t.Fatal("publication preceded the stop")
			}
			return cause
		},
	})
	if !errors.Is(err, cause) || !outcome.stopped || outcome.published || outcome.started {
		t.Fatalf("outcome after publication error: %+v, %v", outcome, err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(calls), "started")); err == nil {
		t.Fatal("the box restarted despite the publication failure")
	}
}
