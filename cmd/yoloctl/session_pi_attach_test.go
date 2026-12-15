package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/agentsession/observe"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/session"
	vmhost "github.com/leogr/yoloctl/internal/vm"
)

func TestPiResumeRefusalAfterAttachSocketWasReady(t *testing.T) {
	for _, tc := range []struct {
		name, command string
		refusal       session.PiResumeRefusal
		otherToken    bool
	}{
		{name: "recorded validator refusal", refusal: session.PiResumeValidator, command: "yoloctl box recreate coder --space work"},
		{name: "recorded unverified session", refusal: session.PiResumeUnverified, command: "yoloctl box restart coder --space work --new-session"},
		{name: "same status without a refusal"},
		{name: "validator refusal from a different launch", refusal: session.PiResumeValidator, otherToken: true},
		{name: "unverified session from a different launch", refusal: session.PiResumeUnverified, otherToken: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, log := refusalEngine(t, "")
			f := newObserveFixture(t)
			cfg := &agentbox.Config{
				Name: "coder", Space: "work", Agent: "pi", Account: "main",
				Image: defaultAgentboxImage, Workdir: agentbox.NewEphemeralWorkdir("coder"),
			}
			if err := cfg.Save(); err != nil {
				t.Fatal(err)
			}
			withCompletionResolver(t, []container.Container{{Name: cfg.Name, Image: cfg.Image, Status: "Up"}})
			resolver := newBoxStateResolver()
			resolver.ListSpaces = func(context.Context) ([]vmhost.Instance, error) {
				return []vmhost.Instance{{Name: cfg.Space, Status: "Running"}}, nil
			}
			newBoxStateResolver = func() boxstate.Resolver { return resolver }
			swapBinarySeams(t, true, false, func(context.Context, *container.Client) error { return nil })
			oldPrepare, oldPrompt, oldMode := preparePiRecipeFn, prepareSessionPromptFn, sessionStartModeFn
			oldStart, oldDial := startHolderUnitFn, dialSessionVMFn
			t.Cleanup(func() {
				preparePiRecipeFn, prepareSessionPromptFn, sessionStartModeFn = oldPrepare, oldPrompt, oldMode
				startHolderUnitFn, dialSessionVMFn = oldStart, oldDial
			})
			preparePiRecipeFn = func(string, int, int) error { return nil }
			prepareSessionPromptFn = func(context.Context, *container.Client, *agentbox.Config) (agentbox.TeamLaunch, error) {
				return agentbox.TeamLaunch{}, nil
			}
			sessionStartModeFn = func(context.Context, *container.Client, string) (sessionStartMode, session.RunIdentity, agentbox.HostPrograms, error) {
				return startExec, session.RunIdentity{}, agentbox.HostPrograms{}, nil
			}
			if _, err := f.planObserved(cfg, sessionStartOptions{}); err != nil {
				t.Fatal(err)
			}
			const id = "0f8fad5b-d9cb-469f-a165-70867728950e"
			f.reports[1] = []observe.Observation{{Offset: 10, Event: "SessionStart", SessionID: id, Source: "startup"}}
			f.exit(cfg.Name, 0)
			f.noteExit(cfg)
			readVMTombstoneFn = session.ReadVMTombstone

			// The check sees the socket, then the holder exits before the dial.
			// Publish last-exit before settlement reads it.
			pending := filepath.Join(filepath.Dir(log), "exit-after-socket-check")
			t.Setenv("PENDING_EXIT", pending)
			t.Setenv("RECORDED_EXIT", filepath.Join(filepath.Dir(log), "last-exit"))
			script := `#!/bin/sh
case "$*" in
 *'sudo test -S '*) mv "$PENDING_EXIT" "$RECORDED_EXIT" ;;
 *'sudo cat '*/last-exit) cat "$RECORDED_EXIT" ;;
 *'sudo rm -f '*/refused) exit 0 ;;
 *) exit 97 ;;
esac
`
			if err := os.WriteFile(filepath.Join(filepath.Dir(log), "limactl"), []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
			var launchToken string
			starts, dials := 0, 0
			startHolderUnitFn = func(_ context.Context, _ *container.Client, spec session.UnitSpec) error {
				starts++
				if spec.PiResumeSpace != cfg.Space || !strings.Contains(strings.Join(spec.Argv, " "), "--session "+id) {
					t.Fatalf("holder is not a scoped Pi resume: %+v", spec)
				}
				launchToken = spec.LaunchToken
				token := launchToken
				if tc.otherToken {
					token = startupToken
				}
				record := tombstoneRecord("1", token)
				if tc.refusal != "" {
					record += "pi_resume_refusal: " + string(tc.refusal) + "\n"
				}
				return os.WriteFile(pending, []byte(record), 0o600)
			}
			dialErr := errors.New("holder socket disappeared")
			dialSessionVMFn = func(_ context.Context, space, name string) (io.ReadWriteCloser, error) {
				dials++
				record, _, err := agentsession.Load(space, name)
				if err != nil || record == nil || record.Launch == nil || record.Launch.Token != launchToken {
					t.Fatalf("dial did not follow this launch: %+v, %v", record, err)
				}
				wantState := agentsession.StateClosed
				if tc.otherToken {
					wantState = agentsession.StateUncertain
				}
				if record.Launch.State != wantState {
					t.Fatalf("launch at dial = %s, want %s", record.Launch.State, wantState)
				}
				return nil, dialErr
			}
			err := ensureAndAttachSession(held(t.Context()), c, cfg.Space, cfg.Name, io.Discard, true, false, sessionStartOptions{})
			if starts != 1 || dials != 1 {
				t.Fatalf("starts = %d, dials = %d, err = %v", starts, dials, err)
			}
			if tc.command != "" {
				if err == nil || classifyError(err) != 1 || strings.Count(err.Error(), tc.command) != 1 ||
					strings.Count(f.notices.String(), "before the attach connected") != 1 {
					t.Fatalf("recorded refusal lost its status or scoped remedy: %v, %q", err, f.notices.String())
				}
			} else if !errors.Is(err, dialErr) || strings.Contains(err.Error(), "yoloctl box ") {
				t.Fatalf("expected the original dial error, got %v", err)
			}
		})
	}
}
