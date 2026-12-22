package main

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	vmhost "github.com/leogr/yoloctl/internal/vm"
)

// bughuntBoxState makes the resolver read the fixture's box with this
// container status.
func bughuntBoxState(t *testing.T, status string) {
	t.Helper()
	previous := newBoxStateResolver
	t.Cleanup(func() { newBoxStateResolver = previous })
	newBoxStateResolver = func() boxstate.Resolver {
		return boxstate.Resolver{
			ListSpaces: func(context.Context) ([]vmhost.Instance, error) {
				return []vmhost.Instance{{Name: "work", Status: "Running"}}, nil
			},
			ListContainers: func(context.Context, string) ([]container.Container, error) {
				return []container.Container{{Name: "coder", Status: status}}, nil
			},
			ProbeSession: func(context.Context, string, string, bool) boxstate.SessionInfo {
				return boxstate.SessionInfo{State: boxstate.SessionLost}
			},
		}
	}
}

func bughuntResumes(t *testing.T, f *identityFixture, id string) {
	t.Helper()
	argv := f.starts[len(f.starts)-1]
	if i := slices.Index(argv, "--resume"); i < 0 || argv[i+1] != id {
		t.Fatalf("the last start did not resume %s: %v", id, argv)
	}
}

// Finding 1. The holder dies while its box keeps running. The attach says to
// recreate the box. After that recreate the conversation must resume,
// whether this was its first launch or a later one.
func TestBughuntSessions1RecreateAfterALostHolderResumes(t *testing.T) {
	for _, launches := range []int{1, 2} {
		t.Run(map[int]string{1: "first launch", 2: "second launch"}[launches], func(t *testing.T) {
			f := newReplacementFixture(t)
			var id string
			for i := 1; i <= launches; i++ {
				rec, err := f.launchOnce(f.cfg, sessionStartOptions{})
				if err != nil {
					t.Fatal(err)
				}
				id = rec.Assigned.ID
				if rec.Launch.State != agentsession.StateLaunched || rec.Launch.Holder == "" {
					t.Fatalf("launch %d has no proven holder: %+v", i, rec.Launch)
				}
				// The agent worked in this conversation and reported it.
				f.observeLast(f.cfg, id, time.Unix(150, 0), time.Unix(160, 0), "high", "claude-opus-5-5")
				if i < launches {
					f.exit("coder", 0)
					f.noteExit(f.cfg)
				}
			}
			f.unit["coder"] = false // the holder dies; its marker stays

			bughuntBoxState(t, "Up")
			_, err := ensureAgentSession(held(t.Context()), container.New("work"), "work", "coder", io.Discard, true, nil, sessionStartOptions{})
			if err == nil || !strings.Contains(err.Error(), "yoloctl box restart coder --space work") {
				t.Fatalf("attach after the lost holder: %v", err)
			}
			if err := f.reconcileReplacement(); err != nil { // the advised new container
				t.Fatal(err)
			}
			if _, err := f.launchOnce(f.cfg, sessionStartOptions{}); err != nil {
				t.Fatalf("the conversation cannot be resumed after the advised recreate: %v", err)
			}
			bughuntResumes(t, f.identityFixture, id)
		})
	}
}

// Finding 1, second route. The box stopped and its holder was lost, for
// example after a crash of the VM. The next start proves that nothing of the
// old launch survived, so the conversation must resume.
func TestBughuntSessions1StartAfterACrashResumes(t *testing.T) {
	f := newReplacementFixture(t)
	rec, err := f.launchOnce(f.cfg, sessionStartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	id := rec.Assigned.ID
	f.observeLast(f.cfg, id, time.Unix(150, 0), time.Unix(160, 0), "high", "claude-opus-5-5")
	f.unit["coder"] = false

	bughuntBoxState(t, "Exited (137)")
	previousGuard, previousRemove, previousPrepare, previousBinary := guardFreshSessionImageFn, removeVMMarkerFn, prepareNativeExistingStart, ensureVMBinaryFn
	t.Cleanup(func() {
		guardFreshSessionImageFn, removeVMMarkerFn, prepareNativeExistingStart, ensureVMBinaryFn = previousGuard, previousRemove, previousPrepare, previousBinary
	})
	guardFreshSessionImageFn = func(context.Context, string, string) error { return nil }
	prepareNativeExistingStart = func(context.Context, *container.Client, *agentbox.Config, bool) (nativePreparedStart, bool, error) {
		return nil, false, nil
	}
	removeVMMarkerFn = func(context.Context, *container.Client, string) error { delete(f.marker, "coder"); return nil }
	stop := errors.New("before the container start")
	ensureVMBinaryFn = func(context.Context, *container.Client) error { return stop }
	if _, err := ensureAgentSession(held(t.Context()), container.New("work"), "work", "coder", io.Discard, true, nil, sessionStartOptions{}); !errors.Is(err, stop) {
		t.Fatalf("attach of the stopped box: %v", err)
	}
	// The container start succeeds: the record step both start paths run next.
	lock, err := agentsession.LockBox("work", "coder")
	if err != nil {
		t.Fatal(err)
	}
	err = settlePreviousLaunch(held(t.Context()), nil, f.cfg, lock, "ended")
	lock.Release()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.launchOnce(f.cfg, sessionStartOptions{}); err != nil {
		t.Fatalf("the conversation cannot be resumed after the start: %v", err)
	}
	bughuntResumes(t, f.identityFixture, id)
}

// Finding 2. A resume that ends before the agent reports anything must not
// lose the conversation's own model and effort for the next resume.
func TestBughuntSessions2FailedResumeKeepsModelAndEffort(t *testing.T) {
	f := newIdentityFixture(t)
	cfg := claudeBox("--effort", "high", "--model", "opus")
	rec, err := f.launchOnce(cfg, sessionStartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	id := rec.Assigned.ID
	f.exit("coder", 0)
	f.noteExit(cfg)
	f.observeLast(cfg, id, time.Unix(150, 0), time.Unix(160, 0), "xhigh", "claude-fable-5-1")
	want := []string{"--effort", "xhigh", "--model", "claude-fable-5-1"}
	for i := 2; i <= 3; i++ {
		if _, err := f.launchOnce(cfg, sessionStartOptions{}); err != nil {
			t.Fatal(err)
		}
		bughuntResumes(t, f, id)
		if argv := f.starts[i-1]; !slices.Equal(argv[len(argv)-len(want)-len(cfg.AgentExtraArgs):], slices.Concat(want, cfg.AgentExtraArgs)) {
			t.Fatalf("resume %d lost the conversation's model and effort: %v", i-1, argv)
		}
		f.exit("coder", 1) // it ends with an error before any report
		f.noteExit(cfg)
	}
}

// Finding 3. A resume that was reserved but never started must not override
// a policy changed to never afterwards.
func TestBughuntSessions3NewAppliesAfterAReservedResume(t *testing.T) {
	f := newIdentityFixture(t)
	cfg := claudeBox()
	rec, err := f.launchOnce(cfg, sessionStartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	id := rec.Assigned.ID
	f.exit("coder", 0)
	f.noteExit(cfg)
	l := f.begin(cfg)
	if err := l.rec.Allocate(agentsession.KindResume, sessionNow()); err != nil {
		t.Fatal(err)
	}
	if err := l.save(); err != nil {
		t.Fatal(err)
	}
	l.Release()
	cfg.AgentSession = &agentbox.AgentSession{Default: agentbox.AgentSessionNew}
	if _, err := f.launchOnce(cfg, sessionStartOptions{}); err != nil {
		t.Fatal(err)
	}
	if argv := f.starts[1]; slices.Contains(argv, "--resume") || slices.Contains(argv, id) {
		t.Fatalf("policy never resumed the old conversation: %v", argv)
	}
}
