package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/container"
)

// restartBesideAStop is the start fixture's box as a restart finds it after
// a box stop beside it: the restart's own read recorded the running run, and
// every read since shows the container exited. It returns the operation's
// context, the fixture's calls log and its started marker.
func restartBesideAStop(t *testing.T) (context.Context, *[]string, string) {
	t.Helper()
	callsPath := setupExistingStartFixture(t, "none")
	stops := recordStartFixtureStops(t)
	ctx := container.WithExpectedRuns(t.Context())
	// The run the restart's preflight read while the box was running: the
	// fixture's container ID with its run's PID and start time.
	container.ExpectedRunsFrom(ctx).Expect("coder", container.Run{ID: strings.Repeat("f", 64), StartedAt: "2026-11-29T22:00:00.1Z", PID: 4242})
	return ctx, stops, filepath.Join(filepath.Dir(callsPath), "started")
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
// restart read; the restart then ends before its own stop and start.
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
