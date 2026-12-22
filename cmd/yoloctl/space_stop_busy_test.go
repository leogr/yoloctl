package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/agentsession/observe"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/pkg/prettylog"
)

// The space stop beside an operation that goes on: the boxes stop properly
// once the space is closed, the VM goes off after them, and Ctrl+C leaves a
// space that takes commands. The VM lookup is the fake Lima's; the calls into
// the VM are functions here, on a virtual clock.
func TestSpaceStopBesideALongOperation(t *testing.T) {
	inMaintenance := &controller.ExitError{Status: 1, Message: controller.InMaintenance}
	unavailable := errors.New("connection refused")
	untilLeft := func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
	at := func(d time.Duration, err error) func(context.Context) error {
		return func(ctx context.Context) error {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(d):
				return err
			}
		}
	}
	answer := func(err error) func(context.Context) error { return func(context.Context) error { return err } }
	const reopen = "the controller stays in maintenance; start the space to reopen it: "
	for _, tc := range []struct {
		name                        string
		drain, ping, resume, helper func(context.Context) error
		cancelAt                    time.Duration
		want                        []string // the calls after the drain, pings counted once
		vmOffAt                     time.Duration
		warning                     string
	}{
		{name: "drained at once", drain: answer(nil), helper: answer(nil),
			want: []string{"boxes", "vm off"}},
		{name: "the operation goes on", drain: untilLeft, ping: answer(inMaintenance), helper: at(20*time.Second, nil),
			want: []string{"ping", "boxes", "vm off"}, vmOffAt: 110 * time.Second},
		{name: "the operation ends while the controller is asked", drain: at(95*time.Second, nil), ping: untilLeft, helper: answer(nil),
			want: []string{"ping", "boxes", "vm off"}, vmOffAt: 100 * time.Second},
		{name: "a busy VM answers late", drain: untilLeft, ping: func() func(context.Context) error {
			tries := 0
			return func(ctx context.Context) error {
				if tries++; tries < 3 {
					return untilLeft(ctx)
				}
				return inMaintenance
			}
		}(), helper: answer(nil), want: []string{"ping", "boxes", "vm off"}, vmOffAt: 110*time.Second + 200*time.Millisecond},
		{name: "no try is answered", drain: untilLeft, ping: untilLeft,
			want: []string{"ping", "vm off"}, vmOffAt: 2 * time.Minute, warning: "controller drain unavailable: context deadline exceeded"},
		{name: "the drain never arrives", drain: untilLeft, ping: answer(nil),
			want: []string{"ping", "vm off"}, vmOffAt: 2 * time.Minute, warning: "controller drain unavailable: context deadline exceeded"},
		{name: "the drain fails at once", drain: answer(unavailable),
			want: []string{"vm off"}, warning: "controller drain unavailable: connection refused"},
		{name: "a box stop of any length", drain: untilLeft, ping: answer(inMaintenance), helper: at(3*time.Hour, nil),
			want: []string{"ping", "boxes", "vm off"}, vmOffAt: 90*time.Second + 3*time.Hour},
		{name: "a box stop fails", drain: answer(nil), helper: answer(errors.New("stop box coder: refused")),
			want: []string{"boxes", "vm off"}, warning: "workload cleanup failed: stop box coder: refused"},
		{name: "Ctrl+C while the drain waits", drain: untilLeft, cancelAt: time.Minute},
		{name: "Ctrl+C while the controller is asked", drain: untilLeft, ping: untilLeft, cancelAt: 95 * time.Second,
			want: []string{"ping"}},
		{name: "Ctrl+C while the boxes stop", drain: untilLeft, ping: answer(inMaintenance), helper: untilLeft, cancelAt: 5 * time.Minute,
			want: []string{"ping", "boxes"}},
		{name: "Ctrl+C while the boxes stop, drained before", drain: answer(nil), resume: answer(nil), helper: untilLeft, cancelAt: 5 * time.Minute,
			want: []string{"boxes", "resume"}},
		{name: "Ctrl+C while the boxes stop, drained meanwhile", drain: at(4*time.Minute, nil), ping: answer(inMaintenance), resume: answer(nil), helper: untilLeft, cancelAt: 5 * time.Minute,
			want: []string{"ping", "boxes", "resume"}},
		{name: "Ctrl+C beside a box stop that refuses the reopening", drain: answer(nil), resume: answer(errors.New("active operations")), helper: untilLeft, cancelAt: time.Minute,
			want: []string{"boxes", "resume"}, warning: reopen + "active operations"},
		{name: "Ctrl+C, and the reopening is not answered", drain: answer(nil), resume: untilLeft, helper: untilLeft, cancelAt: time.Minute,
			want: []string{"boxes", "resume"}, warning: reopen + "context deadline exceeded"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fakeLima(t)
			createTestSpace(t, "work")
			control, workloads, graceful, forced := spaceStopControl, spaceStopWorkloads, gracefulVMStop, forceVMStop
			t.Cleanup(func() {
				spaceStopControl, spaceStopWorkloads, gracefulVMStop, forceVMStop = control, workloads, graceful, forced
			})
			var warnings bytes.Buffer
			restore := logging.SetLogger(prettylog.New(&warnings, prettylog.Options{Format: prettylog.FormatPlain, Verbosity: prettylog.Normal}))
			t.Cleanup(restore)
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				var calls []string // written only by the stop itself
				var draining, givenUp atomic.Bool
				call := func(name string) {
					if name != "ping" || !slices.Contains(calls, "ping") {
						calls = append(calls, name)
					}
				}
				reply := func(ctx context.Context, name string, f func(context.Context) error) error {
					if f == nil {
						t.Errorf("unexpected call: %s", name)
						return nil
					}
					return f(ctx)
				}
				spaceStopControl = func(ctx context.Context, _ *spaceconfig.Bootstrap, method string, _ io.Writer) error {
					switch method {
					case "control.drain":
						draining.Store(true)
						defer draining.Store(false)
						err := tc.drain(ctx)
						givenUp.Store(ctx.Err() != nil)
						return err
					case "control.ping":
						call("ping")
						return reply(ctx, method, tc.ping)
					default:
						call(strings.TrimPrefix(method, "control."))
						if draining.Load() {
							t.Error("the space was reopened under an open drain")
						}
						return reply(ctx, method, tc.resume)
					}
				}
				stillClosed := func(step string) {
					if givenUp.Load() {
						t.Errorf("%s: the drain was given up, so the space is open again", step)
					}
				}
				spaceStopWorkloads = func(ctx context.Context, _ string, _ io.Writer, _ stopWorkloadsRequest) error {
					call("boxes")
					stillClosed("box stop")
					if _, limited := ctx.Deadline(); limited {
						t.Error("the box stop has a limit of its own")
					}
					return reply(ctx, "box stop", tc.helper)
				}
				gracefulVMStop = func(ctx context.Context, _ string) error {
					call("vm off")
					if got := time.Since(start); got != tc.vmOffAt {
						t.Errorf("VM stop after %s, want %s", got, tc.vmOffAt)
					}
					if deadline, _ := ctx.Deadline(); time.Until(deadline) != 2*time.Minute {
						t.Errorf("the VM stop has %s left, want its full two minutes", time.Until(deadline))
					}
					stillClosed("VM stop")
					return nil
				}
				forceVMStop = func(context.Context, string) error { t.Error("the VM stop was forced"); return nil }
				if tc.cancelAt != 0 {
					time.AfterFunc(tc.cancelAt, cancel)
				}
				err := stopControllerSpace(ctx, &spaceconfig.Bootstrap{Name: "work"}, io.Discard, true)
				if draining.Load() {
					t.Error("the drain call outlived the stop")
				}
				if tc.cancelAt == 0 && err != nil || tc.cancelAt != 0 && !errors.Is(err, context.Canceled) {
					t.Errorf("result: %v", err)
				}
				if !slices.Equal(calls, tc.want) {
					t.Errorf("calls %q, want %q", calls, tc.want)
				}
			})
			got := warnings.String()
			if tc.warning != "" && !strings.Contains(got, tc.warning) || tc.warning == "" && strings.Contains(got, "warning:") {
				t.Errorf("warnings %q, want %q", got, tc.warning)
			}
		})
	}
}

// The operation that keeps the drain waiting can hold the space's own lock.
// The boxes stop without it; once it is free, their last reports are saved.
func TestSpaceStopSavesReportsWhenTheLockIsFreeAfterTheStops(t *testing.T) {
	const reported = "7c9e6679-7425-40de-944b-e07fc1f90ae7"
	for _, tc := range []struct {
		name  string
		free  int // the try that gets the lock
		tries int
		saved bool
	}{{"free at the start", 1, 1, true}, {"free after the stops", 2, 2, true}, {"busy to the end", 3, 2, false}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newObserveFixture(t)
			calls := installStopAgentboxRuntimeHooks(t, nil)
			previous := lifecycleTryNativeStop
			t.Cleanup(func() { lifecycleTryNativeStop = previous })
			lifecycleTryNativeStop = func(context.Context, *container.Client, string, bool) (bool, *agentbox.NativeRetirement, error) {
				return false, nil, nil
			}
			cfg := claudeBox()
			if _, err := f.planObserved(cfg, sessionStartOptions{}); err != nil {
				t.Fatal(err)
			}
			f.reports[1] = []observe.Observation{{Offset: 10, Event: "SessionStart", SessionID: reported, Source: "clear", AgentTS: time.Unix(10, 0).UTC()}}
			resolve := resolveTeardownBoxes
			t.Cleanup(func() { resolveTeardownBoxes = resolve })
			resolveTeardownBoxes = func(context.Context, string) ([]boxstate.Box, error) {
				return []boxstate.Box{{Name: cfg.Name, Config: cfg, Container: &container.Container{Name: cfg.Name, Status: "Up 2 hours"}}}, nil
			}
			tries, released := 0, 0
			hold := func(ctx context.Context) (context.Context, func()) {
				if tries++; tries < tc.free {
					return ctx, func() {}
				}
				if tries == 2 && !slices.Contains(*calls, "stop-container") {
					t.Error("the lock was tried again before the boxes had stopped")
				}
				return held(ctx), func() { released++ }
			}
			if err := (stopWorkloadsRequest{}).run(t.Context(), cfg.Space, hold, io.Discard, nil); err != nil {
				t.Fatal(err)
			}
			rec, ok, err := agentsession.Load(cfg.Space, cfg.Name)
			if err != nil || !ok {
				t.Fatal(ok, err)
			}
			saved := rec.Observed != nil && rec.Observed.ID == reported
			if tries != tc.tries || saved != tc.saved || saved != (released == 1) || !slices.Contains(*calls, "stop-container") {
				t.Fatalf("%d tries, %d released, saved %t, calls %v", tries, released, saved, *calls)
			}
		})
	}
}
