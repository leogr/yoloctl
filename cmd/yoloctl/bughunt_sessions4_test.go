package main

import (
	"context"
	"io"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/agentsession/observe"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/layout"
)

// Finding 4. The agent's reports live in the VM's memory. The conversation
// they name must survive space stop: the next start resumes it. The control
// stops only the box, so the VM and its reports stay.
func TestBughuntSessions4SpaceStopKeepsTheReportedConversation(t *testing.T) {
	const reported = "7c9e6679-7425-40de-944b-e07fc1f90ae7"
	for _, agent := range []struct {
		name, source string
		cfg          *agentbox.Config
		want         []string
	}{
		{"codex, first conversation", "startup", &agentbox.Config{Name: "coder", Space: "work", Agent: "codex", Account: "main"}, []string{"resume", reported}},
		{"claude, after /clear", "clear", claudeBox(), []string{"--resume", reported}},
	} {
		for _, stop := range []string{"box stop", "space stop", "space stop after box stop", "space stop after natural exit"} {
			t.Run(agent.name+"/"+stop, func(t *testing.T) {
				f := newObserveFixture(t)
				installStopAgentboxRuntimeHooks(t, nil)
				previous := lifecycleTryNativeStop
				t.Cleanup(func() { lifecycleTryNativeStop = previous })
				lifecycleTryNativeStop = func(context.Context, *container.Client, string, bool) (bool, *agentbox.NativeRetirement, error) {
					return false, nil, nil
				}
				lifecycleCleanupStoppedSessionState = func(context.Context, *container.Client, string) error {
					f.unit["coder"] = false
					delete(f.marker, "coder")
					return nil
				}
				if _, err := f.planObserved(agent.cfg, sessionStartOptions{}); err != nil {
					t.Fatal(err)
				}
				f.reports[1] = []observe.Observation{{Offset: 10, Event: "SessionStart", SessionID: reported, Source: agent.source, AgentTS: time.Unix(10, 0).UTC()}}

				status := "Up 2 hours"
				if stop == "space stop after box stop" || stop == "space stop after natural exit" {
					status = "Exited (0)"
					if stop == "space stop after natural exit" {
						f.exit("coder", 0)
						f.noteExit(agent.cfg)
					} else {
						f.unit["coder"] = false
						delete(f.marker, "coder")
					}
				}
				boxes := []boxstate.Box{{Name: "coder", Config: agent.cfg, Container: &container.Container{Name: "coder", Status: status}}}
				if err := stopSpaceBoxes(held(t.Context()), "work", boxes, io.Discard, nil); err != nil {
					t.Fatal(err)
				}
				if stop != "box stop" {
					delete(f.reports, 1) // the VM is gone, and its /run with it
				}

				lock, err := agentsession.LockBox("work", "coder")
				if err != nil {
					t.Fatal(err)
				}
				err = settlePreviousLaunch(held(t.Context()), container.New("work"), agent.cfg, lock, sessionEndedBeforeStart)
				lock.Release()
				if err != nil {
					t.Fatal(err)
				}
				if _, err := f.planObserved(agent.cfg, sessionStartOptions{}); err != nil {
					t.Fatal(err)
				}
				argv := f.starts[1]
				if i := slices.Index(argv, agent.want[0]); i < 0 || argv[i+1] != agent.want[1] {
					t.Fatalf("the next start does not resume the reported conversation %s: %v", reported, argv)
				}
			})
		}
	}
}

func TestSpaceStopContinuesAfterObservationSaveFailure(t *testing.T) {
	f := newObserveFixture(t)
	cfg := claudeBox()
	calls := installStopAgentboxRuntimeHooks(t, nil)
	previous := lifecycleTryNativeStop
	t.Cleanup(func() { lifecycleTryNativeStop = previous })
	lifecycleTryNativeStop = func(context.Context, *container.Client, string, bool) (bool, *agentbox.NativeRetirement, error) {
		return false, nil, nil
	}
	if _, err := f.planObserved(cfg, sessionStartOptions{}); err != nil {
		t.Fatal(err)
	}
	f.reports[1] = []observe.Observation{{Offset: 10, Event: "SessionStart", SessionID: "7c9e6679-7425-40de-944b-e07fc1f90ae7", Source: "clear", AgentTS: time.Unix(10, 0).UTC()}}
	path, err := layout.BoxSessionPath(cfg.Space, cfg.Name)
	if err != nil {
		t.Fatal(err)
	}
	reader := readObservationFn
	failedSave := false
	readObservationFn = func(ctx context.Context, dir string, gen uint64, cur observe.Cursor, uid int, at time.Time) (observe.Result, error) {
		res, err := reader(ctx, dir, gen, cur, uid, at)
		if err != nil {
			return res, err
		}
		// Simulate a storage failure after the record has been loaded under
		// its lock. An atomic file replacement cannot replace a directory.
		if err := os.Rename(path, path+".before"); err != nil {
			t.Error(err)
			return res, err
		}
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Error(err)
			return res, err
		}
		failedSave = true
		return res, nil
	}
	boxes := []boxstate.Box{{Name: cfg.Name, Config: cfg, Container: &container.Container{Name: cfg.Name, Status: "Up 2 hours"}}}
	if err := stopSpaceBoxes(held(t.Context()), cfg.Space, boxes, io.Discard, nil); err != nil {
		t.Fatal(err)
	}
	if !failedSave || !slices.Contains(*calls, "stop-container") || !slices.Contains(*calls, "reap-netns") {
		t.Fatalf("save failure or stop was not reached: %v", *calls)
	}
}
