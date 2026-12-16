package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/vmwire"
	"github.com/spf13/cobra"
)

// The words leogr approved for chat ensure --restart, byte for byte.
func TestChatRestartWordsAreTheApprovedOnes(t *testing.T) {
	for got, want := range map[string]string{
		chatRestartFlagHelp:     "Restart the managed chat service and disconnect all clients, even if it is responding (host only)",
		chatRestartHostRemedy:   "Ask the person on the host to run yoloctl chat ensure --restart --space SPACE for the affected space.",
		chatRestartOptions:      "Use --restart without --box, --human or --file-limit.",
		chatRestartSetupFirst:   "Run yoloctl chat ensure --space %s to set up chat first.",
		chatRestartServerBox:    "This room uses a server box. Run yoloctl box stop %s --space %s and then yoloctl chat ensure --space %s.",
		chatRestartUnverified:   "Could not verify %s for chat in %s. No stop was requested. Run yoloctl chat ensure --restart --space %s again to target the current service.",
		chatRestartStoppedOnly:  "The chat service stopped but did not start. Run yoloctl chat ensure --space %s to start it.",
		chatRestartSkillSummary: "Only the host can restart a managed chat service with yoloctl chat ensure --restart --space SPACE. This disconnects everyone and keeps the room’s history, memberships and credentials.",
	} {
		if got != want {
			t.Errorf("approved text changed:\n got %q\nwant %q", got, want)
		}
	}
	ensure, _, err := newChatCmd().Find([]string{"ensure"})
	if err != nil {
		t.Fatal(err)
	}
	if flag := ensure.Flags().Lookup("restart"); flag == nil || flag.Usage != chatRestartFlagHelp || flag.DefValue != "false" {
		t.Fatalf("restart flag: %+v", flag)
	}
	if got := chatRestartHostError("dev").Error(); got != "Ask the person on the host to run yoloctl chat ensure --restart --space dev for the affected space." {
		t.Fatalf("host remedy for a known space: %q", got)
	}
	if got := chatRestartHostError("").Error(); got != chatRestartHostRemedy {
		t.Fatalf("host remedy for an unknown space: %q", got)
	}
	// The team skill, the operator skill and the guide carry the summary.
	for _, path := range []string{
		"../../assets/team/yolo-team/SKILL.md",
		"../../assets/operator/yolo-space-operator/SKILL.md",
		"../../docs/airc.md",
	} {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), chatRestartSkillSummary) {
			t.Errorf("%s lacks the approved restart line", path)
		}
	}
}

func TestChatRestartCLIRefusesMixedOptionsAndBoxes(t *testing.T) {
	previousInBox, previousTarget := chatRestartInBox, controllerTargetForCommand
	t.Cleanup(func() { chatRestartInBox, controllerTargetForCommand = previousInBox, previousTarget })
	var sent []controller.Request
	operator := false
	controllerTargetForCommand = func(context.Context, *cobra.Command) (controllerTarget, error) {
		return controllerTarget{Space: "work", Operator: operator, Call: func(_ context.Context, req controller.Request, io controller.ClientIO) error {
			sent = append(sent, req)
			return json.NewEncoder(io.Out).Encode(managedchat.Status{})
		}}, nil
	}
	run := func(inBox bool, args ...string) error {
		chatRestartInBox = func() bool { return inBox }
		cmd := newChatCmd()
		cmd.SetArgs(append([]string{"ensure"}, args...))
		cmd.SetOut(io.Discard)
		cmd.SetErr(io.Discard)
		return cmd.Execute()
	}
	for _, args := range [][]string{
		{"--restart", "--box", "chat"},
		{"--restart", "--human", "me"},
		{"--restart", "--file-limit", "8MiB"},
	} {
		if err := run(false, args...); err == nil || err.Error() != chatRestartOptions {
			t.Fatalf("%v: %v", args, err)
		}
	}
	if err := run(true, "--restart", "--space", "dev"); err == nil || err.Error() != strings.Replace(chatRestartHostRemedy, "SPACE", "dev", 1) {
		t.Fatalf("in a box: %v", err)
	}
	if err := run(true, "--restart"); err == nil || err.Error() != chatRestartHostRemedy {
		t.Fatalf("in a box without a space: %v", err)
	}
	operator = true
	if err := run(false, "--restart"); err == nil || err.Error() != strings.Replace(chatRestartHostRemedy, "SPACE", "work", 1) {
		t.Fatalf("operator: %v", err)
	}
	if len(sent) != 0 {
		t.Fatalf("a refused restart reached the controller: %+v", sent)
	}
	operator = false
	if err := run(false, "--restart", "--json"); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 || sent[0].Method != "chat.ensure" || string(sent[0].Payload) != `{"restart":true}` {
		t.Fatalf("host restart sent %+v", sent)
	}
}

func TestChatRestartControllerAdmitsOnlyTheHostRequestAlone(t *testing.T) {
	store, _ := roomRuntimeFixture(t)
	previous := nativeChatStoreFn
	t.Cleanup(func() { nativeChatStoreFn = previous })
	nativeChatStoreFn = func() (managedchat.Store, error) { return store, nil }
	call := func(ctx context.Context, method string, payload any) error {
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		_, err = runControllerChatRuntime(ctx, controller.Request{Method: method, Space: "work", Payload: raw}, io.Discard, io.Discard)
		return err
	}
	operator := withControllerPrincipal(t.Context(), controller.Principal{Box: "ops", Incarnation: "i"})
	if err := call(operator, "chat.ensure", chatEnsurePayload{Restart: true}); err == nil || err.Error() != strings.Replace(chatRestartHostRemedy, "SPACE", "work", 1) {
		t.Fatalf("operator restart: %v", err)
	}
	for _, mixed := range []chatEnsurePayload{
		{Restart: true, ExplicitOpen: true},
		{Restart: true, chatRuntimeRequest: chatRuntimeRequest{DefaultHuman: "person"}},
		{Restart: true, chatRuntimeRequest: chatRuntimeRequest{ServerBox: "chat"}},
		{Restart: true, chatRuntimeRequest: chatRuntimeRequest{ArtifactMaxBytes: vmwire.ChatArtifactLimit}},
		{Restart: true, chatRuntimeRequest: chatRuntimeRequest{ExpectedRoom: managedchat.NewID()}},
	} {
		if err := call(t.Context(), "chat.ensure", mixed); err == nil || err.Error() != chatRestartOptions {
			t.Fatalf("%+v: %v", mixed, err)
		}
	}
	if err := call(t.Context(), "chat.status", map[string]bool{"restart": true}); err == nil || err.Error() != "invalid managed chat request" {
		t.Fatalf("restart outside ensure: %v", err)
	}
}

// restartFixture is a prepared service room and a guest whose answers the
// test scripts; it records the order of the guest effects.
type restartFixture struct {
	store               managedchat.Store
	room                *managedchat.Room
	observed            []vmwire.UnitProcess // returned in order; the last repeats
	retireErr, startErr error
	startRequested      bool
	verifyErr           error
	ready               bool
	calls               []string
	retired             func()
}

const (
	oldLaunch = "0123456789abcdef0123456789abcdef"
	newLaunch = "fedcba9876543210fedcba9876543210"
)

func newRestartFixture(t *testing.T, backend managedchat.ServerBackend) *restartFixture {
	t.Helper()
	store, inventory := roomRuntimeFixture(t)
	room, err := ensureManagedRoom(store, chatRuntimeRequest{DefaultHuman: "person", backend: backend, pairedRoomAccess: backend.IsService()}, inventory)
	if err != nil {
		t.Fatal(err)
	}
	f := &restartFixture{store: store, room: room, startRequested: true, ready: true}
	previous := chatRestartFn
	t.Cleanup(func() { chatRestartFn = previous })
	next := func() vmwire.UnitProcess {
		o := f.observed[0]
		if len(f.observed) > 1 {
			f.observed = f.observed[1:]
		}
		return o
	}
	chatRestartFn = chatRestartService{
		observe: func(context.Context, string, *managedchat.Room) (vmwire.UnitProcess, error) {
			f.calls = append(f.calls, "observe")
			return next(), nil
		},
		support: func(context.Context, string, managedchat.Store, *managedchat.Room) (managedchat.ServerBackend, error) {
			return f.room.Backend, nil
		},
		reader8: func(context.Context, string) error { return nil },
		retire: func(_ context.Context, _ string, _ *managedchat.Room, stop bool) error {
			if stop {
				f.calls = append(f.calls, "stop")
			} else {
				f.calls = append(f.calls, "check")
			}
			if f.retired != nil {
				f.retired()
			}
			return f.retireErr
		},
		start: func(context.Context, string, managedchat.Store, *managedchat.Room) (bool, error) {
			f.calls = append(f.calls, "start")
			return f.startRequested, f.startErr
		},
		verify: func(context.Context, string, managedchat.Store, *managedchat.Room, io.Writer) error {
			f.calls = append(f.calls, "verify")
			return f.verifyErr
		},
		resolve: func(context.Context, string) ([]boxstate.Box, error) { return nil, nil },
		roles: func(context.Context, string, *managedchat.Room, []boxstate.Box) (map[string]bool, error) {
			f.calls = append(f.calls, "roles")
			return map[string]bool{}, nil
		},
		status: func(context.Context, managedchat.Store, []boxstate.Box) (managedchat.Status, error) {
			return managedchat.Status{Room: f.room, ServerReady: f.ready}, nil
		},
		settleIn: time.Millisecond,
	}
	return f
}

func (f *restartFixture) run(ctx context.Context) (string, error) {
	ctx = controller.WithEffectGate(ctx, func(context.Context, controller.EffectIntent) error {
		f.calls = append(f.calls, "admit")
		return nil
	})
	var out bytes.Buffer
	err := restartManagedChatService(ctx, "work", f.store, &out, io.Discard, func([]boxstate.Box, io.Writer) error {
		f.calls = append(f.calls, "publish")
		return nil
	})
	return out.String(), err
}

func active(launch string) vmwire.UnitProcess {
	return vmwire.UnitProcess{Name: "chat", State: "active", PID: 42, LaunchID: launch}
}

func TestChatRestartRetiresTheObservedUnitOnceThenStartsOnce(t *testing.T) {
	for _, tc := range []struct {
		name   string
		before []vmwire.UnitProcess
		want   []string
	}{
		{
			name:   "responding or wedged service",
			before: []vmwire.UnitProcess{active(oldLaunch), active(oldLaunch)},
			want:   []string{"roles", "observe", "admit", "observe", "stop", "observe", "roles", "start", "publish", "observe", "verify", "observe"},
		},
		{
			name:   "stopped service",
			before: []vmwire.UnitProcess{{Name: "chat", State: "failed"}, {Name: "chat", State: "failed"}},
			want:   []string{"roles", "observe", "admit", "observe", "check", "observe", "roles", "start", "publish", "observe", "verify", "observe"},
		},
		{
			name:   "a start already in progress",
			before: []vmwire.UnitProcess{{Name: "chat", State: "activating"}, active(oldLaunch), active(oldLaunch)},
			want:   []string{"roles", "observe", "observe", "admit", "observe", "stop", "observe", "roles", "start", "publish", "observe", "verify", "observe"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newRestartFixture(t, managedchat.ServerBackendVM)
			f.observed = append(tc.before, vmwire.UnitProcess{Name: "chat", State: "inactive"}, active(newLaunch))
			out, err := f.run(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			// Bind reads the roles before admission; they are saved only
			// after the retirement, before the one start.
			if !slices.Equal(f.calls, tc.want) {
				t.Fatalf("calls %v, want %v", f.calls, tc.want)
			}
			var status managedchat.Status
			if err := json.Unmarshal([]byte(out), &status); err != nil || !status.ServerReady {
				t.Fatalf("status %q: %v", out, err)
			}
		})
	}
}

func TestChatRestartNeverStopsWithoutTheSameObservation(t *testing.T) {
	unverified := func(fact string) string {
		return "Could not verify " + fact + " for chat in work. No stop was requested. Run yoloctl chat ensure --restart --space work again to target the current service."
	}
	for _, tc := range []struct {
		name     string
		observed []vmwire.UnitProcess
		admitted bool
		message  string
	}{
		{name: "replaced between observations", observed: []vmwire.UnitProcess{active(oldLaunch), active(newLaunch)}, admitted: true, message: unverified("the running service")},
		{name: "stopped between observations", observed: []vmwire.UnitProcess{active(oldLaunch), {Name: "chat", State: "inactive"}}, admitted: true, message: unverified("the running service")},
		{name: "unknown state", observed: []vmwire.UnitProcess{{Name: "chat", State: "unknown"}}, message: unverified("the service state")},
		{name: "no launch identity", observed: []vmwire.UnitProcess{{Name: "chat", State: "active", PID: 42}}, message: unverified("the running service")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newRestartFixture(t, managedchat.ServerBackendFirecracker)
			f.observed = tc.observed
			_, err := f.run(t.Context())
			if err == nil || !strings.HasPrefix(err.Error(), tc.message) {
				t.Fatalf("error %v, want %q", err, tc.message)
			}
			if slices.Contains(f.calls, "stop") || slices.Contains(f.calls, "check") || slices.Contains(f.calls, "start") || slices.Contains(f.calls, "admit") != tc.admitted {
				t.Fatalf("calls %v", f.calls)
			}
		})
	}
}

func TestChatRestartStopsWithoutStartingWhenRetirementIsUncertain(t *testing.T) {
	f := newRestartFixture(t, managedchat.ServerBackendVM)
	f.observed = []vmwire.UnitProcess{active(oldLaunch)}
	f.retireErr = errors.New("managed chat writer is still running after stop")
	if _, err := f.run(t.Context()); err == nil || err.Error() != "managed chat writer is still running after stop" {
		t.Fatalf("uncertain stop: %v", err)
	}
	if slices.Contains(f.calls, "start") {
		t.Fatalf("started after an uncertain stop: %v", f.calls)
	}

	// A stopped unit whose writer cannot be proven absent is not stopped, and
	// the shared check's export advice is not this command's advice.
	f = newRestartFixture(t, managedchat.ServerBackendFirecracker)
	f.observed = []vmwire.UnitProcess{{Name: "chat", State: "inactive"}}
	f.retireErr = errors.New("managed chat service has not stopped; use space export --stop")
	_, err := f.run(t.Context())
	want := "Could not verify that no chat writer is running for chat in work. No stop was requested. Run yoloctl chat ensure --restart --space work again to target the current service.\nmanaged chat service has not stopped"
	if err == nil || err.Error() != want || slices.Contains(f.calls, "start") || slices.Contains(f.calls, "stop") {
		t.Fatalf("writer check: %v, calls %v", err, f.calls)
	}
}

func TestChatRestartSaysWhenTheServiceStoppedButDidNotStart(t *testing.T) {
	stopped := "The chat service stopped but did not start. Run yoloctl chat ensure --space work to start it."
	f := newRestartFixture(t, managedchat.ServerBackendVM)
	f.observed = []vmwire.UnitProcess{active(oldLaunch), active(oldLaunch), {Name: "chat", State: "inactive"}}
	f.startRequested, f.startErr = false, errors.New("render failed")
	if _, err := f.run(t.Context()); err == nil || err.Error() != stopped+"\nrender failed" {
		t.Fatalf("start absent: %v", err)
	}

	// Interrupted after the stop: nothing more is started.
	f = newRestartFixture(t, managedchat.ServerBackendVM)
	f.observed = []vmwire.UnitProcess{active(oldLaunch), active(oldLaunch), {Name: "chat", State: "inactive"}}
	ctx, cancel := context.WithCancel(t.Context())
	f.retired = cancel
	if _, err := f.run(ctx); err == nil || !strings.HasPrefix(err.Error(), stopped) || slices.Contains(f.calls, "start") {
		t.Fatalf("interrupted: %v, calls %v", err, f.calls)
	}

	// A unit still running after its retirement is reported as observed,
	// and nothing is started.
	f = newRestartFixture(t, managedchat.ServerBackendVM)
	f.observed = []vmwire.UnitProcess{active(oldLaunch), active(oldLaunch), active(oldLaunch)}
	if _, err := f.run(t.Context()); err == nil || err.Error() != "managed chat service is active after its retirement" || slices.Contains(f.calls, "start") {
		t.Fatalf("still running: %v, calls %v", err, f.calls)
	}

	// A requested start that failed keeps its own cause: it may have run.
	f = newRestartFixture(t, managedchat.ServerBackendVM)
	f.observed = []vmwire.UnitProcess{active(oldLaunch), active(oldLaunch), {Name: "chat", State: "inactive"}}
	f.startErr = errors.New("control did not answer")
	if _, err := f.run(t.Context()); err == nil || err.Error() != "control did not answer" {
		t.Fatalf("requested start: %v", err)
	}
}

func TestChatRestartFinishesOnlyOnANewReadyLaunch(t *testing.T) {
	for _, tc := range []struct {
		name  string
		after []vmwire.UnitProcess
		setup func(*restartFixture)
		want  string
	}{
		{name: "same launch", after: []vmwire.UnitProcess{active(oldLaunch)}, want: `the restarted chat service did not report a new launch (state active, launch "` + oldLaunch + `")`},
		{name: "replaced after verification", after: []vmwire.UnitProcess{active(newLaunch), active("00000000000000000000000000000001")}, want: `managed chat service changed during verification: launch "` + newLaunch + `" became active "00000000000000000000000000000001"`},
		{name: "human not ready", after: []vmwire.UnitProcess{active(newLaunch)}, setup: func(f *restartFixture) { f.verifyErr = errors.New("no ready event") }, want: "verify authenticated chat readiness: no ready event"},
		{name: "server not ready", after: []vmwire.UnitProcess{active(newLaunch)}, setup: func(f *restartFixture) { f.ready = false }, want: "not ready"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newRestartFixture(t, managedchat.ServerBackendVM)
			f.observed = append([]vmwire.UnitProcess{active(oldLaunch), active(oldLaunch), {Name: "chat", State: "inactive"}}, tc.after...)
			if tc.setup != nil {
				tc.setup(f)
			}
			out, err := f.run(t.Context())
			if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "inspect chat status") || out != "" {
				t.Fatalf("error %v, output %q", err, out)
			}
		})
	}
}

func TestChatRestartNeedsAPreparedServiceRoom(t *testing.T) {
	f := newRestartFixture(t, managedchat.ServerBackendVM)
	empty, _ := roomRuntimeFixture(t)
	f.store = empty
	if _, err := f.run(t.Context()); err == nil || err.Error() != "Run yoloctl chat ensure --space work to set up chat first." {
		t.Fatalf("absent room: %v", err)
	}
}

// The stop advice names only a server box that ensure's own checks verify
// and that runs; plain ensure creates or starts a missing or stopped one,
// and a box that is not the room's keeps its specific refusal.
func TestChatRestartAdvisesStoppingOnlyAVerifiedRunningServerBox(t *testing.T) {
	stopAdvice := "This room uses a server box. Run yoloctl box stop chat --space work and then yoloctl chat ensure --space work."
	setup := "Run yoloctl chat ensure --space work to set up chat first."
	mismatch := errors.New("managed chat server declaration no longer matches its confined reserved workload; inspect it before recovery")
	owned := func(runtime boxstate.RuntimeState) *boxstate.Box {
		return &boxstate.Box{Name: "chat", Container: &container.Container{Name: "chat"}, Runtime: runtime}
	}
	for _, tc := range []struct {
		name string
		box  *boxstate.Box
		cfg  *agentbox.Config
		err  error
		want string
	}{
		{name: "missing", want: setup},
		{name: "declared without a container", box: &boxstate.Box{Name: "chat"}, cfg: &agentbox.Config{Name: "chat"}, want: setup},
		{name: "stopped", box: owned(boxstate.RuntimeStopped), cfg: &agentbox.Config{Name: "chat"}, want: setup},
		{name: "mismatched", err: mismatch, want: mismatch.Error()},
		{name: "owned and running", box: owned(boxstate.RuntimeRunning), cfg: &agentbox.Config{Name: "chat"}, want: stopAdvice},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newRestartFixture(t, "")
			checked := 0
			chatRestartFn.serverBox = func(context.Context, string, *managedchat.Room, []boxstate.Box) (*boxstate.Box, *agentbox.Config, bool, error) {
				checked++
				return tc.box, tc.cfg, tc.box != nil && tc.box.Runtime == boxstate.RuntimeRunning, tc.err
			}
			if _, err := f.run(t.Context()); err == nil || err.Error() != tc.want || checked != 1 {
				t.Fatalf("error %v (checked %d), want %q", err, checked, tc.want)
			}
			if len(f.calls) != 0 {
				t.Fatalf("box room reached the guest: %v", f.calls)
			}
		})
	}
}

func TestChatRestartLineIsNeverOneClick(t *testing.T) {
	if _, err := presentArgv(newRootCmd(), []string{"chat", "ensure", "--restart", "--space", "work"}, "work"); err == nil {
		t.Fatal("a chip offered to run chat ensure --restart")
	}
}
