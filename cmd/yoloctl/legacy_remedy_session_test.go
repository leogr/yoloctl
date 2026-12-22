package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/session"
)

// The pre-native remedy's recreate of a tracked box with a saved
// conversation: the ID survives the replacement itself; with the fresh
// request it is retired once, for a new session, before the one detached
// launch, which then does not resume it; without it the launch resumes the
// same ID; a failed replacement keeps the ID and launches nothing.
func TestLegacyRemedyRecreateRetiresOnlyARequestedConversation(t *testing.T) {
	const saved = "019a3c5e-7d2a-7b8e-9f10-123456789abc"
	for _, tc := range []struct {
		name              string
		fresh, failCreate bool
	}{
		{name: "fresh request", fresh: true},
		{name: "resume"},
		{name: "failed replacement", fresh: true, failCreate: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			identity := newIdentityFixture(t)
			dir := setupAgentStartFixture(t)
			cfg, err := agentbox.Load("default", "coder")
			if err != nil {
				t.Fatal(err)
			}
			cfg.AgentSession = nil
			if err := cfg.Save(); err != nil {
				t.Fatal(err)
			}
			tracking, _, err := sessionTrackingFor(cfg)
			if err != nil || tracking == nil {
				t.Fatalf("fixture box is not tracked: %v", err)
			}
			lock, err := agentsession.LockBox("default", "coder")
			if err != nil {
				t.Fatal(err)
			}
			rec, err := agentsession.LoadLocked(lock, tracking.scope, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			if rec == nil {
				rec = agentsession.NewRecord(tracking.scope)
			}
			rec.Assigned = &agentsession.Assigned{ID: saved, At: time.Now(), Source: "chosen"}
			if err := agentsession.Save(lock, rec); err != nil {
				t.Fatal(err)
			}
			lock.Release()
			assigned := func() string {
				rec, ok, err := agentsession.Load("default", "coder")
				if err != nil || !ok || rec.Assigned == nil {
					return ""
				}
				return rec.Assigned.ID
			}

			replaced := errors.New("replacement refused")
			replacement := &chatMemberEventApplier{start: func(context.Context) error {
				if assigned() != saved {
					t.Fatal("the conversation changed before the replacement")
				}
				if tc.failCreate {
					return replaced
				}
				return os.WriteFile(filepath.Join(dir, "started"), nil, 0o600)
			}}
			oldApplier, oldHolder, oldTail := directRecreateApplier, startHolderUnitFn, startSessionWithoutAttachFn
			t.Cleanup(func() {
				directRecreateApplier, startHolderUnitFn, startSessionWithoutAttachFn = oldApplier, oldHolder, oldTail
			})
			directRecreateApplier = func(*container.Client, io.Writer) agentbox.Applier { return replacement }
			requests := 0
			startSessionWithoutAttachFn = func(ctx context.Context, c *container.Client, space, name string, w io.Writer, noAutoupdate, updated bool, launch sessionStartOptions) error {
				requests++
				rec, _, err := agentsession.Load(space, name)
				if err != nil {
					t.Fatal(err)
				}
				retired := 0
				for _, p := range rec.Previous {
					if p.ID == saved && p.Why == agentsession.WhyNewSession {
						retired++
					}
				}
				if assigned() != saved || retired != 0 || (launch.Override == "new") != tc.fresh {
					t.Fatalf("conversation at the session request: assigned=%q retired=%d", assigned(), retired)
				}
				return oldTail(ctx, c, space, name, w, noAutoupdate, updated, launch)
			}
			var holders []session.UnitSpec
			startHolderUnitFn = func(_ context.Context, _ *container.Client, spec session.UnitSpec) error {
				rec, _, err := agentsession.Load(cfg.Space, cfg.Name)
				if err != nil {
					t.Fatal(err)
				}
				retired := 0
				for _, prev := range rec.Previous {
					if prev.ID == saved && prev.Why == agentsession.WhyNewSession {
						retired++
					}
				}
				if tc.fresh && (assigned() == saved || retired != 1) || !tc.fresh && (assigned() != saved || retired != 0) {
					t.Fatalf("conversation at dispatch: assigned=%q retired=%d", assigned(), retired)
				}
				holders = append(holders, spec)
				identity.unit["coder"] = true
				identity.marker["coder"] = session.Marker{StartedAt: time.Unix(100, 0), HolderPID: 7, LaunchToken: spec.LaunchToken}
				return writeStartFixtureHolder(dir, spec.LaunchToken)
			}
			args := []string{"coder", "--space", "default", "--force", "--no-autoupdate", "--no-attach", "--" + legacyRemedyFlag}
			if tc.fresh {
				args = append(args, "--agent-session=new")
			}
			cmd := newAgentboxRecreateCmd()
			cmd.SetContext(held(t.Context()))
			out := runStartCommand(t, cmd, args)
			if tc.failCreate {
				if !errors.Is(out.err, replaced) || requests != 0 || len(holders) != 0 || assigned() != saved {
					t.Fatalf("failed replacement: requests=%d holders=%d assigned=%q: %v\n%s", requests, len(holders), assigned(), out.err, out.output)
				}
				return
			}
			if out.err != nil || requests != 1 || len(holders) != 1 {
				t.Fatalf("requests=%d holders=%d: %v\n%s", requests, len(holders), out.err, out.output)
			}
			if resumed := slices.Contains(holders[0].Argv, saved) || strings.Contains(strings.Join(holders[0].Argv, " "), saved); resumed == tc.fresh {
				t.Fatalf("launch argv %v, fresh=%v", holders[0].Argv, tc.fresh)
			}
		})
	}
}
