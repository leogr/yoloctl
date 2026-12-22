//go:build linux

package agentbox

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/openshell"
)

func TestRemovalAdmissionRefusalNamesOnlyWhatItLeftAlone(t *testing.T) {
	member := errors.New(`box web: runtime folder entry "generations/g1/x" is not an entry yoloctl writes. The entry was left in place; yoloctl has no automatic action for this yet`)
	err := describeRemovalAdmission("web", member)
	if !errors.Is(err, member) || !strings.HasSuffix(err.Error(), "Box web was not removed; its container, session and port forwards were not touched") {
		t.Fatalf("admission refusal text: %v", err)
	}
	if strings.Contains(err.Error(), "Nothing was changed") {
		t.Fatal("admission refusal claims more than it can know")
	}
	bound := &openshell.RemovalInventoryBound{}
	err = describeRemovalAdmission("web", errors.Join(errors.New("prepare removal"), bound))
	if !strings.HasSuffix(err.Error(), "This version of yoloctl has no command that removes it") {
		t.Fatalf("a stable size refusal does not say that no command removes the box: %v", err)
	}
}

func TestRemovalFailureNamesTheObservedStage(t *testing.T) {
	cid := strings.Repeat("c", 64)
	failure := errors.New("native removal leftover check")
	for _, tc := range []struct {
		name    string
		details *container.Details
		err     error
		suffix  string
		same    bool
	}{
		{name: "running after the withdrawals", details: &container.Details{ID: cid, Running: true},
			suffix: "Box web is still running, without its session or port forwards; the session that was running is gone. yoloctl box restart web --space work restarts it"},
		// Also the engine stop that succeeded before a failed inactivity
		// read: the exact container is observed stopped.
		{name: "stopped", details: &container.Details{ID: cid, Status: "exited", InactiveTaskFieldsObserved: true},
			suffix: "Box web is stopped and was not removed. yoloctl box start web --space work starts it again"},
		{name: "state unavailable", err: errors.New("engine unavailable"),
			suffix: "Box web may be stopped or running; its state could not be read (engine unavailable). yoloctl box show web --space work shows it; if it is stopped, yoloctl box start web --space work starts it again; if it is running, yoloctl box restart web --space work restarts it"},
		// Running=false from a decoder that saw no task state is not a stop.
		{name: "incomplete state", details: &container.Details{ID: cid},
			suffix: "Box web may be stopped or running; its state could not be confirmed. yoloctl box show web --space work shows it; if it is stopped, yoloctl box start web --space work starts it again; if it is running, yoloctl box restart web --space work restarts it"},
		// An ambiguous task state is not proof the container runs.
		{name: "ambiguous running", details: &container.Details{ID: cid, Running: true, AmbiguousTaskStateObserved: true},
			suffix: "Box web may be stopped or running; its state could not be confirmed. yoloctl box show web --space work shows it; if it is stopped, yoloctl box start web --space work starts it again; if it is running, yoloctl box restart web --space work restarts it"},
		{name: "command not found", err: inspectFailure(cid, "exit status 127", "sudo: nerdctl: command not found"),
			suffix: "Box web may be stopped or running; its state could not be read (inspect " + cid + ": exit status 127 (sudo: nerdctl: command not found)). yoloctl box show web --space work shows it; if it is stopped, yoloctl box start web --space work starts it again; if it is running, yoloctl box restart web --space work restarts it"},
		{name: "absence of another object", err: inspectFailure(cid, "exit status 1", "1 errors: [no such object other]"),
			suffix: "its state could not be read (inspect " + cid + ": exit status 1 (1 errors: [no such object other])). yoloctl box show web --space work shows it; if it is stopped, yoloctl box start web --space work starts it again; if it is running, yoloctl box restart web --space work restarts it"},
		{name: "engine executable missing", err: fmt.Errorf("inspect %s: %w ()", cid, &exec.Error{Name: "sudo", Err: exec.ErrNotFound}),
			suffix: "yoloctl box show web --space work shows it; if it is stopped, yoloctl box start web --space work starts it again; if it is running, yoloctl box restart web --space work restarts it"},
		// Absence is not typed by Inspect: it keeps its diagnostic too.
		{name: "absence, parser answer", err: errors.New("inspect " + cid + ": no such container"),
			suffix: "its state could not be read (inspect " + cid + ": no such container). yoloctl box show web --space work shows it; if it is stopped, yoloctl box start web --space work starts it again; if it is running, yoloctl box restart web --space work restarts it"},
		{name: "absence, engine answer", err: inspectFailure(cid, "exit status 1", "1 errors: [no such object "+cid+"]"),
			suffix: "its state could not be read (inspect " + cid + ": exit status 1 (1 errors: [no such object " + cid + "])). yoloctl box show web --space work shows it; if it is stopped, yoloctl box start web --space work starts it again; if it is running, yoloctl box restart web --space work restarts it"},
		{name: "another container answered", details: &container.Details{ID: strings.Repeat("d", 64), Running: true},
			suffix: "Box web may be stopped or running; its state could not be confirmed. yoloctl box show web --space work shows it; if it is stopped, yoloctl box start web --space work starts it again; if it is running, yoloctl box restart web --space work restarts it"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inspected := ""
			inspect := func(_ context.Context, id string) (*container.Details, error) {
				inspected = id
				return tc.details, tc.err
			}
			err := describeRemovalFailure(t.Context(), inspect, "work", "web", cid, failure)
			if inspected != cid {
				t.Fatal("the stage was not read from the exact original container", inspected)
			}
			if !errors.Is(err, failure) {
				t.Fatal("the removal failure was lost", err)
			}
			if tc.same {
				if err != failure {
					t.Fatal("existing handling changed", err)
				}
				return
			}
			if !strings.HasSuffix(err.Error(), tc.suffix) {
				t.Fatalf("stage text:\n got %v\nwant suffix %s", err, tc.suffix)
			}
		})
	}
	uncertain := &openshell.NativeEffectsUncertain{Cause: errors.New("lost reply")}
	called := false
	got := describeRemovalFailure(t.Context(), func(context.Context, string) (*container.Details, error) {
		called = true
		return nil, nil
	}, "work", "web", cid, uncertain)
	if got != uncertain || called {
		t.Fatal("an uncertain result was re-described", got, called)
	}
	if describeRemovalFailure(t.Context(), nil, "work", "web", cid, nil) != nil {
		t.Fatal("success was described as a failure")
	}
}

// inspectFailure has the shape of Client.Inspect's command error: the
// requested ID first, then the command error and the engine's diagnostic.
func inspectFailure(cid, status, diagnostic string) error {
	return fmt.Errorf("inspect %s: %w (%s)", cid, errors.New(status), diagnostic)
}
