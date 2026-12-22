package main

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/recipe"
	"github.com/leogr/yoloctl/internal/session"
)

// The container restart no longer retires a conversation. The recipe must
// carry its one-shot override all the way to the detached holder launch.
func TestNewSessionRestartOverridesKeepAtHolderLaunch(t *testing.T) {
	f := newIdentityFixture(t)
	dir := setupAgentStartFixtureFor(t, "claude", "work")
	cfg, err := agentbox.Load("default", "coder")
	if err != nil {
		t.Fatal(err)
	}
	cfg.AgentSession = &agentbox.AgentSession{Default: agentbox.AgentSessionKeep}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	const saved = "019a3c5e-7d2a-7b8e-9f10-123456789abc"
	tracking := f.tracking(cfg)
	rec := agentsession.NewRecord(tracking.scope)
	rec.LastGeneration = 1
	rec.Assigned = &agentsession.Assigned{ID: saved, At: sessionNow(), Source: agentsession.AssignedChosen}
	lock, err := agentsession.LockBox(cfg.Space, cfg.Name)
	if err != nil {
		t.Fatal(err)
	}
	err = agentsession.Save(lock, rec)
	lock.Release()
	if err != nil {
		t.Fatal(err)
	}

	ctx := container.WithExpectedRuns(held(t.Context()))
	// The engine and unit are fixtures. Read the actual launch record for
	// the recipe's post-start verification.
	oldStart, resolver := startHolderUnitFn, newBoxStateResolver
	t.Cleanup(func() { startHolderUnitFn, newBoxStateResolver = oldStart, resolver })
	var holders []session.UnitSpec
	startHolderUnitFn = func(_ context.Context, _ *container.Client, spec session.UnitSpec) error {
		holders = append(holders, spec)
		f.unit[cfg.Name] = true
		f.marker[cfg.Name] = session.Marker{StartedAt: time.Unix(100, 0), HolderPID: 7, LaunchToken: spec.LaunchToken,
			LaunchPolicy: spec.LaunchPolicy, Tracked: spec.Tracked}
		return writeStartFixtureHolder(dir, spec.LaunchToken)
	}
	newBoxStateResolver = func() boxstate.Resolver {
		r := resolver()
		r.ProbeSession = func(_ context.Context, _, name string, _ bool) boxstate.SessionInfo {
			m, ok := f.marker[name]
			if !ok {
				return boxstate.SessionInfo{State: boxstate.SessionNone}
			}
			return boxstate.SessionInfo{State: boxstate.SessionRunning, Holder: m.Identity(), LaunchToken: m.LaunchToken,
				LaunchPolicy: m.LaunchPolicy, Tracked: m.Tracked}
		}
		r.Conversation = func(ctx context.Context, b boxstate.Box) *agentsession.Status {
			s := b.Session
			return agentsession.DescribeLaunchContext(ctx, b.Config, tracking.profile, s.State == boxstate.SessionRunning, s.LaunchToken, s.LaunchPolicy, s.Tracked)
		}
		return r
	}
	// Begin at the recipe request and resume the controller path after
	// stop admission, with the old holder and its container already down.
	target := controllerTarget{Space: cfg.Space, Call: func(ctx context.Context, req controller.Request, streams controller.ClientIO) error {
		cmd := newAgentboxRestartCmd()
		flags, err := controllerFlagArgs(cmd.Flags(), req.Flags)
		if err != nil {
			return err
		}
		if err := cmd.ParseFlags(flags); err != nil {
			return err
		}
		var from newSessionRestartTarget
		if err := json.Unmarshal([]byte(cmd.Flag(newSessionRestartFlag).Value.String()), &from); err != nil {
			return err
		}
		c := container.New(req.Space)
		if err := c.Start(ctx, cfg.Name); err != nil {
			return err
		}
		return finishNewSessionRestart(ctx, c, req.Space, cfg.Name, newSessionRestartAdmission{from: from}, launchOptions(cmd), streams.Out, streams.Err)
	}}
	current := recipeRuntime{BoxID: cfg.ID, Launch: recipeLaunch{Holder: "old", Generation: rec.LastGeneration}}
	result, err := restartRecipeBox(ctx, target, cfg.Name, current, recipe.NewSessionRestartProof{Enrollment: "member", ForegroundID: saved})
	if len(holders) != 1 {
		t.Fatalf("expected one holder, got %d, restart error %v", len(holders), err)
	}
	if policy, resume := holders[0].LaunchPolicy, slices.Contains(holders[0].Argv, "--resume"); policy != agentbox.AgentSessionNew || resume {
		t.Fatalf("expected fresh launch under keep, got policy %q, resume %t, restart error %v", policy, resume, err)
	}
	if err != nil {
		t.Fatal(err)
	}
	after, ok, err := agentsession.Load(cfg.Space, cfg.Name)
	if err != nil || !ok || after.Launch == nil || after.Launch.Kind != agentsession.KindAssign ||
		after.Target() == "" || after.Target() == saved || !slices.Contains(holders[0].Argv, after.Target()) ||
		result.Launch.Generation != after.Launch.Generation || result.Launch.Holder != after.Launch.Holder {
		t.Fatalf("replacement did not assign a new conversation: %+v, %v", result.Launch, err)
	}
}
