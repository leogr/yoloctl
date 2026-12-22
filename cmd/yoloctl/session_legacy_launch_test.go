package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/leogr/yoloctl/internal/account"
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/agentsession/observe"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/manifestio"
	"github.com/leogr/yoloctl/internal/session"
	"github.com/leogr/yoloctl/internal/trigger"
	vmhost "github.com/leogr/yoloctl/internal/vm"
)

// Use the original declaration, upgrade, locked launch/settlement and stopped
// session view. Only the container, holder and agent reports are simulated.
func TestLegacyPiLastLaunch(t *testing.T) {
	for _, tc := range []struct {
		name    string
		trigger bool
	}{{"no ID", false}, {"first trigger", true}} {
		t.Run(tc.name, func(t *testing.T) {
			c, log := refusalEngine(t, "")
			f := newObserveFixture(t)
			const space, name = "work", "keep"
			const x = "0f8fad5b-d9cb-469f-a165-70867728950e"
			const z = "7c9e6679-7425-40de-944b-e07fc1f90ae7"
			f.names = []string{name}
			cfg := upgradeLegacyPi(t, space, name)
			boxes := legacyPiRuntime(t, f, cfg, log)
			load := func() *agentbox.Config {
				t.Helper()
				cfg, err := agentbox.Load(space, name)
				if err != nil {
					t.Fatal(err)
				}
				return cfg
			}
			oldPrompt, oldRead := prepareSessionPromptFn, agentsession.ReadLaunchReports
			t.Cleanup(func() { prepareSessionPromptFn, agentsession.ReadLaunchReports = oldPrompt, oldRead })
			var prepareErr error
			prepareSessionPromptFn = func(context.Context, *container.Client, *agentbox.Config, io.Writer) (agentbox.PromptLaunch, error) {
				return agentbox.PromptLaunch{}, prepareErr
			}
			var untracked string
			agentsession.ReadLaunchReports = func(_ context.Context, box, selector string) (observe.LaunchSnapshot, error) {
				if box != name || selector != untracked {
					t.Fatal("wrong untracked selector")
				}
				return observe.LaunchSnapshot{Selection: &observe.Observation{AgentTS: sessionNow(), ReadAt: sessionNow(), Event: observe.StatusLine, SelectionRead: true, Model: "model-y", Effort: "low"}}, nil
			}
			ctx := held(t.Context())
			launch := func(override string) error {
				boxes[0].Status = "Up"
				_, err := ensureAgentSession(ctx, c, space, name, io.Discard, true, nil, sessionStartOptions{Override: override})
				return err
			}
			stopped := func(policy, id, model string) {
				t.Helper()
				boxes[0].Status = "Exited"
				v, err := readBoxSession(ctx, c, space, name)
				if err != nil {
					t.Fatal(err)
				}
				s := v.Conversation
				if v.Session.State != boxSessionNotRunning || v.Session.LaunchPolicy != policy || s == nil || s.ID != id || s.Observed == nil || s.Observed.Model == nil || s.Observed.Model.Value != model {
					t.Fatalf("want stopped %s %s %s, got %+v %+v", policy, id, model, v.Session, s)
				}
			}
			stop := func(generation uint64, id, model string) {
				t.Helper()
				if generation == 0 {
					untracked = observe.LaunchSelector(f.marker[name].LaunchToken)
				} else {
					f.reports[generation] = []observe.Observation{
						{Offset: 10, Event: "SessionStart", SessionID: id, Source: "startup", AgentTS: sessionNow()},
						{Offset: 20, Event: observe.StatusLine, SessionID: id, Model: model, Effort: "high", SelectionRead: true, AgentTS: sessionNow()},
					}
				}
				stopLegacyPi(t, f, c, load())
			}

			// Start X with an old declaration that can be read but fails
			// validation at save. The launch still succeeds without an ID.
			raw, err := manifestio.Read(cfg.Path())
			if err != nil {
				t.Fatal(err)
			}
			bad := bytes.Replace(raw, []byte(cfg.Image), []byte("invalid image"), 1)
			if err := manifestio.Write(cfg.Path(), bad, 0600); err != nil {
				t.Fatal(err)
			}
			if load().ValidateImage() == nil {
				t.Fatal("expected a save failure")
			}
			if _, err := f.planObserved(cfg, sessionStartOptions{}); err != nil {
				t.Fatal(err)
			}
			if last, err := agentsession.LoadLastLaunch(space, name); err != nil || last != nil || load().ID != "" || cfg.ID != "" {
				t.Fatal("failed save published a launch identity", err)
			}
			if err := manifestio.Write(cfg.Path(), raw, 0600); err != nil {
				t.Fatal(err)
			}
			if err := launch(""); err != nil || load().ID != "" {
				t.Fatal("live join gave X an ID", err)
			}
			stop(1, x, "model-x")
			stopped("keep", x, "model-x")
			if tc.trigger {
				cfg.Triggers = trigger.List{{Name: "check", On: trigger.BoxStarted, Run: trigger.Action{Recipe: "workdir-changes"}}}
				if err := cfg.Save(); err != nil {
					t.Fatal(err)
				}
				if cfg.ID == "" {
					t.Fatal("no ID after first trigger")
				}
			}
			if err := launch("unmanaged"); err != nil {
				t.Fatal(err)
			}
			stop(0, "", "")
			stopped("unmanaged", x, "model-y")
			prior, ok, err := agentsession.Load(space, name)
			if err != nil || !ok || prior.BoxID != "" || prior.Target() != x {
				t.Fatalf("unmanaged launch relabelled X: %+v %v", prior, err)
			}
			prepareErr = errors.New("prompt failed")
			if err := launch("new"); !errors.Is(err, prepareErr) {
				t.Fatal(err)
			}
			stopped("unmanaged", "", "model-y")
			prepareErr = nil
			if err := launch("new"); err != nil {
				t.Fatal(err)
			}
			stop(2, z, "model-z")
			stopped("new", z, "model-z")
			current := load()
			if current.ID == "" || cfg.ID != "" && current.ID != cfg.ID || f.recordAtStart.BoxID != current.ID {
				t.Fatalf("launch ID %q, declaration %q", f.recordAtStart.BoxID, current.ID)
			}
		})
	}
}

func upgradeLegacyPi(t *testing.T, space, name string) *agentbox.Config {
	t.Helper()
	if err := account.New(space, "fixture").Save(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join("..", "..", "internal", "agentbox", "testdata", "session-schema", "v0.5.0", name+".yaml"))
	if err != nil {
		t.Fatal(err)
	}
	path, err := layout.BoxPath(space, name)
	if err != nil {
		t.Fatal(err)
	}
	if err := manifestio.Write(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if row, err := upgradeOneDeclaration(t.Context(), space, name, managedchat.Box{}, nil, false, func() error { return nil }); err != nil || row.Kept != "" {
		t.Fatal(row, err)
	}
	cfg, err := agentbox.Load(space, name)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ID != "" || cfg.SessionDefault() != "keep" {
		t.Fatalf("upgrade changed identity or policy: %+v", cfg)
	}
	return cfg
}

// Stub the VM at the holder boundary. Inventory and the session view
// continue to load the real upgraded declaration and persisted records.
func legacyPiRuntime(t *testing.T, f *observeFixture, cfg *agentbox.Config, log string) []container.Container {
	t.Helper()
	space, name := cfg.Space, cfg.Name
	boxes := []container.Container{{Name: name, Image: cfg.Image, Status: "Up"}}
	withCompletionResolver(t, boxes)
	resolver := newBoxStateResolver()
	resolver.ListSpaces = func(context.Context) ([]vmhost.Instance, error) {
		return []vmhost.Instance{{Name: space, Status: "Running"}}, nil
	}
	newBoxStateResolver = func() boxstate.Resolver { return resolver }
	oldBinary := ensureVMBinaryFn
	t.Cleanup(func() { ensureVMBinaryFn = oldBinary })
	ensureVMBinaryFn = func(context.Context, *container.Client) error { return nil }
	script := `#!/bin/sh
case "$*" in
 *'sudo rm -f '*/refused|*'sudo test -S '*) exit 0 ;;
 *) exit 97 ;;
esac
`
	if err := os.WriteFile(filepath.Join(filepath.Dir(log), "limactl"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	oldPi, oldPrepare := preparePiRecipeFn, prepareUntrackedObservationFn
	oldMode, oldStart := sessionStartModeFn, startHolderUnitFn
	t.Cleanup(func() {
		preparePiRecipeFn, prepareUntrackedObservationFn = oldPi, oldPrepare
		sessionStartModeFn, startHolderUnitFn = oldMode, oldStart
	})
	preparePiRecipeFn = func(string, int, int) error { return nil }
	prepareUntrackedObservationFn = func(string, string, string, int, int) error { return nil }
	sessionStartModeFn = func(context.Context, *container.Client, string) (sessionLaunchRun, error) {
		return sessionLaunchRun{mode: startExec}, nil
	}
	startHolderUnitFn = func(_ context.Context, _ *container.Client, spec session.UnitSpec) error {
		_, err := f.start(name)(spec.Argv, spec.LaunchToken, spec.ModelSelection, "")
		return err
	}
	return boxes
}

func stopLegacyPi(t *testing.T, f *observeFixture, c *container.Client, cfg *agentbox.Config) {
	t.Helper()
	f.exit(cfg.Name, 0)
	lock, err := agentsession.LockBox(cfg.Space, cfg.Name)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	if err := settlePreviousLaunch(held(t.Context()), c, cfg, lock, "exited"); err != nil {
		t.Fatal(err)
	}
	delete(f.tombstone, cfg.Name)
}

func TestLegacyPiFirstTrackedProof(t *testing.T) {
	c, log := refusalEngine(t, "")
	f := newObserveFixture(t)
	cfg := upgradeLegacyPi(t, "work", "keep")
	cfg.AgentSession.Default = "unmanaged"
	if err := cfg.Save(); err != nil || cfg.ID != "" {
		t.Fatal("ordinary save issued an ID", err)
	}
	boxes := legacyPiRuntime(t, f, cfg, log)
	oldPrompt := prepareSessionPromptFn
	t.Cleanup(func() { prepareSessionPromptFn = oldPrompt })
	failed := errors.New("preparation failed")
	prepareErr := failed
	prepareSessionPromptFn = func(_ context.Context, _ *container.Client, launch *agentbox.Config, _ io.Writer) (agentbox.PromptLaunch, error) {
		launch.AgentExtraArgs = []string{"launch-only"}
		return agentbox.PromptLaunch{}, prepareErr
	}
	start := func() error {
		_, err := ensureAgentSession(held(t.Context()), c, cfg.Space, cfg.Name, io.Discard, true, nil, sessionStartOptions{Override: "new"})
		return err
	}
	if err := start(); !errors.Is(err, failed) {
		t.Fatal(err)
	}
	if stored, err := agentbox.Load(cfg.Space, cfg.Name); err != nil || stored.ID != "" {
		t.Fatal("failed preparation issued an ID", err)
	}
	prepareErr = nil
	if err := start(); err != nil {
		t.Fatal(err)
	}
	if f.recordAtStart == nil || f.recordAtStart.BoxID != "" {
		t.Fatal("ID issued before proof")
	}
	stored, err := agentbox.Load(cfg.Space, cfg.Name)
	if err != nil || stored.ID == "" || stored.SessionDefault() != "unmanaged" || len(stored.AgentExtraArgs) != 0 {
		t.Fatalf("saved declaration after proof: %+v, %v", stored, err)
	}
	rec, ok, err := agentsession.Load(cfg.Space, cfg.Name)
	if err != nil || !ok || rec.BoxID != stored.ID {
		t.Fatalf("record: %+v %v", rec, err)
	}
	last, err := agentsession.LoadLastLaunch(cfg.Space, cfg.Name)
	if err != nil || last == nil || last.BoxID != stored.ID || last.Generation != rec.Launch.Generation || last.Selector != observe.LaunchSelector(rec.Launch.Token) {
		t.Fatalf("association: %+v %v", last, err)
	}
	stopLegacyPi(t, f, c, stored)
	boxes[0].Status = "Exited"
	v, err := readBoxSession(t.Context(), c, cfg.Space, cfg.Name)
	if err != nil || v.Session.LaunchPolicy != "new" || v.Conversation == nil || v.Conversation.Launch == nil {
		t.Fatalf("tracked override lost: %+v, %v", v, err)
	}
}
