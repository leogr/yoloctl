package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/boxendpoint"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/session"
	"github.com/leogr/yoloctl/internal/termio"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/spf13/cobra"
)

// fakeDriftResolver reports one box whose container runs image actual while
// its declaration resolves to desired.
func fakeDriftResolver(t *testing.T, cfg *agentbox.Config, status, actual, desired string) {
	t.Helper()
	previous := newBoxStateResolver
	t.Cleanup(func() { newBoxStateResolver = previous })
	newBoxStateResolver = func() boxstate.Resolver {
		return boxstate.Resolver{
			ListSpaces: func(context.Context) ([]vmhost.Instance, error) {
				return []vmhost.Instance{{Name: cfg.Space, Status: "Running"}}, nil
			},
			ListContainers: func(context.Context, string) ([]container.Container, error) {
				return []container.Container{{Name: cfg.Name, Status: status}}, nil
			},
			ProbeSession: func(context.Context, string, string, bool) boxstate.SessionInfo {
				return boxstate.SessionInfo{State: boxstate.SessionNone}
			},
			InspectActual: func(context.Context, *agentbox.Config) (agentbox.ActualState, error) {
				return agentbox.ActualState{Exists: true, Image: actual, PolicyContent: []byte("p"), ReadOnlyWD: !cfg.WorkdirWritable(), Account: cfg.Account, Runtime: agentbox.RuntimeEvidence{Mode: agentbox.RuntimeModeConfined}}, nil
			},
			ComposePolicy: func(*agentbox.Config) ([]byte, error) { return []byte("p"), nil },
			ResolvedImage: func(*agentbox.Config) (string, bool, error) { return desired, true, nil },
		}
	}
}

func savedNoneBox(t *testing.T, name string) *agentbox.Config {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("YOLOCTL_HOME", "")
	cfg := &agentbox.Config{Name: name, ID: agentbox.NewIdentity(), Space: "work", Agent: "none", Account: "none", Image: defaultAgentboxImage, Workdir: agentbox.NewEphemeralWorkdir()}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	return cfg
}

// A stopped box with recreate-only drift is refused with the start/restart
// text before any image work: the warm state sees no image request.
func TestStoppedAttachRefusesRecreateDriftBeforeImageWork(t *testing.T) {
	cfg := savedNoneBox(t, "api")
	fakeDriftResolver(t, cfg, "Exited (0)", "yoloctl/agentbox-composed:old", "yoloctl/agentbox-composed:new")
	oldUnit, oldProbe := holderUnitStateFn, probeVMMarkerFn
	t.Cleanup(func() { holderUnitStateFn, probeVMMarkerFn = oldUnit, oldProbe })
	holderUnitStateFn = func(context.Context, *container.Client, string) (bool, error) { return false, nil }
	probeVMMarkerFn = func(context.Context, *container.Client, string) (session.Marker, bool, error) {
		return session.Marker{}, false, nil
	}
	var imageCalls []string
	state := &imageWarmState{enabled: true, entries: map[string]warmImage{}, call: func(_ context.Context, r controller.ImageRequest) (controller.ImageReply, error) {
		imageCalls = append(imageCalls, r.Action)
		return controller.ImageReply{}, errors.New("image work must not start")
	}}
	ctx := context.WithValue(held(t.Context()), warmKey{}, state)
	_, err := ensureAgentSession(ctx, container.New(cfg.Space), cfg.Space, cfg.Name, io.Discard, true, nil, sessionStartOptions{})
	want := agentbox.StartRecreateError(cfg, "image: yoloctl/agentbox-composed:old -> yoloctl/agentbox-composed:new").Error()
	if err == nil || err.Error() != want || len(imageCalls) != 0 {
		t.Fatalf("got %v (image calls %v), want %q", err, imageCalls, want)
	}
}

// Unreadable evidence and in-sync boxes decide nothing early.
func TestEarlyRecreateRefusalNeedsAffirmativeDrift(t *testing.T) {
	cfg := savedNoneBox(t, "api")
	fakeDriftResolver(t, cfg, "Exited (0)", "same", "same")
	if err := refuseRecreateBeforeImageWork(t.Context(), cfg.Space, cfg); err != nil {
		t.Fatal("in-sync box refused", err)
	}
	previous := newBoxStateResolver
	newBoxStateResolver = func() boxstate.Resolver {
		r := previous()
		r.ListSpaces = func(context.Context) ([]vmhost.Instance, error) { return nil, errors.New("unreachable") }
		return r
	}
	if err := refuseRecreateBeforeImageWork(t.Context(), cfg.Space, cfg); err != nil {
		t.Fatal("unreadable evidence refused", err)
	}
}

// The pre-image drift check reads no launcher; with or without one on the
// shared resolver, its refusal and its clean result are the same.
func TestEarlyRecreateRefusalReadsNoLauncher(t *testing.T) {
	cfg := savedNoneBox(t, "api")
	for _, tc := range []struct {
		actual, desired string
		refused         bool
	}{{"yoloctl/agentbox-composed:old", "yoloctl/agentbox-composed:new", true}, {"same", "same", false}} {
		fakeDriftResolver(t, cfg, "Exited (0)", tc.actual, tc.desired)
		want := ""
		if tc.refused {
			want = agentbox.StartRecreateError(cfg, "image: "+tc.actual+" -> "+tc.desired).Error()
		}
		for _, support := range []agentbox.LauncherSupport{{}, {NeedsRecreate: true}, {NeedsRestart: true}} {
			drift := newBoxStateResolver
			launches := 0
			newBoxStateResolver = func() boxstate.Resolver {
				r := drift()
				r.Launcher = func(context.Context, string, string) (agentbox.LauncherSupport, error) {
					launches++
					return support, nil
				}
				return r
			}
			err := refuseRecreateBeforeImageWork(t.Context(), cfg.Space, cfg)
			newBoxStateResolver = drift
			got := ""
			if err != nil {
				got = err.Error()
			}
			if got != want || launches != 0 {
				t.Fatalf("drift %s -> %s with launcher %+v: got %q after %d launcher reads, want %q", tc.actual, tc.desired, support, got, launches, want)
			}
		}
	}
}

type offerCall struct {
	method string
	flags  map[string][]string
}

func offerTarget(report string, calls *[]offerCall) controllerTarget {
	return controllerTarget{Space: "work", Call: func(_ context.Context, req controller.Request, streams controller.ClientIO) error {
		*calls = append(*calls, offerCall{req.Method, req.Flags})
		if req.Method == "box.inspect" {
			_, _ = io.WriteString(streams.Out, report)
		}
		return nil
	}}
}

func offerCmd(answer string) (*cobra.Command, *bytes.Buffer) {
	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	var errw bytes.Buffer
	cmd.SetIn(strings.NewReader(answer))
	cmd.SetErr(&errw)
	cmd.SetOut(io.Discard)
	return cmd, &errw
}

func TestRecreateOfferAsksOnceAndRecreatesOnlyOnYes(t *testing.T) {
	previous := recreateOfferInteractive
	t.Cleanup(func() { recreateOfferInteractive = previous })
	recreateOfferInteractive = func(*cobra.Command) bool { return true }
	stopped := `{"identity":{"runtime":"stopped"},"drift":{"strategy":"recreate","reason":"image: a -> b"}}`
	running := `{"identity":{"runtime":"running"},"drift":{"strategy":"recreate","reason":"image: a -> b"}}`
	restart := `{"identity":{"runtime":"running"},"drift":{"strategy":"restart","reason":"tmpdir"}}`
	// The old server box of a room that still has to move: never offered.
	oldServer := `{"identity":{"runtime":"stopped","chat_move":"Run yoloctl space upgrade work on the host to move this chat room to the VM service."},"drift":{"strategy":"recreate","reason":"image: a -> b"}}`
	for _, tc := range []struct {
		name, report, answer string
		kind                 recreateOfferKind
		noAutoupdate         bool
		prompt               string
		recreate             bool
	}{
		{"stopped attach yes", stopped, "y\n", offerAttach, true, "box api requires recreation (image: a -> b)", true},
		{"stopped attach no", stopped, "n\n", offerAttach, false, "Recreate it now?", false},
		{"running restart yes", running, "y\n", offerRestart, false, "its running session ends", true},
		{"running start", running, "y\n", offerStart, false, "", false},
		{"running attach", running, "y\n", offerAttach, false, "", false},
		{"restart drift on a box", restart, "y\n", offerRestart, false, "", false},
		{"unreadable inspect", "not json", "y\n", offerAttach, false, "", false},
		{"old chat server attach", oldServer, "y\n", offerAttach, false, "", false},
		{"old chat server restart", oldServer, "y\n", offerRestart, false, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []offerCall
			cmd, errw := offerCmd(tc.answer)
			var flags map[string][]string
			if tc.noAutoupdate {
				flags = map[string][]string{"no-autoupdate": {"true"}}
			}
			if err := offerRecreate(cmd, offerTarget(tc.report, &calls), "api", tc.kind, flags); err != nil {
				t.Fatal(err)
			}
			if tc.prompt == "" && strings.Contains(errw.String(), "[y/N]") || tc.prompt != "" && (!strings.Contains(errw.String(), tc.prompt) || strings.Count(errw.String(), "[y/N]") != 1) {
				t.Fatalf("prompt %q", errw.String())
			}
			recreated := len(calls) == 2 && calls[1].method == "box.recreate"
			if recreated != tc.recreate || len(calls) > 2 {
				t.Fatalf("calls %+v", calls)
			}
			if recreated && (!flagTrue(calls[1].flags, "force") || !flagTrue(calls[1].flags, "no-attach") || !flagTrue(calls[1].flags, sessionFollowsFlag) || flagTrue(calls[1].flags, "no-autoupdate") != tc.noAutoupdate) {
				t.Fatalf("recreate flags %+v", calls[1].flags)
			}
		})
	}
	recreateOfferInteractive = func(*cobra.Command) bool { return false }
	var calls []offerCall
	cmd, errw := offerCmd("y\n")
	if err := offerRecreate(cmd, offerTarget(stopped, &calls), "api", offerAttach, nil); err != nil || len(calls) != 0 || errw.Len() != 0 {
		t.Fatal("non-terminal caller inspected or prompted", calls, errw.String(), err)
	}
}

func TestBoxRecreateOfferSelection(t *testing.T) {
	for _, tc := range []struct {
		req  controller.Request
		want bool
	}{
		{controller.Request{Method: "box.start", Args: []string{"api"}}, true},
		{controller.Request{Method: "box.restart", Args: []string{"api"}, Flags: map[string][]string{sessionFlag: {"new"}}}, true},
		{controller.Request{Method: "box.attach", Args: []string{"api"}}, true},
		{controller.Request{Method: "box.start", Args: []string{"api"}, Flags: map[string][]string{"no-attach": {"true"}}}, false},
		{controller.Request{Method: "box.attach", Args: []string{"api"}, Flags: map[string][]string{"chat-member-id": {"m"}}}, false},
		{controller.Request{Method: "box.exec", Args: []string{"api"}}, false},
	} {
		if _, _, ok := boxRecreateOffer(tc.req); ok != tc.want {
			t.Errorf("%s %v: offer %v, want %v", tc.req.Method, tc.req.Flags, ok, tc.want)
		}
	}
}

// A running container without a holder refuses a fresh session on image drift
// before its effect gate opens (the gate begins effects).
func TestRunningWithoutHolderRefusesImageDriftBeforeEffects(t *testing.T) {
	cfg := savedNoneBox(t, "api")
	fakeDriftResolver(t, cfg, "Up 1 minute", "yoloctl/agentbox-composed:old", "yoloctl/agentbox-composed:new")
	oldUnit, oldProbe := holderUnitStateFn, probeVMMarkerFn
	t.Cleanup(func() { holderUnitStateFn, probeVMMarkerFn = oldUnit, oldProbe })
	holderUnitStateFn = func(context.Context, *container.Client, string) (bool, error) { return false, nil }
	probeVMMarkerFn = func(context.Context, *container.Client, string) (session.Marker, bool, error) {
		return session.Marker{}, false, nil
	}
	gates := 0
	ctx := context.WithValue(held(t.Context()), warmGateKey{}, func() error { gates++; return nil })
	_, err := ensureAgentSession(ctx, container.New(cfg.Space), cfg.Space, cfg.Name, io.Discard, true, nil, sessionStartOptions{})
	if err == nil || !strings.Contains(err.Error(), "needs recreation before a new agent session") || gates != 0 {
		t.Fatalf("err %v, effect gate opened %d times", err, gates)
	}
}

// The offered recreate forwards interrupts like the regular request path.
func TestOfferedRecreateForwardsSignals(t *testing.T) {
	previous := recreateOfferInteractive
	t.Cleanup(func() { recreateOfferInteractive = previous })
	recreateOfferInteractive = func(*cobra.Command) bool { return true }
	withSignals := false
	target := controllerTarget{Space: "work", Call: func(_ context.Context, req controller.Request, streams controller.ClientIO) error {
		if req.Method == "box.inspect" {
			_, _ = io.WriteString(streams.Out, `{"identity":{"runtime":"stopped"},"drift":{"strategy":"recreate","reason":"r"}}`)
		}
		if req.Method == "box.recreate" {
			withSignals = streams.Signals != nil
		}
		return nil
	}}
	cmd, _ := offerCmd("y\n")
	if err := offerRecreate(cmd, target, "api", offerAttach, nil); err != nil || !withSignals {
		t.Fatal("recreate request without a signal channel", err)
	}
}

// Through the real request-sending wrapper (a TUI tab skips the standalone
// view branch): No sends only the original request after one prompt; Yes
// sends one recreate, then the original request unchanged; a failed
// recreation stops before the original request.
func TestRecreateOfferContinuationThroughTheTerminalPath(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("YOLOCTL_TUI", "1")
	t.Setenv(termio.ViewFDEnv, "")
	previous := recreateOfferInteractive
	t.Cleanup(func() { recreateOfferInteractive = previous })
	recreateOfferInteractive = func(*cobra.Command) bool { return true }
	stopped := `{"identity":{"runtime":"stopped","agent":"codex"},"manifest":{"tracks_conversation":true},"drift":{"strategy":"recreate","reason":"image: a -> b"}}`
	for _, tc := range []struct {
		name, method, answer string
		flags                map[string][]string
		failRecreate         bool
		want                 []string
	}{
		{"attach no", "box.attach", "n\n", map[string][]string{}, false, []string{"box.inspect", "box.attach"}},
		{"attach yes keeps agent-session", "box.attach", "y\n", map[string][]string{sessionFlag: {"new"}}, false, []string{"box.inspect", "box.recreate", "box.attach"}},
		{"start yes keeps no-autoupdate", "box.start", "y\n", map[string][]string{"no-autoupdate": {"true"}}, false, []string{"box.inspect", "box.recreate", "box.start"}},
		{"restart yes keeps agent-session", "box.restart", "y\n", map[string][]string{sessionFlag: {"new"}}, false, []string{"box.inspect", "box.recreate", "box.restart"}},
		{"failed recreate stops", "box.restart", "y\n", map[string][]string{}, true, []string{"box.inspect", "box.recreate"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []offerCall
			target := controllerTarget{Space: "work", Operator: true, Call: func(_ context.Context, req controller.Request, streams controller.ClientIO) error {
				calls = append(calls, offerCall{req.Method, req.Flags})
				switch req.Method {
				case "box.inspect":
					_, _ = io.WriteString(streams.Out, stopped)
				case "box.recreate":
					if tc.failRecreate {
						return errors.New("recreate failed")
					}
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
			if (err != nil) != tc.failRecreate || strings.Count(errw.String(), "[y/N]") != 1 {
				t.Fatalf("err %v, prompt %q", err, errw.String())
			}
			var methods []string
			for _, c := range calls {
				methods = append(methods, c.method)
			}
			if strings.Join(methods, ",") != strings.Join(tc.want, ",") {
				t.Fatalf("calls %v, want %v", methods, tc.want)
			}
			if last := calls[len(calls)-1]; !tc.failRecreate && !reflect.DeepEqual(last.flags, tc.flags) {
				t.Fatalf("original request changed: %+v vs %+v", last.flags, tc.flags)
			}
			if len(calls) > 2 && (flagTrue(calls[1].flags, "no-autoupdate") != flagTrue(tc.flags, "no-autoupdate") || sessionOverride(calls[1].flags) != sessionOverride(tc.flags)) {
				t.Fatalf("recreate flags %+v", calls[1].flags)
			}
		})
	}
}

// The standalone parent never asks: it re-enters the binary as the managed
// child, which is the one path that offers.
func TestStandaloneParentDoesNotOffer(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("YOLOCTL_TUI", "")
	t.Setenv(termio.ViewFDEnv, "")
	master, slave, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = master.Close() }()
	defer func() { _ = slave.Close() }()
	oldOut, oldRun := os.Stdout, runAttachedView
	defer func() { os.Stdout = oldOut; runAttachedView = oldRun }()
	os.Stdout = slave
	runAttachedView = func(context.Context, <-chan int, string, []string) (bool, error) { return false, nil }
	previous := recreateOfferInteractive
	t.Cleanup(func() { recreateOfferInteractive = previous })
	recreateOfferInteractive = func(*cobra.Command) bool { return true }
	calls := 0
	target := controllerTarget{Space: "work", Operator: true, Call: func(context.Context, controller.Request, controller.ClientIO) error { calls++; return nil }}
	cmd := newAgentboxAttachCmd()
	cmd.SetContext(context.Background())
	cmd.SetIn(slave)
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	if err := callControllerTerminal(cmd, target, controller.Request{ID: "view-request-fixture", Method: "box.attach", Space: "work", Args: []string{"api"}, Flags: map[string][]string{}, Dash: -1}); err != nil || calls != 0 {
		t.Fatal("standalone parent called the controller", calls, err)
	}
}

// box restart refuses recreate-only drift before its preflight's image work.
func TestRestartPreflightRefusesRecreateDriftBeforeImageWork(t *testing.T) {
	cfg := savedNoneBox(t, "api")
	fakeDriftResolver(t, cfg, "Up 1 minute", "yoloctl/agentbox-composed:old", "yoloctl/agentbox-composed:new")
	var imageCalls []string
	state := &imageWarmState{enabled: true, entries: map[string]warmImage{}, call: func(_ context.Context, r controller.ImageRequest) (controller.ImageReply, error) {
		imageCalls = append(imageCalls, r.Action)
		return controller.ImageReply{}, errors.New("image work must not start")
	}}
	ctx := context.WithValue(t.Context(), warmKey{}, state)
	err := preflightAgentboxRestart(ctx, container.New(cfg.Space), cfg.Space, cfg.Name, sessionStartOptions{}, nil)
	want := agentbox.StartRecreateError(cfg, "image: yoloctl/agentbox-composed:old -> yoloctl/agentbox-composed:new").Error()
	if err == nil || err.Error() != want || len(imageCalls) != 0 {
		t.Fatalf("got %v (image calls %v), want %q", err, imageCalls, want)
	}
}

// box start of a stopped container refuses recreate-only drift before its
// preflight's image work.
func TestStartRefusesRecreateDriftBeforeImageWork(t *testing.T) {
	cfg := savedNoneBox(t, "api")
	fakeDriftResolver(t, cfg, "Exited (0)", "yoloctl/agentbox-composed:old", "yoloctl/agentbox-composed:new")
	var imageCalls []string
	state := &imageWarmState{enabled: true, entries: map[string]warmImage{}, call: func(_ context.Context, r controller.ImageRequest) (controller.ImageReply, error) {
		imageCalls = append(imageCalls, r.Action)
		return controller.ImageReply{}, errors.New("image work must not start")
	}}
	cmd := newAgentboxStartCmd()
	cmd.SetContext(context.WithValue(held(t.Context()), warmKey{}, state))
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	err := startAgentboxCore(cmd, cfg.Space, cfg.Name, true, true, sessionStartOptions{}, nil, false)
	want := agentbox.StartRecreateError(cfg, "image: yoloctl/agentbox-composed:old -> yoloctl/agentbox-composed:new").Error()
	if err == nil || err.Error() != want || len(imageCalls) != 0 {
		t.Fatalf("got %v (image calls %v), want %q", err, imageCalls, want)
	}
}

// Directive 56: a box created before the session launcher is offered its recreate
// for a new interactive managed session only: yes sends one ordinary
// recreate (no second question), no sends nothing; joining a running
// session, a plain shell and the chat server ask nothing; a failed recreate
// is the command's failure.
func TestLauncherRecreateOfferForANewManagedSession(t *testing.T) {
	previous := recreateOfferInteractive
	t.Cleanup(func() { recreateOfferInteractive = previous })
	recreateOfferInteractive = func(*cobra.Command) bool { return true }
	report := func(runtime, session, agent, command string) string {
		manifest := ""
		if command != "" {
			manifest = `,"manifest":{"session_command":["` + command + `"]}`
		}
		return `{"identity":{"runtime":"` + runtime + `","session":"` + session + `","agent":"` + agent + `"}` + manifest +
			`,"drift":{"state":"none","reasons":["launcher_recreate: box api was created before this version; recreate it (yoloctl box recreate api --space work): data stored only inside the container is lost"]}}`
	}
	for _, tc := range []struct {
		name, report, answer string
		kind                 recreateOfferKind
		recreate, asked      bool
	}{
		{"stopped agent attach yes", report("stopped", "none", "claude", ""), "y\n", offerAttach, true, true},
		{"stopped agent attach no", report("stopped", "none", "claude", ""), "n\n", offerAttach, false, true},
		{"running, no session, start", report("running", "none", "codex", ""), "y\n", offerStart, true, true},
		{"session command box", report("stopped", "none", "none", "aircd"), "y\n", offerAttach, true, true},
		{"joining a running session", report("running", "running", "claude", ""), "y\n", offerAttach, false, false},
		{"restart ends the session", report("running", "running", "claude", ""), "y\n", offerRestart, true, true},
		{"plain shell", report("stopped", "none", "none", ""), "y\n", offerAttach, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []offerCall
			cmd, errw := offerCmd(tc.answer)
			if err := offerRecreate(cmd, offerTarget(tc.report, &calls), "api", tc.kind, nil); err != nil {
				t.Fatal(err)
			}
			asked := strings.Contains(errw.String(), "Recreate now? [y/N]")
			recreated := len(calls) == 2 && calls[1].method == "box.recreate"
			if asked != tc.asked || recreated != tc.recreate || strings.Count(errw.String(), "[y/N]") > 1 || len(calls) > 2 {
				t.Fatalf("asked %v recreated %v calls %+v\n%s", asked, recreated, calls, errw.String())
			}
		})
	}
	recreateOfferInteractive = func(*cobra.Command) bool { return false }
	var calls []offerCall
	cmd, errw := offerCmd("y\n")
	if err := offerRecreate(cmd, offerTarget(report("stopped", "none", "claude", ""), &calls), "api", offerAttach, nil); err != nil || len(calls) != 0 || errw.Len() != 0 {
		t.Fatal("a non-interactive caller was asked", calls, errw.String(), err)
	}
}

// The question before a recreate names a privileged launch, as the popup
// does, unless it continues a running one on the current endpoint.
func TestLauncherRecreateOfferNamesAPrivilegedLaunch(t *testing.T) {
	previous := recreateOfferInteractive
	t.Cleanup(func() { recreateOfferInteractive = previous })
	recreateOfferInteractive = func(*cobra.Command) bool { return true }
	const drift = `,"drift":{"strategy":"recreate","reason":"runtime mode: confined -> privileged","reasons":["launcher_recreate: box api was created before this version"]}}`
	for _, tc := range []struct {
		name, declared, runtime string
		named                   bool
	}{
		{"confined to privileged", "true", `{"running":true,"runtime_mode":"confined"}`, true},
		{"launch mode unknown", "true", `{"running":true}`, true},
		{"launch on an older protocol", "true", `{"running":true,"runtime_mode":"privileged","launcher":"` + boxendpoint.LauncherFor("0") + `"}`, true},
		{"current launch", "true", `{"running":true,"runtime_mode":"privileged","launcher":"` + boxendpoint.Launcher + `"}`, false},
		{"stays confined", "false", `{"running":true,"runtime_mode":"confined"}`, false},
	} {
		for _, kind := range []recreateOfferKind{offerStart, offerAttach} {
			var calls []offerCall
			cmd, errw := offerCmd("n\n")
			report := `{"identity":{"runtime":"running","session":"none","agent":"claude"},"manifest":{"privileged":` + tc.declared + `},"runtime":` + tc.runtime + drift
			if err := offerRecreate(cmd, offerTarget(report, &calls), "api", kind, nil); err != nil {
				t.Fatal(err)
			}
			want := "data stored only inside the container is lost.\n"
			if tc.named {
				want += "Starts a privileged box: it runs with access to root in the space VM, which only you can launch.\n"
			}
			if !strings.Contains(errw.String(), want+"Recreate now? [y/N]") {
				t.Errorf("%s, %v:\n%s", tc.name, kind, errw.String())
			}

			// A box operator may only continue the current launch.
			cmd, errw = offerCmd("n\n")
			target := offerTarget(report, &calls)
			target.Operator = true
			if err := offerRecreate(cmd, target, "api", kind, nil); err != nil {
				t.Fatal(err)
			}
			if asked := strings.Contains(errw.String(), "Recreate now? [y/N]"); asked == tc.named {
				t.Errorf("%s, %v, a box operator:\n%s", tc.name, kind, errw.String())
			}
		}
	}
}

// Every question of a typed start, restart or attach names the launch, also
// when the first reason for the recreate is another one.
func TestEveryRecreateOfferNamesAPrivilegedLaunch(t *testing.T) {
	previous := recreateOfferInteractive
	t.Cleanup(func() { recreateOfferInteractive = previous })
	recreateOfferInteractive = func(*cobra.Command) bool { return true }
	const launch = "Starts a privileged box: it runs with access to root in the space VM, which only you can launch.\n"
	for _, tc := range []struct{ name, drift, before, question string }{
		{"changed declaration", `{"strategy":"recreate","reason":"chat binding changed"}`,
			"box api requires recreation (chat binding changed).\n", "Recreate it now? Its container is replaced: "},
		{"new default helper", `{"strategy":"recreate","reason":"runtime mode: confined -> privileged","default_helper_change":true}`,
			"runtime mode: confined -> privileged\n", "Recreate box api now using its saved declaration? "},
		{"before the session launcher", `{"state":"none","reasons":["launcher_recreate: box api was created before this version"]}`,
			"data stored only inside the container is lost.\n", "Recreate now? "},
	} {
		for declared, named := range map[string]string{"true": launch, "false": ""} {
			var calls []offerCall
			cmd, errw := offerCmd("n\n")
			report := `{"identity":{"runtime":"stopped","session":"none","agent":"claude"},"manifest":{"privileged":` + declared + `},"runtime":{"runtime_mode":"confined"},"drift":` + tc.drift + `}`
			if err := offerRecreate(cmd, offerTarget(report, &calls), "api", offerStart, nil); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(errw.String(), tc.before+named+tc.question) {
				t.Errorf("%s, declared privileged %s:\n%s", tc.name, declared, errw.String())
			}

			// A box operator can't launch it, so there is nothing to ask.
			calls = nil
			cmd, errw = offerCmd("y\n")
			target := offerTarget(report, &calls)
			target.Operator = true
			if err := offerRecreate(cmd, target, "api", offerStart, nil); err != nil {
				t.Fatal(err)
			}
			if want := named == ""; strings.Contains(errw.String(), "[y/N]") != want || slices.ContainsFunc(calls, func(c offerCall) bool { return c.method == "box.recreate" }) != want {
				t.Errorf("%s, declared privileged %s, a box operator: %+v\n%s", tc.name, declared, calls, errw.String())
			}
		}
	}
}

func TestChatRecreateRetryUsesViewLifetime(t *testing.T) {
	for _, closeView := range []bool{false, true} {
		name := "fresh request"
		if closeView {
			name = "view closed before answer"
		}
		t.Run(name, func(t *testing.T) {
			master, terminal, err := pty.Open()
			if err != nil {
				t.Skipf("PTY unavailable: %v", err)
			}
			defer func() { _ = master.Close() }()
			defer func() { _ = terminal.Close() }()
			cmd := &cobra.Command{}
			cmd.SetIn(terminal)
			cmd.SetOut(terminal)
			errReader, errWriter := io.Pipe()
			defer func() { _ = errReader.Close() }()
			defer func() { _ = errWriter.Close() }()
			cmd.SetErr(errWriter)
			view, cancel := context.WithCancel(t.Context())
			defer cancel()
			type request struct {
				id       string
				isView   bool
				hasLimit bool
			}
			first := make(chan request, 1)
			var calls []request
			target := controllerTarget{Space: "work", Call: func(ctx context.Context, req controller.Request, _ controller.ClientIO) error {
				_, hasLimit := ctx.Deadline()
				calls = append(calls, request{req.ID, ctx == view, hasLimit})
				if len(calls) == 1 {
					first <- calls[0]
					return &controller.ImageInterrupted{Retryable: true}
				}
				return ctx.Err()
			}}
			done := make(chan error, 1)
			go func() {
				done <- sendRecreateWithContext(view, cmd, target, "chat", false, false, "")
			}()
			prompt := make(chan string, 1)
			go func() {
				text := make([]byte, len("retry? [y/N]: "))
				_, _ = io.ReadFull(errReader, text)
				prompt <- string(text)
			}()
			testWait, stop := context.WithTimeout(t.Context(), 5*time.Second)
			defer stop()
			select {
			case got := <-prompt:
				if got != "retry? [y/N]: " {
					t.Fatalf("unexpected retry prompt %q", got)
				}
			case err := <-done:
				t.Fatalf("recreate returned before asking for a retry: %v", err)
			case <-testWait.Done():
				t.Fatal("recreate did not reach the retry prompt")
			}
			initial := <-first
			if !initial.isView || initial.hasLimit {
				t.Fatalf("recreate did not use the view lifetime: %+v", initial)
			}
			if closeView {
				cancel()
			}
			if _, err := io.WriteString(master, "y\n"); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-done:
				if closeView {
					if !errors.Is(err, context.Canceled) || len(calls) != 1 {
						t.Fatalf("closing the view dispatched a retry: %v, %+v", err, calls)
					}
				} else if err != nil || len(calls) != 2 || calls[0].id == calls[1].id || !calls[1].isView || calls[1].hasLimit {
					t.Fatalf("retry reused request identity or changed view lifetime: %v, %+v", err, calls)
				}
			case <-testWait.Done():
				t.Fatal("recreate did not finish after the retry answer")
			}
		})
	}
}

func TestDefaultHelperMigrationReview(t *testing.T) {
	previous := recreateOfferInteractive
	t.Cleanup(func() { recreateOfferInteractive = previous })
	recreateOfferInteractive = func(*cobra.Command) bool { return true }
	const prompt = "This box uses the Go OpenShell helper. Rust is now the default because openshell_helper is omitted.\nRecreation ends any current session and replaces the container. Container-only files are lost. Workdir, account state and separate cache are kept."
	for _, tc := range []struct {
		name, runtime, session, agent string
		workload                      []string
		kind                          recreateOfferKind
		answer                        string
		ask, replace                  bool
	}{
		{"new session accepts", "running", "none", "codex", nil, offerAttach, "y\n", true, true},
		{"new session declines", "running", "none", "codex", nil, offerAttach, "\n", true, false},
		{"start with auto attach", "running", "none", "codex", nil, offerStart, "y\n", true, true},
		{"stopped managed workload", "stopped", "exited", "none", []string{"worker"}, offerStart, "n\n", true, false},
		{"restart opens new session", "running", "running", "codex", nil, offerRestart, "n\n", true, false},
		{"attach live holder", "running", "running", "codex", nil, offerAttach, "y\n", false, false},
		{"start joins holder", "running", "running", "codex", nil, offerStart, "y\n", false, false},
		{"lost holder", "running", "lost", "codex", nil, offerAttach, "y\n", false, false},
		{"lost holder on stopped box", "stopped", "lost", "codex", nil, offerAttach, "n\n", true, false},
		{"unknown session", "running", "unknown", "codex", nil, offerAttach, "y\n", false, false},
		{"plain shell", "stopped", "none", "none", nil, offerAttach, "y\n", false, false},
		{"room lifecycle", "stopped", "none", "none", agentbox.ChatServerCommand(), offerStart, "y\n", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report := inspectReport{Identity: inspectIdentity{RuntimeState: tc.runtime, SessionState: tc.session, Agent: tc.agent},
				Manifest: &inspectManifest{SessionCommand: tc.workload}, Drift: inspectDrift{DefaultHelperChange: true, Strategy: "explicit recreate for helper"}}
			if tc.name == "room lifecycle" {
				report.Runtime = &inspectRuntime{Labels: map[string]string{managedchat.RoleLabel: "server"}}
			}
			raw, err := json.Marshal(report)
			if err != nil {
				t.Fatal(err)
			}
			var calls []offerCall
			cmd, out := offerCmd(tc.answer)
			if err := offerRecreate(cmd, offerTarget(string(raw), &calls), "coder", tc.kind, nil); err != nil {
				t.Fatal(err)
			}
			text := out.String()
			if (text != "") != tc.ask || tc.ask && (!strings.Contains(text, prompt) || !strings.HasSuffix(text, "Recreate box coder now using its saved declaration? [y/N]: ")) ||
				strings.Contains(text, "reconnect and re-arm") {
				t.Fatalf("unexpected review %q", text)
			}
			if tc.replace {
				if len(calls) != 2 || calls[1].method != "box.recreate" || !reflect.DeepEqual(calls[1].flags, map[string][]string{"force": {"true"}, "no-attach": {"true"}, sessionFollowsFlag: {"true"}}) {
					t.Fatalf("replacement must use the declaration saved at execution: %+v", calls)
				}
			} else if len(calls) != 1 {
				t.Fatalf("unexpected calls: %+v", calls)
			}
		})
	}
}

func TestDefaultHelperOfferWithNewSessionFlag(t *testing.T) {
	t.Setenv("YOLOCTL_TUI", "1")
	t.Setenv(termio.ViewFDEnv, "")
	previous := recreateOfferInteractive
	t.Cleanup(func() { recreateOfferInteractive = previous })
	recreateOfferInteractive = func(*cobra.Command) bool { return true }

	for _, tc := range []struct {
		name, agent, policy string
		extra, workload     []string
		tracked             bool
	}{
		{name: "unmanaged", agent: "codex", policy: "unmanaged", tracked: true},
		{name: "personal arguments", agent: "codex", tracked: true, extra: []string{"resume", "existing"}},
		{name: "unsupported profile", agent: agentWithoutSession},
		{name: "agentless workload", agent: "none", workload: []string{"worker"}},
		{name: "tracked default", agent: "codex", tracked: true},
		{name: "tracked holder extension", agent: "pi", tracked: true},
		{name: "tracked keep", agent: "claude", policy: "keep", tracked: true},
		{name: "tracked new", agent: "codex", policy: "new", tracked: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := savedNoneBox(t, "api")
			if tc.agent == agentWithoutSession {
				saveAgentWithoutSession(t)
			}
			cfg.Agent, cfg.AgentExtraArgs, cfg.SessionCommand = tc.agent, tc.extra, tc.workload
			if cfg.HasAgent() {
				cfg.Account = "person"
			}
			if tc.policy != "" {
				cfg.AgentSession = &agentbox.AgentSession{Default: tc.policy}
			}
			b := boxstate.Box{Config: cfg, DiffPlan: &agentbox.DiffPlan{}}
			reason, err := cfg.HelperFamilyChange("go")
			if err != nil {
				t.Fatal(err)
			}
			b.AddHelperChange(reason)
			raw, err := json.Marshal(inspectReport{
				Identity: inspectIdentity{Agent: cfg.Agent, RuntimeState: "running", SessionState: "none"},
				Manifest: buildInspectManifest(cfg), Drift: buildInspectDrift(b),
			})
			if err != nil {
				t.Fatal(err)
			}
			for _, method := range []string{"box.attach", "box.start", "box.restart"} {
				for _, answer := range []string{"n", "y"} {
					t.Run(method+"/"+answer, func(t *testing.T) {
						var calls []offerCall
						target := offerTarget(string(raw), &calls)
						cmd, out := offerCmd(answer + "\n")
						req := controller.Request{ID: "test", Method: method, Space: target.Space, Args: []string{cfg.Name}, Flags: map[string][]string{sessionFlag: {"new"}}, Dash: -1}
						if err := callControllerTerminal(cmd, target, req); err != nil {
							t.Fatal(err)
						}
						want := []string{"box.inspect"}
						if tc.tracked && answer == "y" {
							want = append(want, "box.recreate")
						}
						want = append(want, method)
						var got []string
						for _, c := range calls {
							got = append(got, c.method)
						}
						if !slices.Equal(got, want) || sessionOverride(calls[len(calls)-1].flags) != "new" || strings.Contains(out.String(), "using its saved declaration?") != tc.tracked {
							t.Fatalf("calls=%v, want %v; prompt=%q", calls, want, out.String())
						}
					})
				}
			}
		})
	}
}

// A recreate-only drift must not make an unsupported new conversation
// request destructive. The worker's original request still decides its result.
func TestOrdinaryRecreateOfferWithNewSessionFlag(t *testing.T) {
	t.Setenv("YOLOCTL_TUI", "1")
	t.Setenv(termio.ViewFDEnv, "")
	previous := recreateOfferInteractive
	t.Cleanup(func() { recreateOfferInteractive = previous })
	recreateOfferInteractive = func(*cobra.Command) bool { return true }

	for _, tc := range []struct {
		name, agent, policy, override string
		replace                       bool
	}{
		{name: "unmanaged new session", agent: "codex", policy: "unmanaged", override: "new", replace: true},
		{name: "agentless new session", agent: "none", override: "new"},
		{name: "agentless unmanaged", agent: "none", override: "unmanaged"},
		{name: "unsupported new session", agent: agentWithoutSession, override: "new"},
		{name: "unsupported keep", agent: agentWithoutSession, override: "keep"},
		{name: "unsupported tracking, unmanaged launch", agent: agentWithoutSession, override: "unmanaged", replace: true},
		{name: "tracked new session", agent: "codex", override: "new", replace: true},
		{name: "tracked keep", agent: "codex", override: "keep", replace: true},
		{name: "observed only, keep", agent: "observe-only", policy: "new", override: "keep"},
		{name: "observed only, new session", agent: "observe-only", policy: "new", override: "new", replace: true},
		{name: "unmanaged ordinary start", agent: "codex", policy: "unmanaged", replace: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := savedNoneBox(t, "api")
			if tc.agent == agentWithoutSession {
				saveAgentWithoutSession(t)
			}
			if tc.agent == "observe-only" {
				// Its conversations are tracked, but it has no resume command.
				profile := agentprofile.Profile{Name: tc.agent, Image: defaultAgentboxImage, Command: "agent", RequiresFeatures: []string{"yolo.agent.observe-agy"},
					Session: &agentprofile.SessionSpec{IDFormat: agentprofile.SessionIDFormatUUID, Observe: &agentprofile.ObserveSpec{Push: "yolo.agent.observe-agy"}}}
				if err := profile.Save(); err != nil {
					t.Fatal(err)
				}
			}
			cfg.Agent = tc.agent
			if cfg.HasAgent() {
				cfg.Account = "person"
			} else {
				cfg.SessionCommand = []string{"worker"}
			}
			if tc.policy != "" {
				cfg.AgentSession = &agentbox.AgentSession{Default: tc.policy}
			}
			box := boxstate.Box{Config: cfg, DiffPlan: &agentbox.DiffPlan{
				NeedsRecreate: true, RecreateReason: "image: a -> b",
			}}
			manifest, drift := buildInspectManifest(cfg), buildInspectDrift(box)
			if manifest.TracksConversation != (tc.agent == "codex" || tc.agent == "observe-only") || drift.DefaultHelperChange || drift.Strategy != "recreate" {
				t.Fatalf("unexpected fixture: manifest=%+v drift=%+v", manifest, drift)
			}
			for _, launch := range []struct{ method, runtime string }{
				{"box.start", "stopped"},
				{"box.attach", "stopped"},
				{"box.restart", "stopped"},
				{"box.restart", "running"},
			} {
				t.Run(launch.method+"/"+launch.runtime, func(t *testing.T) {
					raw, err := json.Marshal(inspectReport{
						Identity: inspectIdentity{Agent: cfg.Agent, RuntimeState: launch.runtime, SessionState: "none"},
						Manifest: manifest, Drift: drift,
					})
					if err != nil {
						t.Fatal(err)
					}
					var calls []offerCall
					target := offerTarget(string(raw), &calls)
					cmd, out := offerCmd("y\n")
					flags := map[string][]string{}
					if tc.override != "" {
						flags[sessionFlag] = []string{tc.override}
					}
					req := controller.Request{ID: "test", Method: launch.method, Space: target.Space, Args: []string{cfg.Name}, Flags: flags, Dash: -1}
					if err := callControllerTerminal(cmd, target, req); err != nil {
						t.Fatal(err)
					}
					want := []string{"box.inspect"}
					if tc.replace {
						want = append(want, "box.recreate")
					}
					want = append(want, launch.method)
					var got []string
					for _, c := range calls {
						got = append(got, c.method)
					}
					if !slices.Equal(got, want) || sessionOverride(calls[len(calls)-1].flags) != tc.override || strings.Contains(out.String(), "Recreate it now?") != tc.replace {
						t.Fatalf("calls=%v, want %v; prompt=%q", calls, want, out.String())
					}
				})
			}
		})
	}
}

// A request for an unsupported new conversation must not recommend a
// destructive recreation first. The pre-native refusal retains priority.
func TestRestartPreflightRefusesUntrackedBeforeDriftAdvice(t *testing.T) {
	cfg := savedNoneBox(t, "api")
	fakeDriftResolver(t, cfg, "Up 1 minute", "yoloctl/agentbox-composed:old", "yoloctl/agentbox-composed:new")
	previous := legacyRuntimeFirst
	t.Cleanup(func() { legacyRuntimeFirst = previous })
	legacyErr := errors.New("legacy runtime refusal")
	for _, tc := range []struct {
		name         string
		legacy, want error
	}{
		{"ordinary drift", nil, errAgentlessSessionLaunch},
		{"legacy runtime", legacyErr, legacyErr},
	} {
		t.Run(tc.name, func(t *testing.T) {
			legacyRuntimeFirst = func(context.Context, *container.Client, string, string) error { return tc.legacy }
			err := preflightAgentboxRestart(t.Context(), container.New(cfg.Space), cfg.Space, cfg.Name, sessionStartOptions{Override: "new"}, func(*agentbox.Config) error {
				t.Fatal("prepared a session before refusing the request")
				return nil
			})
			if err == nil || err.Error() != tc.want.Error() {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}
