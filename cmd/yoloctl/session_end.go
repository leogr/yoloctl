package main

import (
	"context"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/session"
)

// settlePreviousLaunch is called under the space and box locks after
// positive end, before deleting any old holder state. Do not use LoadLocked
// here: cleanup must not adopt a record that belongs to a different scope.
// The launch policy chosen for the next process is immaterial.
func settlePreviousLaunch(ctx context.Context, c *container.Client, cfg *agentbox.Config, lock *agentsession.BoxLock, detail string) error {
	if !cfg.HasAgent() {
		return nil
	}
	if err := settleTrackedLaunch(ctx, c, cfg, lock, detail); err != nil {
		return err
	}
	// Only copy the fallback after the final tracked fold and durable
	// save. An unavailable optional snapshot cannot change the outcome.
	if cfg.ID != "" {
		if profile, err := lookupBoxAgentProfile(cfg.Agent); err == nil {
			_ = agentsession.FreezeLastLaunch(ctx, lock, cfg, profile)
		}
	}
	return nil
}

func settleTrackedLaunch(ctx context.Context, c *container.Client, cfg *agentbox.Config, lock *agentsession.BoxLock, detail string) error {
	rec, ok, err := agentsession.Load(cfg.Space, cfg.Name)
	if err != nil || !ok || rec.Launch == nil {
		return err
	}
	l := rec.Launch
	if l.State == agentsession.StateAllocated {
		return nil
	}
	if rec.Account != cfg.Account || rec.Provider != cfg.Agent || rec.BoxID != "" && rec.BoxID != cfg.ID {
		return nil
	}
	profile, err := lookupBoxAgentProfile(cfg.Agent)
	if err != nil {
		return err
	}
	if profile.Session == nil || profile.Session.RecordIDFormat() != rec.IDFormat {
		return nil
	}
	alreadyClosed := l.State == agentsession.StateClosed
	if alreadyClosed {
		if !foldSessionObservation(ctx, cfg, rec, profile) {
			return nil
		}
	} else {
		exit, complete := readVMRecordedExitFn(ctx, c, cfg.Name)
		if complete && exit.LaunchToken != "" && exit.LaunchToken == l.Token && !exit.ExitedAt.IsZero() {
			if err := rec.CloseExit(l.Token, exit.ExitCode, exit.ExitedAt, sessionNow()); err != nil {
				return err
			}
		} else if !rec.SandboxReplaced(detail, sessionNow()) {
			return nil
		}
		foldSessionObservation(ctx, cfg, rec, profile)
	}
	if err := agentsession.Save(lock, rec); err != nil {
		return err
	}
	if !alreadyClosed && rec.Launch.ExitCode != nil {
		recordProvenLaunch(lock, cfg, rec, nil, session.RunIdentity{})
	}
	return nil
}

// An older record can lack a declaration ID or launch mode. A later
// save must not supply either on behalf of an unverified launch.
func recordProvenLaunch(lock *agentsession.BoxLock, cfg *agentbox.Config, rec *agentsession.Record, selection *session.ModelSelection, run session.RunIdentity) {
	l := rec.Launch
	if cfg.ID == "" || rec.BoxID != cfg.ID || rec.Account != cfg.Account || rec.Provider != cfg.Agent || l.Policy == "" {
		return
	}
	_ = agentsession.PublishLastLaunch(lock, cfg, l.Token, l.Policy, l.Generation, sessionNow(), run, selection)
}

// A stop beside another operation cannot take the entity lock. Retain
// its one complete, attributable exit until the next locked consumption.
func cleanupStoppedSessionState(ctx context.Context, c *container.Client, name string) error {
	if ts, ok := readVMRecordedExitFn(ctx, c, name); ok && ts.LaunchToken != "" && !ts.ExitedAt.IsZero() {
		return c.ShellQuiet(ctx, "sudo", "rm", "-f", session.MarkerPath(name), session.RefusalPath(name), session.SocketPath(name))
	}
	return clearConsumedSessionState(ctx, c, name)
}

const sessionEndedBeforeStart = "the box was started from a stopped or missing runtime"

// withSessionSettlement supplies the box lock to both ordinary cleanup and
// native replacement, regardless of the next conversation policy.
func withSessionSettlement(ctx context.Context, a agentbox.Applier, c *container.Client, cfg *agentbox.Config, lock *agentsession.BoxLock) agentbox.Applier {
	if m, ok := a.(managedApplier); ok && cfg.HasAgent() {
		m.onSessionEnded = func(detail string) error { return settlePreviousLaunch(ctx, c, cfg, lock, detail) }
		return m
	}
	return a
}
