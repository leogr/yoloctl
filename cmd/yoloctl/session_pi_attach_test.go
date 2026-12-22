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
		detached      bool
		// late records the exit only after the dial failed: the holder
		// closed its socket and is still recording its exit.
		late bool
	}{
		{name: "recorded validator refusal", refusal: session.PiResumeValidator, command: "yoloctl box recreate coder --space work"},
		{name: "recorded unverified session", refusal: session.PiResumeUnverified, command: "yoloctl box restart coder --space work --agent-session=new"},
		{name: "detached validator refusal", refusal: session.PiResumeValidator, command: "yoloctl box recreate coder --space work", detached: true},
		{name: "detached unverified session", refusal: session.PiResumeUnverified, command: "yoloctl box restart coder --space work --agent-session=new", detached: true},
		{name: "validator refusal recorded after the dial", refusal: session.PiResumeValidator, command: "yoloctl box recreate coder --space work", late: true},
		{name: "unverified session recorded after the dial", refusal: session.PiResumeUnverified, command: "yoloctl box restart coder --space work --agent-session=new", late: true},
		{name: "same status without a refusal"},
		{name: "validator refusal from a different launch", refusal: session.PiResumeValidator, otherToken: true},
		{name: "unverified session from a different launch", refusal: session.PiResumeUnverified, otherToken: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, log := refusalEngine(t, "")
			f := newObserveFixture(t)
			cfg := &agentbox.Config{
				Name: "coder", Space: "work", Agent: "pi", Account: "main", Model: "one/model-a", Effort: "high",
				Image: defaultAgentboxImage, Workdir: agentbox.NewEphemeralWorkdir(),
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
			oldActive, oldRecheck := holderUnitActiveFn, recordedExitRecheck
			t.Cleanup(func() {
				preparePiRecipeFn, prepareSessionPromptFn, sessionStartModeFn = oldPrepare, oldPrompt, oldMode
				startHolderUnitFn, dialSessionVMFn = oldStart, oldDial
				holderUnitActiveFn, recordedExitRecheck = oldActive, oldRecheck
			})
			recordedExitRecheck = 0
			preparePiRecipeFn = func(string, int, int) error { return nil }
			prepareSessionPromptFn = func(context.Context, *container.Client, *agentbox.Config, io.Writer) (agentbox.PromptLaunch, error) {
				return agentbox.PromptLaunch{}, nil
			}
			sessionStartModeFn = func(context.Context, *container.Client, string) (sessionLaunchRun, error) {
				return sessionLaunchRun{mode: startExec}, nil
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
			readVMRecordedExitFn = session.ReadVMRecordedExit
			var launchToken, lateRecord string
			starts, dials := 0, 0
			startHolderUnitFn = func(_ context.Context, _ *container.Client, spec session.UnitSpec) error {
				starts++
				if spec.ModelSelection == nil || *spec.ModelSelection != (session.ModelSelection{Reason: "The saved request is for a new conversation. yoloctl asked the agent to resume the previous conversation."}) || slices.Contains(spec.Argv, "--model") || slices.Contains(spec.Argv, "--thinking") || slices.Contains(spec.Argv, "--provider") {
					t.Fatalf("Pi resume applied fresh settings: %+v %q", spec.ModelSelection, spec.Argv)
				}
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
				if tc.late {
					lateRecord = record
					record = "" // the socket opens; no exit is recorded yet
				}
				return os.WriteFile(pending, []byte(record), 0o600)
			}
			dialed, probes := false, 0
			holderUnitActiveFn = func(context.Context, *container.Client, string) bool {
				if !dialed {
					return false
				}
				// After the failed dial: the holder still runs and now
				// records its exit.
				probes++
				if lateRecord != "" {
					if err := os.WriteFile(os.Getenv("RECORDED_EXIT"), []byte(lateRecord), 0o600); err != nil {
						t.Fatal(err)
					}
					lateRecord = ""
				}
				return true
			}
			dialErr := errors.New("holder socket disappeared")
			dialSessionVMFn = func(_ context.Context, space, name string) (io.ReadWriteCloser, error) {
				dials++
				dialed = true
				record, _, err := agentsession.Load(space, name)
				if err != nil || record == nil || record.Launch == nil || record.Launch.Token != launchToken {
					t.Fatalf("dial did not follow this launch: %+v, %v", record, err)
				}
				wantState := agentsession.StateClosed
				if tc.otherToken || tc.late {
					wantState = agentsession.StateDispatching
				}
				if record.Launch.State != wantState {
					t.Fatalf("launch at dial = %s, want %s", record.Launch.State, wantState)
				}
				return nil, dialErr
			}
			if tc.detached {
				err := startDetachedAgent(held(t.Context()), cfg, io.Discard, true, false, false, sessionStartOptions{})
				var known *agentSessionStartError
				var exit *startupExitError
				if starts != 1 || dials != 0 || !errors.As(err, &known) || classifyError(err) != exitRuntime ||
					!errors.As(err, &exit) || exit.Status != 1 || strings.Count(err.Error(), tc.command) != 1 {
					t.Fatalf("detached Pi refusal lost its cause or repair: starts=%d dials=%d err=%v", starts, dials, err)
				}
				return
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
			if tc.late != (probes == 1) {
				t.Fatalf("holder probes after the dial = %d, late = %v", probes, tc.late)
			}
		})
	}
}

// After a failed dial the recorded exit is read again only while the socket
// is gone and the holder runs: a present socket gets one read, an ended
// holder one last read, and an owned attach setup's fail-safe ends a wait
// nothing else ends.
func TestAwaitRecordedExitAfterDialEnds(t *testing.T) {
	oldRead, oldSocket, oldActive := readVMRecordedExitFn, attachSocketPresentFn, holderUnitActiveFn
	oldRecheck, oldFailSafe := recordedExitRecheck, attachSetupFailSafe
	t.Cleanup(func() {
		readVMRecordedExitFn, attachSocketPresentFn, holderUnitActiveFn = oldRead, oldSocket, oldActive
		recordedExitRecheck, attachSetupFailSafe = oldRecheck, oldFailSafe
	})
	recordedExitRecheck = time.Millisecond
	for _, tc := range []struct {
		name          string
		socket        bool
		active        bool
		owned         bool
		recordOnRead  int // the read that finds the record (0: none)
		reads, probes int // probes: holder unit checks
	}{
		{name: "present socket: another dial failure", socket: true, active: true, reads: 1, probes: 0},
		{name: "ended holder: one last read", active: false, recordOnRead: 2, reads: 2, probes: 1},
		{name: "ended holder without a record", active: false, reads: 2, probes: 1},
		{name: "running holder records late", active: true, recordOnRead: 3, reads: 3, probes: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reads, probes := 0, 0
			readVMRecordedExitFn = func(context.Context, *container.Client, string) (session.Tombstone, bool) {
				reads++
				if tc.recordOnRead != 0 && reads >= tc.recordOnRead {
					return session.Tombstone{ExitCode: 1, ExitedAt: time.Now()}, true
				}
				return session.Tombstone{}, false
			}
			attachSocketPresentFn = func(context.Context, *container.Client, string) bool { return tc.socket }
			holderUnitActiveFn = func(context.Context, *container.Client, string) bool { probes++; return tc.active }
			_, ok := awaitRecordedExitAfterDial(t.Context(), nil, "coder")
			if ok != (tc.recordOnRead != 0) || reads != tc.reads || probes != tc.probes {
				t.Fatalf("ok = %v, reads = %d, probes = %d; want %v, %d, %d", ok, reads, probes, tc.recordOnRead != 0, tc.reads, tc.probes)
			}
		})
	}
	t.Run("owned setup fail-safe", func(t *testing.T) {
		attachSetupFailSafe = 30 * time.Millisecond
		readVMRecordedExitFn = func(context.Context, *container.Client, string) (session.Tombstone, bool) {
			return session.Tombstone{}, false
		}
		attachSocketPresentFn = func(context.Context, *container.Client, string) bool { return false }
		holderUnitActiveFn = func(context.Context, *container.Client, string) bool { return true }
		ctx := context.WithValue(t.Context(), controllerOwnedSetupKey{}, true)
		done := make(chan bool, 1)
		go func() {
			_, ok := awaitRecordedExitAfterDial(ctx, nil, "coder")
			done <- ok
		}()
		select {
		case ok := <-done:
			if ok || ctx.Err() != nil {
				t.Fatalf("ok = %v, caller context %v", ok, ctx.Err())
			}
		case <-time.After(10 * time.Second):
			t.Fatal("the owned setup's wait did not end at its fail-safe")
		}
	})
}

func TestPiManualCommandLeavesArgumentsAlone(t *testing.T) {
	var log strings.Builder
	defer bindCLITestLogger(t, &log)()
	for _, args := range [][]string{
		{"auth"}, {"--agent-dir", "custom path", "auth"}, {"-h"}, {"--help"}, {"auth", "--model", "raw"},
		{"--version"}, {"-v"}, {"--list-models"}, {"--list-models", "opus"}, {"--export", "session.jsonl"},
	} {
		cfg := &agentbox.Config{Name: "coder", Agent: "pi", AgentSession: &agentbox.AgentSession{Default: agentbox.AgentSessionUnmanaged}, AgentExtraArgs: args}
		before, selection, err := resolveSessionArgv(t.Context(), cfg)
		if err != nil || selection != nil {
			t.Fatalf("no request %v: %+v %v", args, selection, err)
		}
		cfg.Model, cfg.Effort = "one/model-a", "high"
		if args[0] == "--version" {
			cfg.Effort = "unsupported" // Pi would warn before printing its version.
		}
		after, selection, err := resolveSessionArgv(t.Context(), cfg)
		if log.Len() != 0 {
			t.Fatalf("Pi command %v unexpected warning %q", args, log.String())
		}
		i := slices.Index(after, "pi")
		if err != nil || i < 0 || !slices.Equal(before, after) || !slices.Equal(after[i+1:], args) || selection == nil || *selection != (session.ModelSelection{Reason: "For this launch, --agent-session=unmanaged was in effect. yoloctl left out the saved model and effort."}) {
			t.Fatalf("Pi command %v changed %q to %q, %+v %v", args, before, after, selection, err)
		}
	}
}

// The same declaration can outlive a pre-flag Pi holder. Its old fallback
// reason stays attributable to that launch, even on a newer controller.
func TestPiModelPreviousDeclarationAndHolder(t *testing.T) {
	client, log := refusalEngine(t, "")
	cfg, err := agentbox.ParseManifest([]byte(`schema_version: 2
name: coder
space: work
agent: pi
account: main
image: yoloctl/agentbox:ubuntu-24.04
model: one/model-a
effort: high
workdir:
    mode: ephemeral
    source: /var/lib/yoloctl/agentboxes/coder
`))
	if err != nil {
		t.Fatal(err)
	}
	const previous = "structured model selection is unavailable for this adapter; using native defaults"
	script := `#!/bin/sh
echo present
echo "started_at: 2026-12-18T10:00:00Z"
echo "holder_pid: 7"
echo "model_selection:"
echo "    reason: ` + previous + `"
`
	if err := os.WriteFile(filepath.Join(filepath.Dir(log), "limactl"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	marker, present, err := session.ProbeVMMarker(t.Context(), client, cfg.Name)
	if err != nil || !present || marker.ModelSelection == nil {
		t.Fatalf("old marker %+v: %v", marker, err)
	}
	result := buildInspectModelResolution(boxstate.Box{Config: cfg, Session: boxstate.SessionInfo{ModelSelection: marker.ModelSelection}})
	if result.RequestedModel != "one/model-a" || result.RequestedEffort != "high" || *result.Launch != (session.ModelSelection{Reason: previous}) || result.Observed != nil {
		t.Fatalf("old launch %+v", result)
	}
	_, next, err := resolveSessionArgv(t.Context(), cfg)
	if err != nil || next == nil || *next != (session.ModelSelection{Source: "pi argv", Provider: "one", Model: "model-a", Effort: "high", Reason: "Model one/model-a is not mapped. yoloctl passed it unchanged."}) {
		t.Fatalf("next launch %+v: %v", next, err)
	}
}
