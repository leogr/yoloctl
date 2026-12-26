package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/termio"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/leogr/yoloctl/pkg/prettylog"
	"github.com/spf13/cobra"
)

const legacyRemedy = "Box coder predates the native runtime and cannot be started or restarted. It is stopped. Recreate it to continue: yoloctl box recreate coder --space default."

// legacyStartFixture is the existing-start fixture (a pre-native confined
// container) with the production native preparation, so the actual route
// classification decides. running starts it as a running container; the
// shared stop's container leg stops it unless stop is given.
func legacyStartFixture(t *testing.T, running bool, stop func() error) (calls string, stops *[]string) {
	return legacyStartFixtureWithDrift(t, "none", running, stop)
}

// legacyStartFixtureWithDrift is legacyStartFixture whose declaration also
// requires recreation when drift is "before start" (image img:old -> img:desired).
func legacyStartFixtureWithDrift(t *testing.T, drift string, running bool, stop func() error) (calls string, stops *[]string) {
	t.Helper()
	calls = setupExistingStartFixture(t, drift)
	prepareNativeExistingStart, legacyRuntimeFirst = actualPrepareNativeExistingStart, actualLegacyRuntimeFirst
	dir := filepath.Dir(calls)
	if running {
		if err := os.WriteFile(filepath.Join(dir, "started"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		// Listed as running too while it runs.
		script, err := os.ReadFile(filepath.Join(dir, "limactl"))
		if err != nil {
			t.Fatal(err)
		}
		listed := strings.Replace(string(script), `printf '{"Names":"coder","Status":"Exited (0)"}\n'`, `if [ -f "$START_TEST_FIXTURE/started" ]; then printf '{"Names":"coder","Status":"Up"}\n'; else printf '{"Names":"coder","Status":"Exited (0)"}\n'; fi`, 1)
		if listed == string(script) {
			t.Fatal("fixture listing not found")
		}
		if err := os.WriteFile(filepath.Join(dir, "limactl"), []byte(listed), 0o700); err != nil {
			t.Fatal(err)
		}
		withCompletionResolver(t, []container.Container{{Name: "coder", Image: "img:desired", Status: "Up"}})
	}
	stops = recordStartFixtureStops(t)
	lifecycleStopAgentboxContainer = func(context.Context, *container.Client, string) error {
		*stops = append(*stops, "container")
		if stop != nil {
			return stop()
		}
		return os.Remove(filepath.Join(dir, "started"))
	}
	return calls, stops
}

func readCalls(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(raw)
}

// No legacy policy write, engine start, retired-binary read, socket setup or
// native launch: the refusal is the only outcome of a new run.
func assertNoLegacyRun(t *testing.T, calls string) {
	t.Helper()
	for _, forbidden := range []string{"nerdctl start", "nerdctl run", "nerdctl rm", "sudo tee", "binary=/opt/openshell/bin/openshell-sandbox", "sudo mkdir -p /run"} {
		if strings.Contains(calls, forbidden) {
			t.Fatalf("a pre-native box ran %q:\n%s", forbidden, calls)
		}
	}
}

// Regression 3: a running pre-native box's restart (its policy unchanged)
// stops the exact run through the shared session-aware stop, then refuses with
// the recreation remedy. Regression 4: a stopped one's start is refused before
// any effect and nothing is stopped.
func TestPreNativeBoxIsStoppedAndRefusedNeverStarted(t *testing.T) {
	for _, tc := range []struct {
		operation string
		running   bool
		stops     []string
	}{
		{"restart", true, []string{"holder", "ports", "container", "session", "netns"}},
		{"start", false, nil},
		{"restart", false, nil},
		{"start", true, nil}, // already running: a no-op, nothing stopped
	} {
		t.Run(tc.operation+map[bool]string{true: "/running", false: "/stopped"}[tc.running], func(t *testing.T) {
			callsPath, stops := legacyStartFixture(t, tc.running, nil)
			cmd := newAgentboxStartCmd()
			if tc.operation == "restart" {
				cmd = newAgentboxRestartCmd()
			}
			var output bytes.Buffer
			cmd.SetOut(&output)
			cmd.SetErr(&output)
			cmd.SetArgs([]string{"coder", "--space", "default", "--no-attach", "--no-autoupdate"})
			err := cmd.Execute()
			var legacy *agentbox.LegacyRuntimeError
			if tc.operation == "start" && tc.running {
				if err != nil {
					t.Fatalf("a running pre-native box's start is a no-op: %v", err)
				}
			} else if err == nil || err.Error() != legacyRemedy || !errors.As(err, &legacy) || legacy.Box != "coder" {
				t.Fatalf("got %v, want the stopped remedy", err)
			}
			assertNoLegacyRun(t, readCalls(t, callsPath))
			if !slices.Equal(*stops, tc.stops) {
				t.Fatalf("stops %v, want %v", *stops, tc.stops)
			}
		})
	}
}

// Regression 3: a stop that fails, or that a read cannot confirm, is reported
// as such: never "It is stopped", so no recreation is offered after it.
func TestPreNativeRefusalNeverClaimsAnUnconfirmedStop(t *testing.T) {
	for _, tc := range []struct {
		name string
		stop func() error
		want string
	}{
		{"failed stop", func() error { return errors.New("engine refused") }, "Stopping it failed"},
		{"stop left it running", func() error { return nil }, "It is still running after its stop."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			callsPath, _ := legacyStartFixture(t, true, tc.stop)
			cmd := newAgentboxRestartCmd()
			cmd.SetOut(io.Discard)
			cmd.SetErr(io.Discard)
			cmd.SetArgs([]string{"coder", "--space", "default", "--no-attach", "--no-autoupdate"})
			err := cmd.Execute()
			var legacy *agentbox.LegacyRuntimeError
			if err == nil || !errors.As(err, &legacy) || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "It is stopped") || strings.Contains(err.Error(), "Recreate it to continue") {
				t.Fatalf("got %v", err)
			}
			assertNoLegacyRun(t, readCalls(t, callsPath))
		})
	}
}

// Only the typed legacy refusal turns into a stop: any other preflight error
// is returned unchanged and nothing is read or stopped.
func TestOtherRefusalsAreNotTurnedIntoStops(t *testing.T) {
	callsPath, stops := legacyStartFixture(t, true, nil)
	cause := errors.New("native policy qualification failed")
	got := refuseLegacyRun(t.Context(), container.New("default"), "default", "coder", io.Discard, cause, legacyPolicyApply)
	if got != cause || len(*stops) != 0 || readCalls(t, callsPath) != "" {
		t.Fatal("a non-legacy refusal stopped or read the box", got, *stops)
	}
}

// Regression 3, policy apply: the saved policy stays saved; a running
// pre-native box ends its session (recorded), is stopped and refused, and its
// policy is never written or launched.
func TestPolicyApplyStopsAndRefusesAPreNativeBox(t *testing.T) {
	callsPath, stops := legacyStartFixture(t, true, nil)
	cfg, err := agentbox.Load("default", "coder")
	if err != nil {
		t.Fatal(err)
	}
	client := container.NewWithOutput(cfg.Space, io.Discard, io.Discard)
	var ended []string
	a := managedApplier{
		inner:  agentbox.LiveApplier{Client: client},
		client: client,
		notice: io.Discard,
		cleanup: func(context.Context, *agentbox.Config) (bool, error) {
			*stops = append(*stops, "session-end")
			return true, nil
		},
		onSessionEnded: func(detail string) error { ended = append(ended, detail); return nil },
	}
	err = a.Restart(t.Context(), cfg, []byte("saved B"))
	want := legacyRemedy + " The saved policy was not reverted."
	if err == nil || err.Error() != want {
		t.Fatalf("got %v, want %q", err, want)
	}
	if !slices.Equal(*stops, []string{"session-end", "holder", "ports", "container", "session", "netns"}) || !slices.Equal(ended, []string{sessionEndedByLegacyRefusal}) {
		t.Fatal("session end/stop order", *stops, ended)
	}
	assertNoLegacyRun(t, readCalls(t, callsPath))
}

// Regression 5: the confirmation is asked only of a person, only after a read
// shows the box pre-native and stopped. Default No, EOF and every other case
// keep the refusal and send nothing; a yes sends exactly one ordinary
// recreate and never the original request again.
func TestLegacyRecreateOfferAsksOnlyAfterAVerifiedStop(t *testing.T) {
	previous := recreateOfferInteractive
	t.Cleanup(func() { recreateOfferInteractive = previous })
	recreateOfferInteractive = func(*cobra.Command) bool { return true }
	stopped := `{"identity":{"runtime":"stopped","legacy_runtime":true}}`
	running := `{"identity":{"runtime":"running","legacy_runtime":true}}`
	native := `{"identity":{"runtime":"stopped"}}`
	// The known outcome as the client reads it from the worker's typed record.
	refusal := &controller.ExitError{Status: 1, Message: legacyRemedy, Remedy: remedyLegacyRecreate}
	prompt := "Recreation deletes files stored only in the container. Workdir, declared cache and account state are preserved. Recreate api now? [y/N]: "
	for _, tc := range []struct {
		name, report, answer string
		refusal              error
		asked, recreate      bool
	}{
		{"yes", stopped, "y\n", refusal, true, true},
		{"default no", stopped, "\n", refusal, true, false},
		{"no", stopped, "n\n", refusal, true, false},
		{"EOF", stopped, "", refusal, true, false},
		{"unconfirmed stop", running, "y\n", refusal, false, false},
		{"native box", native, "y\n", refusal, false, false},
		{"unreadable", "not json", "y\n", refusal, false, false},
		{"no refusal", stopped, "y\n", nil, false, false},
		// F3: present state never stands in for the operation's outcome. Each
		// of these asks nothing although a read shows the box legacy/stopped.
		{"text without typed remedy", stopped, "y\n", errors.New(legacyRemedy), false, false},
		{"uncertain result", stopped, "y\n", &controller.ExitError{Status: 2, Message: legacyRemedy, State: "uncertain", Remedy: remedyLegacyRecreate}, false, false},
		{"lost reply", stopped, "y\n", &controller.OutcomeUnknown{ID: "r", Cause: errors.New("reply lost")}, false, false},
		{"unrelated error", stopped, "y\n", &controller.ExitError{Status: 1, Message: "image build failed"}, false, false},
		{"failed stop", stopped, "y\n", &controller.ExitError{Status: 1, Message: "Box api predates the native runtime and cannot be started or restarted. Stopping it failed: engine refused."}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []offerCall
			cmd, errw := offerCmd(tc.answer)
			err := offerLegacyRecreate(cmd, offerTarget(tc.report, &calls), "api", map[string][]string{"no-autoupdate": {"true"}}, tc.refusal)
			if asked := strings.Contains(errw.String(), "[y/N]"); asked != tc.asked || asked && errw.String() != prompt {
				t.Fatalf("prompt %q", errw.String())
			}
			var methods []string
			for _, c := range calls {
				methods = append(methods, c.method)
			}
			switch {
			case tc.recreate:
				if err != nil || strings.Join(methods, ",") != "box.inspect,box.recreate" || !flagTrue(calls[1].flags, "force") || !flagTrue(calls[1].flags, "no-attach") || !flagTrue(calls[1].flags, "no-autoupdate") || !flagTrue(calls[1].flags, legacyRemedyFlag) || flagTrue(calls[1].flags, sessionFollowsFlag) {
					t.Fatalf("err %v calls %+v", err, calls)
				}
			case tc.refusal == nil:
				if err != nil || len(calls) != 0 {
					t.Fatalf("err %v calls %+v", err, calls)
				}
			default:
				// Without the typed known refusal nothing is even read.
				if err != tc.refusal || slices.Contains(methods, "box.recreate") || tc.refusal != error(refusal) && len(calls) != 0 {
					t.Fatalf("err %v calls %+v", err, calls)
				}
			}
		})
	}
	var calls []offerCall
	cmd, errw := offerCmd("n\n")
	privileged := `{"identity":{"runtime":"stopped","legacy_runtime":true},"manifest":{"privileged":true}}`
	if err := offerLegacyRecreate(cmd, offerTarget(privileged, &calls), "api", nil, refusal); err != refusal ||
		!strings.HasSuffix(errw.String(), " are preserved.\nStarts a privileged box: it runs with access to root in the space VM, which only you can launch.\nRecreate api now? [y/N]: ") {
		t.Fatalf("a box declared privileged: %v\n%s", err, errw.String())
	}
	cmd, errw = offerCmd("y\n")
	calls = nil
	operator := offerTarget(privileged, &calls)
	operator.Operator = true
	if err := offerLegacyRecreate(cmd, operator, "api", nil, refusal); err != refusal || errw.Len() != 0 || len(calls) != 1 {
		t.Fatalf("a box operator, who can't launch it: %v %+v\n%s", err, calls, errw.String())
	}
	recreateOfferInteractive = func(*cobra.Command) bool { return false }
	calls = nil
	cmd, errw = offerCmd("y\n")
	if err := offerLegacyRecreate(cmd, offerTarget(stopped, &calls), "api", nil, refusal); err != refusal || len(calls) != 0 || errw.Len() != 0 {
		t.Fatal("non-interactive caller inspected, prompted or recreated", calls, errw.String(), err)
	}
}

// Through the terminal path: a pre-native box gets no pre-dispatch offer; the
// refused request is followed by one fresh read and the confirmation. A failed
// recreate is not retried, and the original request is never sent again. A
// policy apply is offered only when a read before it showed the box running.
func TestLegacyRecreateOfferThroughTheTerminalPath(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("YOLOCTL_TUI", "1")
	t.Setenv(termio.ViewFDEnv, "")
	previous := recreateOfferInteractive
	t.Cleanup(func() { recreateOfferInteractive = previous })
	recreateOfferInteractive = func(*cobra.Command) bool { return true }
	legacy := func(state string) string {
		return `{"identity":{"runtime":"` + state + `","legacy_runtime":true},"drift":{"strategy":"recreate","reason":"image: a -> b"},"manifest":{"session_command":["svc"]}}`
	}
	for _, tc := range []struct {
		name, method, answer string
		flags                map[string][]string
		before               string
		failRecreate, asked  bool
		want                 []string
		result               error // the original request's result; nil: the typed known refusal
	}{
		{"start yes", "box.start", "y\n", map[string][]string{}, "stopped", false, true, []string{"box.inspect", "box.start", "box.inspect", "box.recreate"}, nil},
		{"start --no-attach no", "box.start", "n\n", map[string][]string{"no-attach": {"true"}}, "stopped", false, true, []string{"box.start", "box.inspect"}, nil},
		{"restart yes, failed recreate", "box.restart", "y\n", map[string][]string{}, "running", true, true, []string{"box.inspect", "box.restart", "box.inspect", "box.recreate"}, nil},
		{"attach no", "box.attach", "n\n", map[string][]string{}, "stopped", false, true, []string{"box.inspect", "box.attach", "box.inspect"}, nil},
		{"set on a running box", "box.set", "y\n", map[string][]string{}, "running", false, true, []string{"box.inspect", "box.set", "box.inspect", "box.recreate"}, nil},
		{"set on a stopped box", "box.set", "y\n", map[string][]string{}, "stopped", false, false, []string{"box.inspect", "box.set"}, nil},
		// F3 controls: a later read shows the box legacy/stopped, but the
		// request's own outcome is not the typed known refusal: nothing is
		// read again, asked or recreated, and the result is unchanged.
		{"lost reply", "box.start", "y\n", map[string][]string{}, "stopped", false, false, []string{"box.inspect", "box.start"}, &controller.OutcomeUnknown{ID: "r", Cause: errors.New("reply lost")}},
		{"unrelated error", "box.start", "y\n", map[string][]string{}, "stopped", false, false, []string{"box.inspect", "box.start"}, &controller.ExitError{Status: 1, Message: "image build failed"}},
		{"failed stop", "box.restart", "y\n", map[string][]string{}, "running", false, false, []string{"box.inspect", "box.restart"}, &controller.ExitError{Status: 1, Message: "Box api predates the native runtime and cannot be started or restarted. Stopping it failed: engine refused."}},
		{"uncertain", "box.restart", "y\n", map[string][]string{}, "running", false, false, []string{"box.inspect", "box.restart"}, &controller.ExitError{Status: 2, State: "uncertain", Remedy: remedyLegacyRecreate}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []offerCall
			sent := false
			target := controllerTarget{Space: "work", Operator: true, Call: func(_ context.Context, req controller.Request, streams controller.ClientIO) error {
				calls = append(calls, offerCall{req.Method, req.Flags})
				switch req.Method {
				case "box.inspect":
					state := tc.before
					if sent {
						state = "stopped"
					}
					_, _ = io.WriteString(streams.Out, legacy(state))
				case "box.recreate":
					if tc.failRecreate {
						return errors.New("recreate failed")
					}
				default:
					sent = true
					if tc.result != nil {
						return tc.result
					}
					return &controller.ExitError{Status: 1, Message: legacyRemedy, Remedy: remedyLegacyRecreate}
				}
				return nil
			}}
			cmd := newAgentboxAttachCmd()
			cmd.SetContext(context.Background())
			var errw bytes.Buffer
			cmd.SetIn(strings.NewReader(tc.answer))
			cmd.SetOut(io.Discard)
			cmd.SetErr(&errw)
			req := controller.Request{ID: "r", Method: tc.method, Space: "work", Args: []string{"api"}, Flags: tc.flags, Dash: -1}
			err := callControllerTerminal(cmd, target, req)
			var methods []string
			for _, c := range calls {
				methods = append(methods, c.method)
			}
			if strings.Join(methods, ",") != strings.Join(tc.want, ",") {
				t.Fatalf("calls %v, want %v", methods, tc.want)
			}
			recreated := slices.Contains(methods, "box.recreate")
			if strings.Count(errw.String(), "[y/N]") != map[bool]int{true: 1}[tc.asked] || strings.Contains(errw.String(), "requires recreation") {
				t.Fatalf("prompt %q", errw.String())
			}
			if recreated && !tc.failRecreate && err != nil || !recreated && err == nil || tc.failRecreate && (err == nil || err.Error() != "recreate failed") {
				t.Fatalf("err %v", err)
			}
			if tc.result != nil && !errors.Is(err, tc.result) {
				t.Fatalf("the original result was replaced: %v", err)
			}
			if recreated && !flagTrue(calls[len(calls)-1].flags, legacyRemedyFlag) {
				t.Fatalf("the accepted recreate lacks its remedy marker: %+v", calls[len(calls)-1].flags)
			}
		})
	}
}

// Regression 6: --restart-sessions never sets a pre-native box aside as "left
// running": its restart is attempted (stopping it with the remedy), the other
// boxes still restart, nothing is recreated and the run fails naming the
// command. Unrelated recreation drift keeps being set aside.
func TestRestartSessionsNeverSetsAPreNativeBoxAside(t *testing.T) {
	o, log, errw := workloadOfferFixture(t, false)
	o.drift = func(_ context.Context, names []string) ([]boxDriftView, error) {
		view := make([]boxDriftView, 0, len(names))
		for _, name := range names {
			v := boxDriftView{Name: name, Drift: boxstate.DriftInSync}
			switch name {
			case "chat", "svc":
				v.LegacyRuntime = true
				v.Drift = boxstate.DriftNeedsRecreate
				v.Reasons = []boxstate.Reason{{Code: boxstate.ReasonLauncherRecreate, Message: "old runtime"}}
			}
			view = append(view, v)
		}
		return view, nil
	}
	o.restart = func(_ context.Context, name, _ string, workload bool) error {
		*log = append(*log, "restart "+name)
		if name == "chat" || name == "svc" {
			return errors.New(strings.ReplaceAll(legacyRemedy, "coder", name))
		}
		return nil
	}
	err := offerSessionRestarts(context.Background(), "work", *o, true)
	// The old chat server box at the room's reserved name is never
	// restarted: space upgrade retires it.
	if !slices.Equal(*log, []string{"restart alpha", "restart svc"}) {
		t.Fatalf("restarts %v", *log)
	}
	out := errw.String()
	if err == nil || !strings.Contains(err.Error(), "svc predate the native runtime and cannot be restarted; nothing was recreated. Recreate to continue: yoloctl box recreate svc --space work") ||
		strings.Contains(out, "left running") || strings.Contains(out, "chat ensure") || strings.Contains(err.Error(), "recreate chat") ||
		!strings.Contains(out, "The managed workload of svc may be down. Recover it after recreating the box:\n  yoloctl box recreate svc --space work\n  yoloctl box attach svc --space work") {
		t.Fatalf("err %v\n%s", err, out)
	}

	// Unrelated recreation drift: still set aside, never restarted.
	o, log, errw = workloadOfferFixture(t, false)
	o.drift = func(_ context.Context, names []string) ([]boxDriftView, error) {
		view, _ := inSync(context.Background(), names)
		for i := range view {
			if view[i].Name == "svc" {
				view[i].Drift = boxstate.DriftNeedsRecreate
				view[i].Reasons = []boxstate.Reason{{Code: boxstate.ReasonDriftNeedsRecreate, Message: "image: a -> b"}}
			}
		}
		return view, nil
	}
	if err := offerSessionRestarts(context.Background(), "work", *o, true); err != nil || slices.Contains(*log, "restart svc workload=true") || !strings.Contains(errw.String(), "so it is left running") {
		t.Fatalf("err %v log %v\n%s", err, *log, errw)
	}
}

// Regression 4, session revival: a stopped pre-native box's attach is refused
// by the shared native preparation before the tracked record, the tombstone or
// any launch, with the remedy.
func TestPreNativeReviveIsRefusedBeforeSessionEffects(t *testing.T) {
	f := newIdentityFixture(t)
	cfg := claudeBox()
	cfg.SchemaVersion = agentbox.SchemaVersion
	cfg.Image = defaultAgentboxImage
	cfg.Workdir = agentbox.NewEphemeralWorkdir()
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	if _, err := f.launchOnce(cfg, sessionStartOptions{}); err != nil {
		t.Fatal(err)
	}
	f.exit(cfg.Name, 7)
	record, _ := layout.BoxSessionPath(cfg.Space, cfg.Name)
	before, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	tomb := f.tombstone[cfg.Name]
	previous := newBoxStateResolver
	t.Cleanup(func() { newBoxStateResolver = previous })
	newBoxStateResolver = func() boxstate.Resolver {
		return boxstate.Resolver{
			ListSpaces: func(context.Context) ([]vmhost.Instance, error) {
				return []vmhost.Instance{{Name: cfg.Space, Status: "Running"}}, nil
			},
			ListContainers: func(context.Context, string) ([]container.Container, error) {
				return []container.Container{{Name: cfg.Name, Status: "Exited (0)"}}, nil
			},
			ProbeSession: func(context.Context, string, string, bool) boxstate.SessionInfo {
				return boxstate.SessionInfo{State: boxstate.SessionNone}
			},
			InspectActual: func(context.Context, *agentbox.Config) (agentbox.ActualState, error) {
				return agentbox.ActualState{Exists: true, Image: "fixture", PolicyContent: []byte("p"), ReadOnlyWD: !cfg.WorkdirWritable(), Account: cfg.Account, Runtime: agentbox.RuntimeEvidence{Mode: agentbox.RuntimeModeConfined}}, nil
			},
			ComposePolicy: func(*agentbox.Config) ([]byte, error) { return []byte("p"), nil },
			ResolvedImage: func(*agentbox.Config) (string, bool, error) { return "fixture", true, nil },
		}
	}
	old := prepareNativeExistingStart
	t.Cleanup(func() { prepareNativeExistingStart = old })
	prepareNativeExistingStart = func(context.Context, *container.Client, *agentbox.Config, bool) (nativePreparedStart, bool, error) {
		return nil, false, &agentbox.LegacyRuntimeError{Space: cfg.Space, Box: cfg.Name}
	}
	_, err = ensureAgentSession(held(t.Context()), container.New(cfg.Space), cfg.Space, cfg.Name, io.Discard, true, nil, sessionStartOptions{})
	after, readErr := os.ReadFile(record)
	var legacy *agentbox.LegacyRuntimeError
	if !errors.As(err, &legacy) || !strings.Contains(err.Error(), "predates the native runtime and cannot be started or restarted") || readErr != nil || !bytes.Equal(before, after) || f.tombstone[cfg.Name] != tomb || len(f.starts) != 1 {
		t.Fatal("revival of a pre-native box was not refused before session effects", err, readErr, len(f.starts))
	}
}

// A start-type refusal (start, revive, chat server) never stops: one that
// meets the box running says so and stops nothing.
func TestStartRefusalNeverStopsARunningPreNativeBox(t *testing.T) {
	_, stops := legacyStartFixture(t, true, nil)
	refused := &agentbox.LegacyRuntimeError{Space: "default", Box: "coder"}
	err := refuseLegacyRun(t.Context(), container.New("default"), "default", "coder", io.Discard, refused, legacyStart)
	want := "Box coder predates the native runtime and cannot be started or restarted. It is running. Recreate it to continue: yoloctl box recreate coder --space default."
	var legacy *agentbox.LegacyRuntimeError
	if err == nil || err.Error() != want || !errors.As(err, &legacy) || len(*stops) != 0 {
		t.Fatal(err, *stops)
	}
}

// F1: a pre-native box whose declaration also requires recreation (a saved
// image change) still takes its own remedy: a running one's restart stops its
// exact run instead of returning the generic drift refusal, and a stopped
// one's start is refused without a stop. The native drift preservation is
// covered by TestBoxStartAndRestartPreserveExistingContainer.
func TestPreNativeRemedyPrecedesRecreateDrift(t *testing.T) {
	for _, tc := range []struct {
		operation string
		running   bool
		stops     []string
	}{
		{"restart", true, []string{"holder", "ports", "container", "session", "netns"}},
		{"start", false, nil},
	} {
		t.Run(tc.operation, func(t *testing.T) {
			callsPath, stops := legacyStartFixtureWithDrift(t, "before start", tc.running, nil)
			cmd := newAgentboxStartCmd()
			if tc.operation == "restart" {
				cmd = newAgentboxRestartCmd()
			}
			cmd.SetOut(io.Discard)
			cmd.SetErr(io.Discard)
			cmd.SetArgs([]string{"coder", "--space", "default", "--no-attach", "--no-autoupdate"})
			err := cmd.Execute()
			var legacy *agentbox.LegacyRuntimeError
			if err == nil || err.Error() != legacyRemedy || !errors.As(err, &legacy) || strings.Contains(err.Error(), "requires recreation") {
				t.Fatalf("got %v, want the pre-native remedy", err)
			}
			if !slices.Equal(*stops, tc.stops) {
				t.Fatalf("stops %v, want %v", *stops, tc.stops)
			}
			assertNoLegacyRun(t, readCalls(t, callsPath))
		})
	}
}

// remedyEngine is a finite engine for one container "coder": inspect prints
// state.json, start and stop switch it to running.json / stopped.json. The
// real container.Client start and stop record the operation's runs.
func remedyEngine(t *testing.T) (*container.Client, func(file, id, started string, running bool)) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("LIMA_HOME", t.TempDir())
	dir := t.TempDir()
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("REMEDY_ENGINE", dir)
	script := `#!/bin/sh
case "$*" in
 *"sudo nerdctl inspect --type container "*) cat "$REMEDY_ENGINE/state.json" ;;
 *"sudo nerdctl start "*) cp "$REMEDY_ENGINE/running.json" "$REMEDY_ENGINE/state.json" ;;
 *"sudo nerdctl stop --time 30 "*) cp "$REMEDY_ENGINE/stopped.json" "$REMEDY_ENGINE/state.json" ;;
 *) exit 97 ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "limactl"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	set := func(file, id, started string, running bool) {
		state := map[string]any{"Running": running, "Status": map[bool]string{true: "running", false: "exited"}[running]}
		if running {
			state["Pid"] = 42
		}
		if started != "" {
			state["StartedAt"] = started
		}
		raw, err := json.Marshal([]any{map[string]any{"Id": id, "Name": "coder", "Config": map[string]any{"Labels": map[string]string{}}, "State": state}})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, file), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return container.NewWithOutput("fixture", io.Discard, io.Discard), set
}

// F2: a recreation accepted from the pre-native remedy that fails after its
// replacement started is rolled back by box start's shared result policy,
// bound to the exact run it started. The production client's own stops clear
// the expectation, but the started identity is kept, so a successful rollback
// stop (or the attempt's own earlier cleanup) ends in a truthful stopped read.
// Another container, another run of the same container and an incomplete
// identity are refused before any cleanup effect. Nothing is relaunched.
func TestRemedyRecreateFailureStopsOnlyItsExactReplacement(t *testing.T) {
	const t1, t2 = "2026-11-16T10:00:00.1Z", "2026-11-16T10:05:00.2Z"
	failure := errors.New("autoupdate coder: npm failed")
	for _, tc := range []struct {
		name string
		// after the start: "" none, "own-stop" the attempt's own cleanup stop,
		// "new-run" the same container in another run, "other" another container.
		after      string
		incomplete bool // the started run's start time cannot be read back
		fail       bool
		effects    []string
		stillRuns  bool
		message    string
		forbidden  string
	}{
		{name: "rollback stops its replacement", fail: true, effects: []string{"holder", "forwards", "stop", "session", "reap"}, message: "start failed: autoupdate coder: npm failed", forbidden: "not stopped"},
		{name: "after its own cleanup stop", after: "own-stop", fail: true, effects: []string{"holder", "forwards", "session", "reap"}, message: "start failed: autoupdate coder: npm failed", forbidden: "not stopped"},
		{name: "another run of the container", after: "new-run", fail: true, stillRuns: true, message: "runs another run of its container than the one this recreate started, so it was not stopped"},
		{name: "another container", after: "other", fail: true, stillRuns: true, message: "is now another container than the replacement this recreate started, so it was not stopped"},
		{name: "incomplete identity", incomplete: true, fail: true, stillRuns: true, message: "unknown or incomplete, so box coder was not stopped"},
		{name: "success", effects: nil, stillRuns: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, set := remedyEngine(t)
			started := t1
			if tc.incomplete {
				started = ""
			}
			set("state.json", firstID, "", false)
			set("running.json", firstID, started, true)
			set("stopped.json", firstID, t1, false)
			var effects []string
			step := func(name string) func(context.Context) error {
				return func(context.Context) error { effects = append(effects, name); return nil }
			}
			steps := boxStopSteps{
				read: func(ctx context.Context) (boxTarget, error) {
					d, err := c.Inspect(ctx, "coder")
					if err != nil {
						return boxTarget{}, err
					}
					return boxTarget{ID: d.ID, Present: true, Running: d.Running, Run: container.RunOf(d)}, nil
				},
				holder:       func(ctx context.Context, _ bool) error { return step("holder")(ctx) },
				listedHolder: step("listedHolder"),
				forwards:     func(ctx context.Context, _ bool) error { return step("forwards")(ctx) },
				stop: func(ctx context.Context, target boxTarget) error {
					effects = append(effects, "stop")
					return c.Stop(ctx, target.ID) // production bookkeeping: clears the expectation
				},
				endpoint:       step("endpoint"),
				sessionState:   step("session"),
				reapNamespaces: step("reap"),
			}
			attempt := func(ctx context.Context) error {
				if err := c.Start(ctx, "coder"); err != nil {
					return err
				}
				switch tc.after {
				case "own-stop":
					if err := c.Stop(ctx, firstID); err != nil {
						return err
					}
				case "new-run":
					set("state.json", firstID, t2, true)
				case "other":
					set("state.json", replacementID, t1, true)
				}
				if tc.fail {
					return failure
				}
				return nil
			}
			ctx := container.WithExpectedRuns(t.Context())
			err := runStartForResult(ctx, "coder", exactRunStopSteps(steps, "coder"), attempt)
			if tc.message == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.message) || tc.forbidden != "" && strings.Contains(err.Error(), tc.forbidden) {
				t.Fatalf("err %v", err)
			}
			if !slices.Equal(effects, tc.effects) {
				t.Fatalf("effects %v, want %v", effects, tc.effects)
			}
			d, readErr := c.Inspect(t.Context(), "coder")
			if readErr != nil || d.Running != tc.stillRuns {
				t.Fatalf("running %v, want %v (%v)", d.Running, tc.stillRuns, readErr)
			}
		})
	}
}

// The remedy marker exists only on box recreate, hidden, and is what the host
// sends after an accepted offer; an ordinary recreate keeps its behavior.
func TestRemedyRecreateMarkerIsHiddenOnRecreateOnly(t *testing.T) {
	flag := newAgentboxRecreateCmd().Flags().Lookup(legacyRemedyFlag)
	if flag == nil || !flag.Hidden || flag.DefValue != "false" {
		t.Fatalf("recreate marker: %+v", flag)
	}
	for _, cmd := range []*cobra.Command{newAgentboxStartCmd(), newAgentboxRestartCmd(), newAgentboxAttachCmd()} {
		if cmd.Flags().Lookup(legacyRemedyFlag) != nil {
			t.Fatalf("%s carries the recreate marker", cmd.Name())
		}
	}
}

// The worker types the remedy only for a known pre-native refusal whose box a
// read showed stopped; an unconfirmed stop, another error or an uncertain
// result carries none.
func TestOutcomeRemedyOnlyForAConfirmedStoppedRefusal(t *testing.T) {
	legacy := &agentbox.LegacyRuntimeError{Space: "default", Box: "coder"}
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"stopped", &legacyRuntimeRefusal{msg: legacyRemedy, legacy: legacy, stopped: true}, true},
		{"wrapped stopped", fmt.Errorf("reconcile coder: %w", &legacyRuntimeRefusal{msg: legacyRemedy, legacy: legacy, stopped: true}), true},
		{"failed stop", &legacyRuntimeRefusal{msg: "Stopping it failed", legacy: legacy}, false},
		{"bare typed error", legacy, false},
		{"other", errors.New(legacyRemedy), false},
		{"nil", nil, false},
	} {
		attrs := outcomeRemedy(tc.err)
		if got := len(attrs) == 1 && attrs[0].Key == prettylog.KeyRemedy && attrs[0].Value.String() == remedyLegacyRecreate; got != tc.want || !tc.want && len(attrs) != 0 {
			t.Fatalf("%s: %v", tc.name, attrs)
		}
	}
	folder := fmt.Errorf("start: %w", &container.FolderError{Path: "/code/app"})
	if attrs := outcomeRemedy(folder); len(attrs) != 1 || attrs[0].Value.String() != controller.FolderRemedy {
		t.Fatalf("a refused folder: %v", attrs)
	}
}

// No request follows the pre-native remedy, so its recreate starts the agent
// session itself: no deferral flag and no manual-start notice. A refused
// request's --agent-session=new travels with it only for a box that tracks its
// conversation; otherwise the refusal stands and nothing is asked.
func TestLegacyRecreateStartsTheAgentWithTheReplacement(t *testing.T) {
	previous := recreateOfferInteractive
	t.Cleanup(func() { recreateOfferInteractive = previous })
	recreateOfferInteractive = func(*cobra.Command) bool { return true }
	refusal := &controller.ExitError{Status: 1, Message: legacyRemedy, Remedy: remedyLegacyRecreate}
	for _, tc := range []struct {
		name, agent, answer      string
		tracked, noAttach, fresh bool
		recreateErr              error
		kept, newSession         bool
	}{
		{name: "attach", agent: "codex", answer: "y\n", tracked: true},
		{name: "detached", agent: "codex", answer: "y\n", tracked: true, noAttach: true},
		{name: "tracked fresh", agent: "codex", answer: "y\n", tracked: true, noAttach: true, fresh: true, newSession: true},
		{name: "untracked fresh request", agent: "codex", answer: "y\n", noAttach: true, fresh: true, kept: true},
		{name: "agentless fresh request", agent: "none", answer: "y\n", fresh: true, kept: true},
		{name: "agentless", agent: "none", answer: "y\n"},
		{name: "declined", agent: "codex", answer: "n\n"},
		{name: "EOF", agent: "codex"},
		{name: "failed create", agent: "codex", answer: "y\n", recreateErr: errors.New("replacement refused")},
		{name: "uncertain create", agent: "codex", answer: "y\n", recreateErr: &controller.OutcomeUnknown{ID: "r", Cause: errors.New("reply lost")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []offerCall
			cmd, errw := offerCmd(tc.answer)
			var logs bytes.Buffer
			t.Cleanup(bindCLITestLogger(t, &logs))
			report := fmt.Sprintf(`{"identity":{"agent":%q,"runtime":"stopped","legacy_runtime":true},"manifest":{"tracks_conversation":%v}}`, tc.agent, tc.tracked)
			target := offerTarget(report, &calls)
			next := target.Call
			target.Call = func(ctx context.Context, req controller.Request, streams controller.ClientIO) error {
				if err := next(ctx, req, streams); err != nil {
					return err
				}
				if req.Method == "box.recreate" {
					return tc.recreateErr
				}
				return nil
			}
			flags := map[string][]string{"no-autoupdate": {"true"}}
			if tc.noAttach {
				flags["no-attach"] = []string{"true"}
			}
			if tc.fresh {
				flags[sessionFlag] = []string{"new"}
			}
			err := offerLegacyRecreate(cmd, target, "api", flags, refusal)
			switch {
			case tc.kept:
				if !errors.Is(err, refusal) || len(calls) != 1 || strings.Contains(errw.String(), "[y/N]") {
					t.Fatalf("an untrackable fresh request was offered recreation: %v, %v", err, calls)
				}
			case tc.answer != "y\n":
				if !errors.Is(err, refusal) || len(calls) != 1 {
					t.Fatalf("recreate after declined prompt: %v, %v", err, calls)
				}
			default:
				if !errors.Is(err, tc.recreateErr) || len(calls) != 2 || calls[1].method != "box.recreate" {
					t.Fatalf("wanted one recreation after inspection: %v, %v", err, calls)
				}
				f := calls[1].flags
				if flagTrue(f, sessionFollowsFlag) || !flagTrue(f, "no-attach") || !flagTrue(f, "no-autoupdate") || !flagTrue(f, legacyRemedyFlag) || (sessionOverride(f) == "new") != tc.newSession {
					t.Fatalf("recreate flags %v", f)
				}
			}
			if strings.Contains(logs.String(), "without starting its agent session") {
				t.Fatalf("manual-start notice after the remedy: %s", &logs)
			}
		})
	}
}
