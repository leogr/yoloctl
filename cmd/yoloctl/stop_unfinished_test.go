package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/pkg/prettylog"
)

const unfinishedStop = "the container has not ended two minutes after kill -9; stopping the space ends it"

// lostStop is an unfinished stop as the native route returns it.
func lostStop() error {
	return &agentbox.NativeEffectsUncertain{Cause: fmt.Errorf("native container stop was not acknowledged; do not retry automatically: %w", &container.StopUnfinished{})}
}

// The engine can report such a container as not running. It has not ended all
// the same, so box stop never calls it stopped.
func TestBoxStopSaysThatTheContainerHasNotEnded(t *testing.T) {
	for _, running := range []bool{true, false} {
		f := &fakeStop{present: true, running: true, after: running, native: true, fail: map[string]error{"stop": lostStop()}}
		err := runBoxStop(t.Context(), "coder", f.steps())
		if want := "stop failed: box coder is still running\n  container stop: " + unfinishedStop; err == nil || err.Error() != want {
			t.Errorf("read as running=%v: box stop = %v, want %s", running, err, want)
		}
		beside := &fakeBox{reads: []boxRead{{besideT, true}, {besideT, running}}, stopErr: &container.StopUnfinished{}}
		err = stopTargetBeside(t.Context(), "coder", beside.steps())
		if want := "stop failed: box coder is still running (container aaaaaaaaaaaa)\n  container stop of aaaaaaaaaaaa: " + unfinishedStop; err == nil || err.Error() != want {
			t.Errorf("read as running=%v: box stop beside an operation = %v, want %s", running, err, want)
		}
	}
}

// No proof of the run's end leaves such a stop, not even from a read that
// names the same run as ended.
func TestUnfinishedStopProvesNoEnd(t *testing.T) {
	run := container.Run{ID: besideT, StartedAt: "2026-12-24T10:00:00Z", PID: 42}
	before := boxTarget{ID: besideT, Present: true, Running: true, Run: run}
	after := boxTarget{ID: besideT, Present: true, RunStopped: true, Run: run}
	reads := []boxTarget{before, after}
	steps := (&fakeStop{fail: map[string]error{"stop": lostStop()}}).steps()
	steps.read = func(context.Context) (boxTarget, error) {
		read := reads[0]
		reads = reads[1:]
		return read, nil
	}
	result, err := stopAgentboxForResult(t.Context(), steps, false)
	if err != nil || !result.Running || result.BoundResolved || result.SameContainerInactive || result.EndingRun.ID != "" {
		t.Fatalf("%+v %v", result, err)
	}
}

// One box that cannot be ended is named, and the space stop's helper still
// stops the others and returns. The VM then goes off
// (TestSpaceStopBesideALongOperation, "a box stop fails").
func TestSpaceStopNamesTheBoxThatHasNotEnded(t *testing.T) {
	recordStartFixtureStops(t)
	old := lifecycleTryNativeStop
	t.Cleanup(func() { lifecycleTryNativeStop = old })
	var mu sync.Mutex
	var stopped []string
	lifecycleTryNativeStop = func(_ context.Context, _ *container.Client, name string, _ bool) (bool, *agentbox.NativeRetirement, error) {
		if name == "stuck" {
			return true, nil, lostStop()
		}
		mu.Lock()
		defer mu.Unlock()
		stopped = append(stopped, name)
		return true, nil, nil
	}
	var boxes []boxstate.Box
	for _, name := range []string{"stuck", "a", "b"} {
		boxes = append(boxes, boxstate.Box{Name: name, Container: &container.Container{Status: "Up 1 minute"}})
	}
	var shown bytes.Buffer
	steps := prettylog.New(&shown, prettylog.Options{Format: prettylog.FormatPlain, Verbosity: prettylog.Normal})
	err := stopSpaceBoxes(t.Context(), "work", boxes, io.Discard, steps)
	if want := "stop box stuck: " + unfinishedStop; err == nil || err.Error() != want {
		t.Fatalf("space stop = %v, want %s", err, want)
	}
	if slices.Sort(stopped); !slices.Equal(stopped, []string{"a", "b"}) {
		t.Fatalf("stopped = %v", stopped)
	}
	if !strings.Contains(shown.String(), unfinishedStop) {
		t.Fatalf("the box's step does not say it:\n%s", shown.String())
	}
	t.Log(shown.String())
}
