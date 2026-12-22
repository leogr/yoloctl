package main

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/session"
)

// Use the production FullDiff resolver and image comparison, not a stubbed
// stale decision. The inventory and inspected container are isolated fixtures.
func sessionImageFixture(t *testing.T, actual string, inspectErr error) *identityFixture {
	t.Helper()
	return sessionImageFixtureFor(t, claudeBox(), actual, inspectErr)
}

func sessionImageFixtureFor(t *testing.T, cfg *agentbox.Config, actual string, inspectErr error) *identityFixture {
	t.Helper()
	f := sessionViewFixture(t, cfg)
	original := newBoxStateResolver
	newBoxStateResolver = func() boxstate.Resolver {
		r := original()
		r.ProbeSession = func(context.Context, string, string, bool) boxstate.SessionInfo {
			return boxstate.SessionInfo{State: boxstate.SessionNone}
		}
		r.InspectActual = func(context.Context, *agentbox.Config) (agentbox.ActualState, error) {
			return agentbox.ActualState{Exists: true, Image: actual, ReadOnlyWD: true}, inspectErr
		}
		r.ComposePolicy = func(*agentbox.Config) ([]byte, error) { return nil, nil }
		r.ResolvedImage = func(*agentbox.Config) (string, bool, error) { return "local/recipe:new", false, nil }
		return r
	}
	return f
}

func TestPiOldImageKeepsItsHolderAndRequiresConsentForFreshLaunch(t *testing.T) {
	cfg := &agentbox.Config{Name: "coder", Space: "work", Agent: "pi", Account: "main"}
	f := sessionImageFixtureFor(t, cfg, "local/recipe:old", nil)
	old := ensureVMBinaryFn
	t.Cleanup(func() { ensureVMBinaryFn = old })
	ensureVMBinaryFn = func(context.Context, *container.Client) error {
		t.Fatal("old image reached fresh session setup")
		return nil
	}
	ctx, c := held(t.Context()), container.New(cfg.Space)
	f.unit[cfg.Name] = true
	if _, err := ensureAgentSession(ctx, c, cfg.Space, cfg.Name, io.Discard, true, nil, sessionStartOptions{}); err != nil {
		t.Fatalf("the old holder should remain attachable: %v", err)
	}
	f.unit[cfg.Name] = false
	_, err := ensureAgentSession(ctx, c, cfg.Space, cfg.Name, io.Discard, true, nil, sessionStartOptions{})
	if err == nil || !strings.Contains(err.Error(), "yoloctl box recreate coder --space work --no-attach") || len(f.starts) != 0 {
		t.Fatalf("fresh launch on the old image: %v, %d starts", err, len(f.starts))
	}
	if _, exists, err := agentsession.Load(cfg.Space, cfg.Name); err != nil || exists {
		t.Fatalf("attach or refusal wrote a tracking record: %t, %v", exists, err)
	}
}

func TestFreshSessionImageDriftRefusesBeforeLaunchOrRecordChange(t *testing.T) {
	sessionImageFixture(t, "local/recipe:old", nil)
	old := ensureVMBinaryFn
	ensureVMBinaryFn = func(context.Context, *container.Client) error {
		t.Fatal("stale image reached binary/launch work")
		return nil
	}
	t.Cleanup(func() { ensureVMBinaryFn = old })
	_, err := ensureAgentSession(held(t.Context()), container.New("work"), "work", "coder", io.Discard, true, nil, sessionStartOptions{})
	if err == nil {
		t.Fatal("stale image admitted fresh session")
	}
	for _, want := range []string{"image: local/recipe:old -> local/recipe:new", "yoloctl box inspect coder --space work", "yoloctl box recreate coder --space work --no-attach", "other files in the container are lost"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("missing %q: %v", want, err)
		}
	}
	if _, exists, err := agentsession.Load("work", "coder"); err != nil || exists {
		t.Fatal("refusal changed conversation record", exists, err)
	}
}
func TestFreshSessionSameImageAndUnknownEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, actual string
		inspectErr   error
		want         string
	}{
		{"same image", "local/recipe:new", nil, ""},
		{"inspection unavailable", "local/recipe:old", errors.New("inventory unavailable"), "cannot check"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sessionImageFixture(t, tc.actual, tc.inspectErr)
			err := guardFreshSessionImage(t.Context(), "work", "coder")
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "box recreate") {
				t.Fatal("unproved observation labelled stale", err)
			}
		})
	}
}
func TestLiveHolderSkipsFreshSessionImageGuard(t *testing.T) {
	f := sessionImageFixture(t, "local/recipe:old", errors.New("should not inspect"))
	f.unit["coder"] = true
	old := prepareSessionPromptFn
	t.Cleanup(func() { prepareSessionPromptFn = old })
	prepareSessionPromptFn = func(context.Context, *container.Client, *agentbox.Config, io.Writer) (agentbox.PromptLaunch, error) {
		t.Fatal("reattachment attempted to republish the prompt")
		return agentbox.PromptLaunch{}, nil
	}
	if _, err := ensureAgentSession(held(t.Context()), container.New("work"), "work", "coder", io.Discard, true, nil, sessionStartOptions{}); err != nil {
		t.Fatal(err)
	}
}

func TestFreshSessionPromptFailurePreservesUndispatchedAllocation(t *testing.T) {
	f := sessionImageFixture(t, "local/recipe:new", nil)
	oldBinary, oldPrompt, oldMode := ensureVMBinaryFn, prepareSessionPromptFn, sessionStartModeFn
	t.Cleanup(func() { ensureVMBinaryFn, prepareSessionPromptFn, sessionStartModeFn = oldBinary, oldPrompt, oldMode })
	sessionStartModeFn = func(context.Context, *container.Client, string) (sessionLaunchRun, error) {
		return sessionLaunchRun{mode: startExec}, nil
	}
	ensureVMBinaryFn = func(context.Context, *container.Client) error { return nil }
	refused := errors.New("could not publish coder's prompt")
	prepareSessionPromptFn = func(context.Context, *container.Client, *agentbox.Config, io.Writer) (agentbox.PromptLaunch, error) {
		return agentbox.PromptLaunch{}, refused
	}
	var id, token string
	for _, override := range []string{"new", "keep"} {
		_, err := ensureAgentSession(held(t.Context()), container.New("work"), "work", "coder", io.Discard, true, nil, sessionStartOptions{Override: override})
		if !errors.Is(err, refused) {
			t.Fatalf("expected prompt publication failure, got %v", err)
		}
		r, exists, err := agentsession.Load("work", "coder")
		if err != nil || !exists || r.Assigned == nil || r.Launch == nil || r.Launch.State != agentsession.StateAllocated ||
			r.Launch.Kind != agentsession.KindAssign || r.Launch.Generation != 1 || r.Launch.Request != nil || len(f.starts) != 0 {
			t.Fatalf("prompt refusal must keep the fresh reservation: %+v, %v", r, err)
		}
		if id != "" && (r.Assigned.ID != id || r.Launch.Token != token) {
			t.Fatal("retry replaced the undispatched assignment")
		}
		id, token = r.Assigned.ID, r.Launch.Token
	}
}
func TestRealExit137IsNotRewrittenAsImageDrift(t *testing.T) {
	old := resolveStaleSessionsFn
	resolveStaleSessionsFn = func(context.Context, string, []string, func(context.Context, boxstate.Box)) ([]boxstate.Box, error) {
		t.Fatal("exit137 triggered build-mismatch classification")
		return nil, nil
	}
	t.Cleanup(func() { resolveStaleSessionsFn = old })
	cause := &session.ExitError{Status: 137}
	if got := staleSessionGuidance(t.Context(), "work", "coder", cause); got != cause {
		t.Fatal(got)
	}
}
