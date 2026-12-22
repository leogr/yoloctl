package main

import (
	"context"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/agentsession/observe"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/session"
)

func TestPriorExitSettlementIgnoresNextPolicy(t *testing.T) {
	for _, test := range []string{"status zero", "failed resume", "other token", "absent", "allocation", "other account", "missing time", "live report"} {
		t.Run(test, func(t *testing.T) {
			f := newObserveFixture(t)
			cfg := claudeBox()
			l := f.begin(cfg)
			defer l.Release()
			r := agentsession.NewRecord(l.scope)
			now := sessionNow()
			if err := r.Allocate(agentsession.KindAssign, now); err != nil {
				t.Fatal(err)
			}
			if err := r.Dispatch(1, r.Launch.Token, "op", "inc", now); err != nil {
				t.Fatal(err)
			}
			r.SandboxReplaced("end", now)
			if err := r.Allocate(agentsession.KindResume, now); err != nil {
				t.Fatal(err)
			}
			if test != "allocation" {
				if err := r.Dispatch(2, r.Launch.Token, "op", "inc", now); err != nil {
					t.Fatal(err)
				}
			}
			r.BeginObservation(2, observe.HealthNoReport, "")
			if err := agentsession.Save(l.lock, r); err != nil {
				t.Fatal(err)
			}
			cfg.AgentSession = &agentbox.AgentSession{Default: agentbox.AgentSessionUnmanaged}
			ts := session.Tombstone{LaunchToken: r.Launch.Token, ExitedAt: now, ExitCode: 1}
			switch test {
			case "other token":
				ts.LaunchToken = "different"
			case "status zero":
				ts.ExitCode = 0
			case "missing time":
				ts.ExitedAt = time.Time{}
			case "other account":
				cfg.Account = "other"
			case "live report":
				f.reports[2] = []observe.Observation{{Event: "SessionStart", SessionID: r.Target(), Source: "resume", Offset: 1}}
			}
			read := readVMRecordedExitFn
			t.Cleanup(func() { readVMRecordedExitFn = read })
			readVMRecordedExitFn = func(context.Context, *container.Client, string) (session.Tombstone, bool) {
				return ts, test != "absent"
			}
			for range 2 {
				if err := settlePreviousLaunch(held(t.Context()), nil, cfg, l.lock, "ended"); err != nil {
					t.Fatal(err)
				}
			}
			got, ok, err := agentsession.Load(cfg.Space, cfg.Name)
			if !ok || err != nil {
				t.Fatal(err)
			}
			switch test {
			case "other account", "allocation":
				if got.Launch.State != r.Launch.State || got.Account != r.Account {
					t.Fatal("unrelated launch changed")
				}
				return
			case "status zero", "failed resume", "live report":
				if got.Launch.ExitCode == nil || *got.Launch.ExitCode != ts.ExitCode {
					t.Fatal("missing recorded status")
				}
			default:
				if got.Launch.ExitCode != nil {
					t.Fatal("invented status")
				}
			}
			if got.Launch.State != agentsession.StateClosed || (got.Resume.Outcome == agentsession.OutcomeFailed) != (test == "failed resume") {
				t.Fatalf("%+v %+v", got.Launch, got.Resume)
			}
		})
	}
}
