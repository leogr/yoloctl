package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/account"
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentboximage"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/session"
	"github.com/leogr/yoloctl/pkg/prettylog"
	"github.com/spf13/cobra"
)

// A box start that does not attach (--no-attach, or stdin that is not a
// terminal) must still start an agent box's managed session. Without a
// holder, any listener that depends on the agent's launch has no way to arm
// (bug-listeners-not-armed-new-container). The Cobra command runs through its
// real start path; only the VM transport is substituted, and the holder start
// is observed and ends the run.
func TestStartWithoutAttachStartsAgentSession(t *testing.T) {
	for _, mode := range []string{"--no-attach", "stdin not a terminal"} {
		t.Run(mode, func(t *testing.T) {
			setupAgentStartFixture(t)
			var holders []session.UnitSpec
			reached := swapHolderStart(t, &holders)
			args := []string{"coder", "--space", "default", "--no-autoupdate"}
			if mode == "--no-attach" {
				args = append(args, "--no-attach")
			}
			out := runStartCommand(t, newAgentboxStartCmd(), args)
			if len(holders) != 1 {
				t.Fatalf("box start %s started %d agent sessions, want 1; output=%s", mode, len(holders), out)
			}
			if holders[0].Agentbox != "coder" {
				t.Fatalf("holder started for box %q, want coder", holders[0].Agentbox)
			}
			var startup *agentSessionStartError
			if !errors.As(out.err, &startup) || !errors.Is(out.err, reached) || classifyError(out.err) != exitRuntime ||
				!strings.Contains(out.err.Error(), "Could not start the agent session for box coder. ") {
				t.Fatalf("the session failure did not survive the successful box action: %v; output=%s", out.err, out)
			}
		})
	}
}

// An agentless box keeps its container-only start: a managed workload starts
// again through its own flag, the chat server through chat ensure, and a
// plain shell box has no session to resume.
func TestStartWithoutAttachLeavesAgentlessBoxWithoutSession(t *testing.T) {
	setupExistingStartFixture(t, "none")
	recordStartFixtureStops(t)
	swapBinarySeams(t, false, false, func(context.Context, *container.Client) error { return nil })
	var holders []session.UnitSpec
	_ = swapHolderStart(t, &holders)
	out := runStartCommand(t, newAgentboxStartCmd(), []string{"coder", "--space", "default", "--no-autoupdate", "--no-attach"})
	if out.err != nil {
		t.Fatalf("start: %v; output=%s", out.err, out)
	}
	if len(holders) != 0 {
		t.Fatalf("an agentless box got a session from a start without attach: %+v", holders)
	}
}

// setupAgentStartFixture is the existing-container start fixture for a Codex
// box whose conversation identity is manual, so the start needs no
// conversation record; no holder runs in it.
func setupAgentStartFixture(t *testing.T) string {
	t.Helper()
	return setupAgentStartFixtureFor(t, "codex", "work")
}

func setupAgentStartFixtureFor(t *testing.T, agent, accountName string) string {
	t.Helper()
	calls := setupExistingStartFixtureFor(t, "none", agent, accountName)
	// The box state follows the fixture's container: stopped until the
	// start, running after it.
	started := filepath.Join(filepath.Dir(calls), "started")
	base := newBoxStateResolver
	newBoxStateResolver = func() boxstate.Resolver {
		r := base()
		r.ListContainers = func(context.Context, string) ([]container.Container, error) {
			status := "Exited (0)"
			if _, err := os.Stat(started); err == nil {
				status = "Up"
			}
			return []container.Container{{Name: "coder", Image: "img:desired", Status: status}}, nil
		}
		inspect := r.InspectActual
		r.InspectActual = func(ctx context.Context, cfg *agentbox.Config) (agentbox.ActualState, error) {
			actual, err := inspect(ctx, cfg)
			actual.Mounts = cfg.Mounts
			return actual, err
		}
		return r
	}
	t.Cleanup(func() { newBoxStateResolver = base })
	if err := account.New("default", "work").Save(); err != nil {
		t.Fatal(err)
	}
	fakeNativeAccounts(t)
	cfg, err := agentbox.Load("default", "coder")
	if err != nil {
		t.Fatal(err)
	}
	if agent == "codex" {
		cfg.AgentSession = &agentbox.AgentSession{Resume: agentbox.AgentSessionResumeManual}
	}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	recordStartFixtureStops(t)
	swapBinarySeams(t, false, false, func(context.Context, *container.Client) error { return nil })
	swapAttachSeams(t, false, func(context.Context, *container.Client, string, string, io.Writer, bool, bool) error {
		t.Fatal("a start without attach must not attach")
		return nil
	})
	// The launcher probe runs only in the Linux VM controller; the fixture
	// answers with what it reads for this container on every host.
	oldLauncher := boxLauncherFn
	boxLauncherFn = func(context.Context, *container.Client, string, *container.Details) (agentbox.LauncherSupport, error) {
		return startFixtureLauncher, nil
	}
	t.Cleanup(func() { boxLauncherFn = oldLauncher })
	return filepath.Dir(calls)
}

// startFixtureLauncher is how the Linux launcher reads the start fixture's
// container: an openshell-sandbox command without the native runtime's
// labels or binds is the old upstream runtime.
var startFixtureLauncher = agentbox.LauncherSupport{NeedsRecreate: true, LegacyRuntime: true}

// swapHolderStart records every holder start and fails it with the returned
// cause of a definitive holder refusal.
func swapHolderStart(t *testing.T, holders *[]session.UnitSpec) error {
	t.Helper()
	reached := errors.New("holder start reached")
	old := startHolderUnitFn
	startHolderUnitFn = func(_ context.Context, _ *container.Client, spec session.UnitSpec) error {
		*holders = append(*holders, spec)
		return &holderRefusalError{reached}
	}
	t.Cleanup(func() { startHolderUnitFn = old })
	return reached
}

func writeStartFixtureHolder(dir, token string) error {
	marker := "started_at: 2026-12-10T00:00:00Z\nholder_pid: 41\nlaunch_token: " + token + "\n"
	if err := os.WriteFile(filepath.Join(dir, "active"), []byte(marker), 0o600); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "holder"), nil, 0o600)
}

func TestDetachedUntrackedStartupUsesCompleteEvidence(t *testing.T) {
	lostReply := errors.New("lost holder start reply")
	const exitTime = "exited_at: 2026-12-01T12:04:31Z\n"
	for _, report := range []bool{false, true} {
		for _, tc := range []struct {
			name, record string
			startErr     error
			refused      bool
			wantKnown    string
		}{
			{name: "recorded exit", record: "exit_code: 7\n" + exitTime, wantKnown: "exited with status 7 at 2026-12-01T12:04:31Z"},
			{name: "missing status", record: exitTime},
			{name: "missing time", record: "exit_code: 7\n"},
			{name: "no evidence after socket ready"},
			{name: "lost reply", startErr: lostReply},
			{name: "holder refusal", refused: true, wantKnown: "install coreutils in the image"},
		} {
			t.Run(fmt.Sprintf("%s/report=%t", tc.name, report), func(t *testing.T) {
				dir := setupAgentStartFixture(t)
				if err := os.WriteFile(filepath.Join(dir, "started"), nil, 0o600); err != nil {
					t.Fatal(err)
				}
				cfg, err := agentbox.Load("default", "coder")
				if err != nil {
					t.Fatal(err)
				}
				old := startHolderUnitFn
				t.Cleanup(func() { startHolderUnitFn = old })
				startHolderUnitFn = func(_ context.Context, _ *container.Client, spec session.UnitSpec) error {
					if tc.startErr != nil {
						return tc.startErr
					}
					if tc.refused {
						return os.WriteFile(filepath.Join(dir, "refused"), []byte("reason: no-mkfifo\n"), 0o600)
					}
					if tc.record != "" {
						record := tc.record + "launch_token: " + spec.LaunchToken + "\n"
						if err := os.WriteFile(filepath.Join(dir, "last-exit"), []byte(record), 0o600); err != nil {
							t.Fatal(err)
						}
					}
					return os.WriteFile(filepath.Join(dir, "holder"), nil, 0o600)
				}
				err = startDetachedAgent(held(t.Context()), cfg, io.Discard, true, false, report)
				var known *agentSessionStartError
				if tc.wantKnown != "" {
					if !errors.As(err, &known) || classifyError(err) != exitRuntime || !strings.Contains(err.Error(), tc.wantKnown) {
						t.Fatalf("known failure missing: %v", err)
					}
				} else if !workerEffectsUncertain(err) || errors.As(err, &known) ||
					tc.startErr != nil && !errors.Is(err, tc.startErr) || strings.Contains(err.Error(), "--new-session") {
					t.Fatalf("unresolved startup lost its uncertainty or cause: %v", err)
				}
			})
		}
	}
}

func TestKnownStartupFailureCarriesCauseAndRuntimeStatus(t *testing.T) {
	for _, cause := range []error{asUserError(errors.New("provider credentials expired")), &session.ExitError{Status: 0}} {
		wire, log := captureCLIRecords(t)
		failure := &agentSessionStartError{message: "The agent session for box coder was not launched. " + cause.Error(), cause: cause}
		result := finishMissingBoxWorker(log, failure)
		var stderr bytes.Buffer
		if status := controllerInternalStatus(&stderr, result); status != exitRuntime || stderr.Len() != 0 || !errors.Is(result, cause) {
			t.Fatalf("worker result status=%d stderr=%q error=%v", status, &stderr, result)
		}
		records := readCLIRecords(t, wire)
		if len(records) != 1 {
			t.Fatalf("worker emitted %d startup records", len(records))
		}
		outcome := prettylog.StructureOf(records[0])
		if outcome.Err != failure.Error() || outcome.Remedy != controller.AgentSessionRemedy {
			t.Fatalf("worker lost its typed failure: %+v", records)
		}
		if attrs := outcomeRemedy(errors.Join(failure, errors.New("publication failed"))); len(attrs) != 0 {
			t.Fatalf("unrelated lifecycle failure got the session remedy: %v", attrs)
		}
	}
}

type startCommandResult struct {
	err    error
	output string
}

func (r startCommandResult) String() string { return r.output }

func runStartCommand(t *testing.T, cmd *cobra.Command, args []string) startCommandResult {
	t.Helper()
	var output bytes.Buffer
	t.Cleanup(bindCLITestLogger(t, &output))
	cmd.SetOut(&output)
	cmd.SetErr(&output)
	cmd.SetIn(strings.NewReader(""))
	cmd.SetArgs(args)
	err := cmd.Execute()
	return startCommandResult{err: err, output: output.String()}
}

// The tail of box start, restart and recreate: an agent box gets its session
// without an attach, an attach at a terminal stays the attach, and an
// agentless box keeps the container-only start.
func TestMaybeAutoAttachOrStartSession(t *testing.T) {
	type detached struct{ space, name string }
	for _, tc := range []struct {
		name        string
		agent       string
		tty         bool
		noAttach    bool
		failure     error
		hardFailure bool
		attach      bool
		started     bool
		output      string
	}{
		{name: "agent box, --no-attach", agent: "codex", tty: true, noAttach: true, started: true,
			output: "attach with: yoloctl box attach coder --space staging"},
		{name: "agent box, stdin not a terminal", agent: "codex", started: true,
			output: "attach with: yoloctl box attach coder --space staging"},
		{name: "agent box at a terminal attaches", agent: "codex", tty: true, attach: true},
		{name: "agentless box, --no-attach", agent: "none", noAttach: true},
		{name: "agentless box, stdin not a terminal", agent: "none", output: "attach with: yoloctl box attach coder --space staging"},
		{name: "session setup fails", agent: "codex", noAttach: true, started: true, failure: errors.New("holder refused"),
			output: "The agent session for box coder was not launched. holder refused"},
		{name: "session start fails: the cause's own remedy", agent: "codex", noAttach: true, started: true,
			failure: errors.New("a session is running in box coder; replace its conversation with yoloctl box restart coder --new-session"),
			output:  "The agent session for box coder was not launched. a session is running in box coder; replace its conversation with yoloctl box restart coder --new-session"},
		{name: "stopped run", agent: "codex", noAttach: true, started: true, hardFailure: true,
			failure: &container.StoppedDuringOperation{Box: "coder", Next: "the session start"}},
		{name: "unknown run", agent: "codex", noAttach: true, started: true, hardFailure: true,
			failure: &container.RunUnknown{Box: "coder", Next: "the session start"}},
		{name: "canceled", agent: "codex", noAttach: true, started: true, hardFailure: true, failure: context.Canceled},
		{name: "permission refused", agent: "codex", noAttach: true, started: true, hardFailure: true, failure: os.ErrPermission},
		{name: "operator privileged launch refused", agent: "codex", noAttach: true, started: true, hardFailure: true,
			failure: asUserError(&privilegedLaunchError{space: "staging", box: "coder", reason: "verified run gone"})},
		{name: "early exit with recovery advice", agent: "codex", noAttach: true, started: true,
			failure: errors.Join(&startupExitError{Status: 7, At: time.Date(2026, 12, 15, 8, 0, 0, 0, time.UTC), failed: errors.New("holder exited")}, errors.New("recover with yoloctl box restart coder --new-session")),
			output:  "The session exited with status 7 at 2026-12-15T08:00:00Z during startup."},
		{name: "lost reply", agent: "codex", noAttach: true, started: true, hardFailure: true,
			failure: &controller.OutcomeUnknown{ID: "r", Cause: errors.New("reply lost")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			workdir := t.TempDir()
			saveSpaceForTest(t, "staging", workdir)
			accountName := "none"
			if tc.agent != "none" {
				accountName = "work"
			}
			cfg := &agentbox.Config{Name: "coder", Space: "staging", Agent: tc.agent, Account: accountName, Image: "img:desired",
				Workdir: agentbox.Workdir{Mode: agentbox.WorkdirModeHost, Source: workdir, Canonical: workdir}}
			if err := cfg.Save(); err != nil {
				t.Fatal(err)
			}
			attached := false
			swapAttachSeams(t, tc.tty, func(context.Context, *container.Client, string, string, io.Writer, bool, bool) error {
				attached = true
				return nil
			})
			var starts []detached
			old := startSessionWithoutAttachFn
			startSessionWithoutAttachFn = func(_ context.Context, _ *container.Client, space, name string, _ io.Writer, noAutoupdate, alreadyUpdated bool) error {
				if !noAutoupdate || !alreadyUpdated {
					t.Error("the session start must keep the command's --no-autoupdate and its agent update")
				}
				starts = append(starts, detached{space, name})
				return tc.failure
			}
			t.Cleanup(func() { startSessionWithoutAttachFn = old })
			cmd := &cobra.Command{}
			cmd.SetContext(t.Context())
			var output bytes.Buffer
			t.Cleanup(bindCLITestLogger(t, &output))
			cmd.SetErr(&output)
			cmd.SetIn(strings.NewReader(""))
			err := maybeAutoAttachOrStartSession(cmd, "staging", "coder", tc.noAttach, true, true)
			if attached != tc.attach {
				t.Fatalf("attached = %v, want %v", attached, tc.attach)
			}
			if got := len(starts) == 1 && starts[0] == (detached{"staging", "coder"}); got != tc.started || len(starts) > 1 {
				t.Fatalf("session starts without attach = %+v, want started=%v", starts, tc.started)
			}
			if tc.hardFailure {
				if !errors.Is(err, tc.failure) || output.Len() != 0 {
					t.Fatalf("err = %v, output = %q; want unchanged error %v", err, output.String(), tc.failure)
				}
				return
			}
			if tc.failure != nil {
				var startup *agentSessionStartError
				if !errors.As(err, &startup) || !errors.Is(err, tc.failure) || classifyError(err) != exitRuntime ||
					!strings.Contains(err.Error(), tc.output) || strings.ContainsAny(err.Error(), "\r\n") || strings.Contains(err.Error(), "Check the session with") {
					t.Fatalf("session failure = %v, want the specific cause %q", err, tc.output)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if tc.output == "" && output.Len() != 0 && !tc.attach {
				t.Fatalf("expected no output, got %q", output.String())
			}
			if tc.output != "" && !strings.Contains(output.String(), tc.output) {
				t.Fatalf("output = %q, want %q", output.String(), tc.output)
			}
		})
	}
}

// A recreate sent by a recreation offer leaves the session to the request
// the offer sends next: a resumed session would refuse that request's new
// conversation (box attach --new-session after "yes"). Every other recreate,
// space upgrade's included, starts the agent session.
func TestRecreateOfferLeavesSessionToItsRequest(t *testing.T) {
	for _, follows := range []bool{true, false} {
		t.Run(fmt.Sprintf("session-follows=%v", follows), func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			workdir := t.TempDir()
			saveSpaceForTest(t, "staging", workdir)
			cfg := &agentbox.Config{Name: "coder", Space: "staging", Agent: "codex", Account: "work", Image: "img:desired",
				Workdir: agentbox.Workdir{Mode: agentbox.WorkdirModeHost, Source: workdir, Canonical: workdir}}
			if err := cfg.Save(); err != nil {
				t.Fatal(err)
			}
			swapAttachSeams(t, true, func(context.Context, *container.Client, string, string, io.Writer, bool, bool) error {
				t.Fatal("a recreate without attach must not attach")
				return nil
			})
			starts := 0
			old := startSessionWithoutAttachFn
			startSessionWithoutAttachFn = func(context.Context, *container.Client, string, string, io.Writer, bool, bool) error {
				starts++
				return nil
			}
			t.Cleanup(func() { startSessionWithoutAttachFn = old })
			cmd := newAgentboxRecreateCmd()
			cmd.SetContext(t.Context())
			if follows {
				if err := cmd.Flags().Set(sessionFollowsFlag, "true"); err != nil {
					t.Fatal(err)
				}
			}
			var output bytes.Buffer
			t.Cleanup(bindCLITestLogger(t, &output))
			cmd.SetErr(&output)
			cmd.SetIn(strings.NewReader(""))
			if err := recreateTail(cmd, "staging", "coder", true, true, false); err != nil {
				t.Fatal(err)
			}
			if want := map[bool]int{true: 0, false: 1}[follows]; starts != want {
				t.Fatalf("session starts = %d, want %d; output=%s", starts, want, output.String())
			}
		})
	}
	// The upgrade's own recreate is not an offer: its boxes get their session.
	box := upgradeTestBox("coder", boxstate.RuntimeRunning, boxstate.SessionBuildOther)
	req, err := upgradeRecreateRequest("staging", spaceUpgradeRow{box: box, kind: agentSession, drift: upgradeTestDrift(t, box, boxstate.DriftNeedsRecreate)})
	if err != nil {
		t.Fatal(err)
	}
	if flagTrue(req.Flags, sessionFollowsFlag) || !flagTrue(req.Flags, reportAgentStartupFlag) {
		t.Fatalf("space upgrade's recreate lost its startup report: %+v", req.Flags)
	}
	box = upgradeTestBox("coder", boxstate.RuntimeStopped, boxstate.SessionBuildOther)
	req, err = upgradeRecreateRequest("staging", spaceUpgradeRow{box: box, kind: agentSession, drift: upgradeTestDrift(t, box, boxstate.DriftNeedsRecreate)})
	if err != nil || flagTrue(req.Flags, reportAgentStartupFlag) {
		t.Fatalf("stopped upgrade recreate requested a startup report: %+v, %v", req.Flags, err)
	}
}

func TestDetachedLifecycleStartsAndReusesHolder(t *testing.T) {
	for _, restart := range []bool{false, true} {
		for _, noAttach := range []bool{false, true} {
			t.Run(fmt.Sprintf("restart=%v/no-attach=%v", restart, noAttach), func(t *testing.T) {
				dir := setupAgentStartFixture(t)
				preparations := 0
				active := false
				swapBinarySeams(t, noAttach, false, func(context.Context, *container.Client) error {
					preparations++
					return nil
				})
				holderUnitActiveFn = func(context.Context, *container.Client, string) bool { return active }
				holderStarts := 0
				promptCalls := 0
				oldPrompt := prepareSessionPromptFn
				t.Cleanup(func() { prepareSessionPromptFn = oldPrompt })
				prepareSessionPromptFn = func(_ context.Context, _ *container.Client, _ *agentbox.Config, w io.Writer) (agentbox.PromptLaunch, error) {
					promptCalls++
					_, _ = io.WriteString(w, "fixture overwrite\n")
					return agentbox.PromptLaunch{}, nil
				}
				oldStart := startHolderUnitFn
				t.Cleanup(func() { startHolderUnitFn = oldStart })
				startHolderUnitFn = func(_ context.Context, _ *container.Client, spec session.UnitSpec) error {
					holderStarts++
					active = true
					return writeStartFixtureHolder(dir, spec.LaunchToken)
				}
				cmd := newAgentboxStartCmd()
				if restart {
					cmd = newAgentboxRestartCmd()
				}
				args := []string{"coder", "--space", "default", "--no-autoupdate"}
				if noAttach {
					args = append(args, "--no-attach")
				}
				out := runStartCommand(t, cmd, args)
				if out.err != nil || holderStarts != 1 || preparations != 1 || promptCalls != 1 || strings.Count(out.output, "fixture overwrite") != 1 ||
					!strings.Contains(out.output, "attach with: yoloctl box attach coder --space default") {
					t.Fatalf("holder starts=%d prepares=%d: %v\n%s", holderStarts, preparations, out.err, out.output)
				}
				// A repeated start preserves the same holder. The first
				// attach's ensure also reuses it without another preflight.
				out = runStartCommand(t, newAgentboxStartCmd(), args)
				if out.err != nil {
					t.Fatal(out.err)
				}
				if _, err := ensureAgentSession(t.Context(), container.New("default"), "default", "coder", io.Discard, true, nil, sessionStartOptions{}); err != nil {
					t.Fatal(err)
				}
				if holderStarts != 1 || preparations != 1 || promptCalls != 1 || strings.Contains(out.output, "fixture overwrite") {
					t.Fatalf("holder reuse started %d sessions and prepared %d binaries", holderStarts, preparations)
				}
			})
		}
	}
}

func TestDetachedLifecyclePreflightPrecedesMutation(t *testing.T) {
	for _, newCmd := range []func() *cobra.Command{newAgentboxStartCmd, newAgentboxRestartCmd, newAgentboxRecreateCmd} {
		name := newCmd().Name()
		for _, noAttach := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/no-attach=%v", name, noAttach), func(t *testing.T) {
				dir := setupAgentStartFixture(t)
				stops := recordStartFixtureStops(t)
				denied := errors.New("test preparation refused")
				preparations := 0
				swapBinarySeams(t, noAttach, false, func(context.Context, *container.Client) error {
					preparations++
					return denied
				})
				var holders []session.UnitSpec
				_ = swapHolderStart(t, &holders)
				args := []string{"coder", "--space", "default", "--no-autoupdate"}
				if name == "recreate" {
					args = append(args, "--force")
				}
				if noAttach {
					args = append(args, "--no-attach")
				}
				out := runStartCommand(t, newCmd(), args)
				_, startErr := os.Stat(filepath.Join(dir, "started"))
				if !errors.Is(out.err, denied) || preparations != 1 || !os.IsNotExist(startErr) || len(*stops) != 0 || len(holders) != 0 {
					t.Fatalf("err=%v prepares=%d start=%v teardown=%v holders=%v\n%s", out.err, preparations, startErr, *stops, holders, out.output)
				}
			})
		}
	}
}

func TestDetachedStartBindsAlreadyRunningContainer(t *testing.T) {
	for _, outcome := range []string{"same run", "stopped", "changed start time", "unreadable"} {
		t.Run(outcome, func(t *testing.T) {
			dir := setupAgentStartFixture(t)
			started := filepath.Join(dir, "started")
			if err := os.WriteFile(started, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			var holders []session.UnitSpec
			reached := swapHolderStart(t, &holders)
			oldTail := startSessionWithoutAttachFn
			t.Cleanup(func() { startSessionWithoutAttachFn = oldTail })
			startSessionWithoutAttachFn = func(ctx context.Context, c *container.Client, space, name string, w io.Writer, noAutoupdate, updated bool) error {
				if !container.ExpectedRunsFrom(ctx).Has(name) {
					t.Fatal("start did not bind the run before releasing its box lock")
				}
				switch outcome {
				case "stopped":
					if err := os.Remove(started); err != nil {
						t.Fatal(err)
					}
				case "changed start time", "unreadable":
					path := filepath.Join(dir, "same-running.json")
					raw, err := os.ReadFile(path)
					if err != nil {
						t.Fatal(err)
					}
					if outcome == "unreadable" {
						raw = []byte("invalid inspect reply")
					} else {
						raw = bytes.ReplaceAll(raw, []byte("2026-12-10T00:00:00Z"), []byte("2026-12-10T01:00:00Z"))
					}
					if err := os.WriteFile(path, raw, 0o600); err != nil {
						t.Fatal(err)
					}
				}
				return oldTail(ctx, c, space, name, w, noAutoupdate, updated)
			}
			cmd := newAgentboxStartCmd()
			cmd.SetContext(container.WithExpectedRuns(t.Context()))
			out := runStartCommand(t, cmd, []string{"coder", "--space", "default", "--no-autoupdate", "--no-attach"})
			if outcome == "same run" {
				if !errors.Is(out.err, reached) || classifyError(out.err) != exitRuntime || len(holders) != 1 {
					t.Fatalf("expected one failed launch attempt: %+v, %v\n%s", holders, out.err, out.output)
				}
				return
			}
			var unknown *container.RunUnknown
			if len(holders) != 0 || strings.Contains(out.output, "Could not start the agent session") ||
				(outcome == "unreadable" && !errors.As(out.err, &unknown)) ||
				(outcome != "unreadable" && !stoppedDuring(out.err)) {
				t.Fatalf("launch escaped run check: %+v, %v\n%s", holders, out.err, out.output)
			}
			if outcome == "stopped" {
				if _, err := os.Stat(started); !os.IsNotExist(err) {
					t.Fatalf("the stopped run was started again: %v", err)
				}
			}
		})
	}
}

func TestDirectRecreateStartsAgentOnlyOutsideTheOffer(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		noAttach                 bool
		fromOffer                bool
		legacyRemedy, newSession bool
	}{
		{name: "nonterminal"},
		{name: "no-attach", noAttach: true},
		{name: "inner offer", noAttach: true, fromOffer: true},
		{name: "pre-native remedy", noAttach: true, legacyRemedy: true},
		// The fixture box resumes manually and tracks no conversation.
		{name: "pre-native remedy, untracked new session", noAttach: true, legacyRemedy: true, newSession: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := setupAgentStartFixture(t)
			started := filepath.Join(dir, "started")
			replacement := &chatMemberEventApplier{start: func(context.Context) error {
				return os.WriteFile(started, nil, 0o600)
			}}
			replacements := 0
			previous := directRecreateApplier
			t.Cleanup(func() { directRecreateApplier = previous })
			directRecreateApplier = func(*container.Client, io.Writer) agentbox.Applier {
				replacements++
				return replacement
			}
			preparations := 0
			swapBinarySeams(t, tc.noAttach, false, func(context.Context, *container.Client) error {
				preparations++
				return nil
			})
			holders := 0
			oldHolder := startHolderUnitFn
			t.Cleanup(func() { startHolderUnitFn = oldHolder })
			startHolderUnitFn = func(_ context.Context, _ *container.Client, spec session.UnitSpec) error {
				holders++
				return writeStartFixtureHolder(dir, spec.LaunchToken)
			}
			args := []string{"coder", "--space", "default", "--force", "--no-autoupdate"}
			if tc.noAttach {
				args = append(args, "--no-attach")
			}
			if tc.fromOffer {
				args = append(args, "--"+sessionFollowsFlag)
			}
			if tc.legacyRemedy {
				args = append(args, "--"+legacyRemedyFlag)
			}
			if tc.newSession {
				args = append(args, "--"+legacyNewSessionFlag)
			}
			manifest, err := os.ReadFile(cfgPathForTest(t, "default", "coder"))
			if err != nil {
				t.Fatal(err)
			}
			out := runStartCommand(t, newAgentboxRecreateCmd(), args)
			if tc.newSession {
				after, readErr := os.ReadFile(cfgPathForTest(t, "default", "coder"))
				if !IsUserError(out.err) || out.err.Error() != untrackedNewSession("coder").Error() || holders != 0 || preparations != 0 || replacements != 0 || readErr != nil || !bytes.Equal(after, manifest) {
					t.Fatalf("untracked new session: holders=%d preparations=%d replacements=%d: %v\n%s", holders, preparations, replacements, out.err, out.output)
				}
				if _, err := os.Stat(started); !os.IsNotExist(err) {
					t.Fatalf("the refused remedy replaced the box: %v", err)
				}
				return
			}
			want := 1
			if tc.fromOffer {
				want = 0
			}
			if out.err != nil || replacements != 1 || preparations != want || holders != want {
				t.Fatalf("replacements=%d preparations=%d holders=%d: %v\n%s", replacements, preparations, holders, out.err, out.output)
			}
		})
	}
}

func TestAgentDetachedLifecycleHelp(t *testing.T) {
	for _, c := range []*cobra.Command{newAgentboxStartCmd(), newAgentboxRestartCmd(), newAgentboxRecreateCmd()} {
		if !strings.Contains(c.Long, "On an agent box, this command tries to start the agent session if needed, even without a terminal.") ||
			c.Flag("no-attach").Usage != "Skip attaching to the box. Still try to start its agent session if needed." {
			t.Errorf("%s help does not describe the detached agent session", c.Name())
		}
	}
	for _, c := range []*cobra.Command{newAgentboxReconcileCmd(), newAgentboxRecreateCmd()} {
		if !strings.Contains(c.Long, "When reconcile creates or replaces an agent container, including with --rebuild, it also requests the agent session without attaching.") {
			t.Errorf("%s help does not give the start command after reconcile", c.Name())
		}
	}
}

func TestReplacementWithoutSessionCanBeFollowedByExplicitStart(t *testing.T) {
	for _, route := range []string{"reconcile", "rebuild"} {
		t.Run(route, func(t *testing.T) {
			dir := setupAgentStartFixture(t)
			cfg, err := agentbox.Load("default", "coder")
			if err != nil {
				t.Fatal(err)
			}
			replacements, connections, holders := 0, 0, 0
			replacement := &chatMemberEventApplier{start: func(context.Context) error {
				replacements++
				return os.WriteFile(filepath.Join(dir, "started"), nil, 0o600)
			}}
			oldConnect, oldHolder := connectStartedChatParticipantFn, startHolderUnitFn
			oldRuntime, oldPreflight := managedReconcileRuntime, preflightManagedReconcile
			t.Cleanup(func() {
				connectStartedChatParticipantFn, startHolderUnitFn = oldConnect, oldHolder
				managedReconcileRuntime, preflightManagedReconcile = oldRuntime, oldPreflight
			})
			connectStartedChatParticipantFn = func(context.Context, *agentbox.Config, io.Writer) { connections++ }
			startHolderUnitFn = func(_ context.Context, _ *container.Client, spec session.UnitSpec) error {
				holders++
				return writeStartFixtureHolder(dir, spec.LaunchToken)
			}
			actual := agentbox.ActualState{Exists: true, Image: "img:old"}
			managedReconcileRuntime = func(*container.Client, io.Writer) (agentbox.StateInspector, agentbox.Applier) {
				return fixedInspector{state: &actual}, replacement
			}
			preflightManagedReconcile = func(context.Context, *container.Client, *agentbox.Config) (func(bool) error, error) {
				return func(bool) error { return nil }, nil
			}
			ctx := held(t.Context())
			client := container.New(cfg.Space)
			lock, lockErr := agentsession.LockBox(cfg.Space, cfg.Name)
			if lockErr != nil {
				t.Fatal(lockErr)
			}
			if route == "rebuild" {
				ctx = agentboximage.WithPreparedImage(ctx, func(context.Context, agentboximage.PreparedContext) (agentboximage.RuntimeImage, bool, error) {
					return agentboximage.RuntimeImage{Reference: cfg.Image}, true, nil
				})
				_, err = runRebuild(ctx, lock, io.Discard, client, cfg, agentbox.LiveInspector{Client: client}, replacement, nil)
			} else {
				_, err = reconcileManaged(ctx, lock, client, cfg, io.Discard)
			}
			lock.Release()
			if err != nil || replacements != 1 || connections != 1 || holders != 0 {
				t.Fatalf("replacement=%d connect=%d holders=%d: %v", replacements, connections, holders, err)
			}
			out := runStartCommand(t, newAgentboxStartCmd(), []string{cfg.Name, "--space", cfg.Space, "--no-attach", "--no-autoupdate"})
			if out.err != nil || replacements != 1 || connections != 1 || holders != 1 {
				t.Fatalf("explicit start: replacement=%d connect=%d holders=%d: %v\n%s", replacements, connections, holders, out.err, out.output)
			}
		})
	}
}

func TestPublicReconcileStartsOnlyAfterSuccessfulAgentAllocation(t *testing.T) {
	for _, mode := range []string{"create", "recreate", "preflight fails", "allocation fails", "agentless"} {
		t.Run(mode, func(t *testing.T) {
			setupAgentStartFixture(t)
			cfg, err := agentbox.Load("default", "coder")
			if err != nil {
				t.Fatal(err)
			}
			if mode == "agentless" {
				cfg.Agent, cfg.Account, cfg.AgentSession = "none", "none", nil
				if err := cfg.Save(); err != nil {
					t.Fatal(err)
				}
			}
			var steps []string
			failure := errors.New("fixture failure")
			swapBinarySeams(t, false, false, func(context.Context, *container.Client) error {
				steps = append(steps, "preflight")
				if mode == "preflight fails" {
					return failure
				}
				return nil
			})
			oldRuntime, oldPreflight := managedReconcileRuntime, preflightManagedReconcile
			oldConnect, oldStart := connectStartedChatParticipantFn, startSessionWithoutAttachFn
			t.Cleanup(func() {
				managedReconcileRuntime, preflightManagedReconcile = oldRuntime, oldPreflight
				connectStartedChatParticipantFn, startSessionWithoutAttachFn = oldConnect, oldStart
			})
			preflightManagedReconcile = func(context.Context, *container.Client, *agentbox.Config) (func(bool) error, error) {
				return nil, nil
			}
			managedReconcileRuntime = func(*container.Client, io.Writer) (agentbox.StateInspector, agentbox.Applier) {
				prior := agentbox.ActualState{Exists: mode != "create", Image: "img:old"}
				return fixedInspector{state: &prior}, &chatMemberEventApplier{start: func(context.Context) error {
					steps = append(steps, "allocation")
					if mode == "allocation fails" {
						return failure
					}
					return nil
				}}
			}
			connectStartedChatParticipantFn = func(context.Context, *agentbox.Config, io.Writer) { steps = append(steps, "connect") }
			startSessionWithoutAttachFn = func(ctx context.Context, _ *container.Client, space, box string, _ io.Writer, noAutoupdate, _ bool) error {
				steps = append(steps, "session")
				if !spaceOperationHeld(ctx) || ctx.Value(preparedSessionBinaryKey{}) != space || !noAutoupdate {
					t.Fatalf("reconcile lost its operation, preflight or update selection")
				}
				lock, err := agentsession.LockBox(space, box)
				if err != nil {
					return err
				}
				lock.Release()
				return nil
			}
			err = runReconcile(held(t.Context()), io.Discard, io.Discard, cfg.Space, cfg.Name, false, false)
			want := "preflight allocation connect session"
			switch mode {
			case "preflight fails":
				want = "preflight"
			case "allocation fails":
				want = "preflight allocation"
			case "agentless":
				want = "allocation connect"
			}
			if strings.Join(steps, " ") != want || (err != nil) != strings.HasSuffix(mode, "fails") || err != nil && !errors.Is(err, failure) {
				t.Fatalf("steps=%v error=%v, want %s", steps, err, want)
			}
		})
	}
}

func TestEndpointRestartLeavesPreparationAndLaunchToSessionSetup(t *testing.T) {
	setupAgentStartFixture(t)
	swapBinarySeams(t, false, false, func(context.Context, *container.Client) error {
		t.Fatal("endpoint restart repeated session binary preparation")
		return nil
	})
	var holders []session.UnitSpec
	_ = swapHolderStart(t, &holders)
	if err := restartForMainSession(t.Context(), container.New("default"), "default", "coder", io.Discard); err != nil {
		t.Fatal(err)
	}
	if len(holders) != 0 {
		t.Fatalf("endpoint restart launched another session: %+v", holders)
	}
}

func TestDetachedStartUsesOperatorSessionGuard(t *testing.T) {
	setupAgentStartFixture(t)
	principal := controller.Principal{Box: "operator", Incarnation: "tested"}
	oldGuard := operatorManagedServerTargetFn
	t.Cleanup(func() { operatorManagedServerTargetFn = oldGuard })
	guards := 0
	operatorManagedServerTargetFn = func(ctx context.Context, space, name string) (bool, error) {
		guards++
		if currentControllerPrincipal(ctx) != principal || space != "default" || name != "coder" {
			t.Fatal("operator guard lost the selected principal or target")
		}
		return false, nil
	}
	var holders []session.UnitSpec
	reached := swapHolderStart(t, &holders)
	cmd := newAgentboxStartCmd()
	cmd.SetContext(withControllerPrincipal(t.Context(), principal))
	out := runStartCommand(t, cmd, []string{"coder", "--space", "default", "--no-autoupdate", "--no-attach"})
	if !errors.Is(out.err, reached) || classifyError(out.err) != exitRuntime || len(holders) != 1 || guards != 2 {
		t.Fatalf("operator guard calls=%d holders=%d: %v\n%s", guards, len(holders), out.err, out.output)
	}
}

func TestDetachedStartReportsRunReadFailureDuringPromptPreparation(t *testing.T) {
	dir := setupAgentStartFixture(t)
	started := filepath.Join(dir, "started")
	if err := os.WriteFile(started, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var holders []session.UnitSpec
	_ = swapHolderStart(t, &holders)
	promptReads := 0
	oldPrepare := prepareSessionPromptFn
	t.Cleanup(func() { prepareSessionPromptFn = oldPrepare })
	prepareSessionPromptFn = func(ctx context.Context, client *container.Client, cfg *agentbox.Config, errw io.Writer) (agentbox.PromptLaunch, error) {
		if !container.ExpectedRunsFrom(ctx).Has(cfg.Name) {
			t.Fatal("prompt preparation ran without the previously bound container")
		}
		promptReads++
		if err := os.WriteFile(filepath.Join(dir, "same-running.json"), []byte("malformed inspect reply"), 0o600); err != nil {
			t.Fatal(err)
		}
		return prepareSessionPrompt(ctx, client, cfg, errw)
	}
	cmd := newAgentboxStartCmd()
	cmd.SetContext(container.WithExpectedRuns(t.Context()))
	out := runStartCommand(t, cmd, []string{"coder", "--space", "default", "--no-autoupdate", "--no-attach"})
	var unknown *container.RunUnknown
	if promptReads != 1 || len(holders) != 0 || !errors.As(out.err, &unknown) ||
		!strings.Contains(out.err.Error(), "parse inspect coder") || strings.Contains(out.output, "Could not start the agent session") {
		t.Fatalf("prompt read lost the run error: reads=%d holders=%d error=%v\n%s", promptReads, len(holders), out.err, out.output)
	}
}

func TestEndpointRestartChecksBoundRunBeforeStop(t *testing.T) {
	dir := setupAgentStartFixture(t)
	started := filepath.Join(dir, "started")
	if err := os.WriteFile(started, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx := container.WithExpectedRuns(t.Context())
	client := container.New("default")
	calls := filepath.Join(dir, "calls")
	if err := checkBoundSessionRun(ctx, client, "coder", "the restart's stop"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(calls); !os.IsNotExist(err) {
		t.Fatalf("unbound check read the container: %v", err)
	}
	if err := bindExpectedSessionRun(ctx, client, "coder"); err != nil {
		t.Fatal(err)
	}

	engine := filepath.Join(dir, "limactl")
	script, err := os.ReadFile(engine)
	if err != nil {
		t.Fatal(err)
	}
	// Return the real fixture policy, then break the next run inspection.
	old := []byte(`cat "$START_TEST_FIXTURE/policy.yaml" ;;`)
	replacement := []byte(`cat "$START_TEST_FIXTURE/policy.yaml"
    printf 'malformed inspect reply' > "$START_TEST_FIXTURE/same-running.json" ;;`)
	if !bytes.Contains(script, old) {
		t.Fatal("fixture has no policy read")
	}
	if err := os.WriteFile(engine, bytes.Replace(script, old, replacement, 1), 0o700); err != nil {
		t.Fatal(err)
	}
	stops := recordStartFixtureStops(t)
	err = restartForMainSession(ctx, client, "default", "coder", io.Discard)
	var unknown *container.RunUnknown
	if !errors.As(err, &unknown) || unknown.Next != "the restart's stop" ||
		!strings.Contains(err.Error(), "parse inspect coder") || len(*stops) != 0 {
		t.Fatalf("unexpected stop after unverified run: stops=%v, error=%v", *stops, err)
	}
}

func TestEndpointRestartReturnsStopLookupFailure(t *testing.T) {
	dir := setupAgentStartFixture(t)
	if err := os.WriteFile(filepath.Join(dir, "started"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// The idle check sees the same running box twice. Only the stop's
	// lookup fails. A start would see that unchanged run and succeed.
	boxLauncherFn = func(context.Context, *container.Client, string, *container.Details) (agentbox.LauncherSupport, error) {
		return agentbox.LauncherSupport{NeedsRestart: true}, nil
	}
	oldCount, oldStop := otherContainerProcessesFn, lifecycleTryNativeStop
	t.Cleanup(func() { otherContainerProcessesFn, lifecycleTryNativeStop = oldCount, oldStop })
	otherContainerProcessesFn = func(int) (int, error) { return 0, nil }
	failure := fmt.Errorf("inspect coder: %w (snapshot not found)", exec.Command("sh", "-c", "exit 1").Run())
	stops := 0
	lifecycleTryNativeStop = func(context.Context, *container.Client, string, bool) (bool, *agentbox.NativeRetirement, error) {
		stops++
		return false, nil, failure
	}
	_, err := restartPrivilegedForMainSession(t.Context(), container.New("default"), "default", "coder", io.Discard)
	if stops != 1 || !errors.Is(err, failure) {
		t.Fatalf("stop lookups=%d, error=%v, want the original lookup failure", stops, err)
	}
}

func TestDetachedStartReturnsImplicitEndpointRestartFailure(t *testing.T) {
	dir := setupAgentStartFixture(t)
	if err := os.WriteFile(filepath.Join(dir, "started"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	stopErr := errors.New("native stop did not establish the running container")
	old := restartPrivilegedForMainSessionFn
	t.Cleanup(func() { restartPrivilegedForMainSessionFn = old })
	restartPrivilegedForMainSessionFn = func(context.Context, *container.Client, string, string, io.Writer) (bool, error) {
		return true, stopErr
	}
	var holders []session.UnitSpec
	_ = swapHolderStart(t, &holders)
	cmd := newAgentboxStartCmd()
	cmd.SetContext(container.WithExpectedRuns(t.Context()))
	out := runStartCommand(t, cmd, []string{"coder", "--space", "default", "--no-autoupdate", "--no-attach"})
	if !errors.Is(out.err, stopErr) || len(holders) != 0 || strings.Contains(out.output, "Could not start the agent session") {
		t.Fatalf("endpoint restart failure became a session-step failure: holders=%d, error=%v\n%s", len(holders), out.err, out.output)
	}
}

func cfgPathForTest(t *testing.T, space, name string) string {
	t.Helper()
	cfg, err := agentbox.Load(space, name)
	if err != nil {
		t.Fatal(err)
	}
	return cfg.Path()
}

func TestFreshRestartRefusesUntrackedBeforeStopping(t *testing.T) {
	for _, tc := range []struct {
		agent, account string
		extra          []string
	}{
		{"codex", "work", nil}, // explicit manual
		{"pi", "work", []string{"--no-session"}},
		{"opencode", "work", []string{"--port", "4097"}},
		{"none", "none", nil},
	} {
		for _, terminal := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/terminal=%t", tc.agent, terminal), func(t *testing.T) {
				dir := setupAgentStartFixtureFor(t, tc.agent, tc.account)
				cfg, err := agentbox.Load("default", "coder")
				if err != nil {
					t.Fatal(err)
				}
				cfg.AgentExtraArgs = tc.extra
				if err := cfg.Save(); err != nil {
					t.Fatal(err)
				}
				started := filepath.Join(dir, "started")
				if err := os.WriteFile(started, []byte("original"), 0600); err != nil {
					t.Fatal(err)
				}
				stops := recordStartFixtureStops(t)
				var holders []session.UnitSpec
				_ = swapHolderStart(t, &holders)
				swapBinarySeams(t, terminal, true, func(context.Context, *container.Client) error {
					t.Fatal("prepared a binary before rejecting an unsupported fresh restart")
					return nil
				})
				args := []string{"coder", "--space", "default", "--no-autoupdate", "--new-session"}
				if !terminal {
					args = append(args, "--no-attach")
				}
				out := runStartCommand(t, newAgentboxRestartCmd(), args)
				run, err := os.ReadFile(started)
				if out.err == nil || out.err.Error() != untrackedNewSession("coder").Error() || err != nil || string(run) != "original" || len(*stops) != 0 || len(holders) != 0 {
					t.Fatalf("err=%v, run=%q (%v), stops=%v, starts=%d\n%s", out.err, run, err, *stops, len(holders), out.output)
				}
			})
		}
	}
}

func TestFreshRestartPreflightKeepsRestartPaths(t *testing.T) {
	for _, fresh := range []bool{false, true} {
		t.Run(fmt.Sprintf("fresh=%t", fresh), func(t *testing.T) {
			setupAgentStartFixture(t)
			args := []string{"coder", "--space", "default", "--no-autoupdate", "--no-attach"}
			if fresh {
				cfg, err := agentbox.Load("default", "coder")
				if err != nil {
					t.Fatal(err)
				}
				cfg.AgentSession = nil
				if err := cfg.Save(); err != nil {
					t.Fatal(err)
				}
				args = append(args, "--new-session")
			}
			stops := recordStartFixtureStops(t)
			starts := 0
			old := startSessionWithoutAttachFn
			t.Cleanup(func() { startSessionWithoutAttachFn = old })
			startSessionWithoutAttachFn = func(context.Context, *container.Client, string, string, io.Writer, bool, bool) error {
				starts++
				return nil
			}
			out := runStartCommand(t, newAgentboxRestartCmd(), args)
			if out.err != nil || len(*stops) == 0 || starts != 1 {
				t.Fatalf("got %v stops=%v starts=%d", out.err, *stops, starts)
			}
		})
	}
	t.Run("pre-native", func(t *testing.T) {
		path, stops := legacyStartFixtureWithDrift(t, "before start", true, nil)
		out := runStartCommand(t, newAgentboxRestartCmd(), []string{"coder", "--space", "default", "--no-attach", "--no-autoupdate", "--new-session"})
		if out.err == nil || out.err.Error() != legacyRemedy || strings.Join(*stops, ",") != "holder,ports,container,session,netns" {
			t.Fatalf("err=%v, stops=%v", out.err, *stops)
		}
		assertNoLegacyRun(t, readCalls(t, path))
	})
}
