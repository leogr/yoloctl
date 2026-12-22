package main

import (
	"bytes"
	"context"
	"encoding/json"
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
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/session"
	"gopkg.in/yaml.v3"
)

// sessionStepFixture extends the replacement fixture for the reported
// `box set --unconfined-network`: the real set flags, manifest save, reconcile
// decision and managed teardown boundary run; the VM is faked.
func sessionStepFixture(t *testing.T, agent string) *replacementFixture {
	t.Helper()
	f := newReplacementFixture(t)
	f.cfg.Agent = agent
	if err := f.cfg.Save(); err != nil {
		t.Fatal(err)
	}
	ensureVMBinaryFn = func(context.Context, *container.Client) error {
		if f.cleanups != 0 || len(f.inner.calls) != 0 {
			t.Fatal("session preparation ran after the container changed")
		}
		f.preparations++
		return nil
	}
	f.onSession = func(ctx context.Context, space, name string) error {
		if !spaceOperationHeld(ctx) || ctx.Value(preparedSessionBinaryKey{}) != space || container.ExpectedRunsFrom(ctx) == nil {
			t.Fatal("the session request lost its space guard, preparation or expected runs")
		}
		if len(f.inner.calls) != 1 {
			t.Fatalf("the session was requested before the one allocation: %v", f.inner.calls)
		}
		lock, err := agentsession.LockBox(space, name) // released by the caller
		if err != nil {
			return err
		}
		lock.Release()
		return nil
	}
	return f
}

// inSync makes the observed container match the saved declaration.
func (f *replacementFixture) inSync() {
	f.t.Helper()
	image, _, err := agentbox.ResolvedImage(f.cfg)
	if err != nil {
		f.t.Fatal(err)
	}
	policy, err := agentbox.ComposePolicy(f.cfg)
	if err != nil {
		f.t.Fatal(err)
	}
	f.actual = agentbox.ActualState{Exists: true, Image: image, PolicyContent: policy, ReadOnlyWD: true,
		BrowserMountVerified: true, UnconfinedNetwork: f.cfg.UnconfinedNetwork}
}

func (f *replacementFixture) saveUnconfined() {
	f.t.Helper()
	f.cfg.UnconfinedNetwork = true
	if err := f.cfg.Save(); err != nil {
		f.t.Fatal(err)
	}
}

func (f *replacementFixture) setUnconfined() error {
	on := true
	ctx := container.WithExpectedRuns(held(f.t.Context()))
	return runSet(ctx, io.Discard, "work", "coder", setOptions{UnconfinedNetwork: &on})
}

func TestSetRequestsTheAgentSessionAfterAllocation(t *testing.T) {
	for _, agent := range []string{"opencode", "pi"} {
		for _, tc := range []struct {
			name     string
			arrange  func(*replacementFixture)
			calls    []string
			sessions int
			fails    bool
		}{
			{"missing container", func(f *replacementFixture) { f.actual = agentbox.ActualState{} }, []string{"create"}, 1, false},
			{"confined container", func(f *replacementFixture) { f.inSync() }, []string{"recreate"}, 1, false},
			{"saved value with drift", func(f *replacementFixture) { f.inSync(); f.saveUnconfined() }, nil, 0, false},
			{"saved value in sync", func(f *replacementFixture) { f.saveUnconfined(); f.inSync() }, nil, 0, false},
			{"saved value with policy drift", func(f *replacementFixture) {
				f.saveUnconfined()
				f.inSync()
				f.actual.PolicyContent = []byte("old policy")
			}, nil, 0, false},
			{"failed apply", func(f *replacementFixture) { f.inSync(); f.failWith = errors.New("the container did not come back") }, []string{"recreate"}, 0, true},
			{"agentless", func(f *replacementFixture) {
				f.cfg.Agent, f.cfg.Account = "none", "none"
				if err := f.cfg.Save(); err != nil {
					f.t.Fatal(err)
				}
				f.actual = agentbox.ActualState{}
			}, []string{"create"}, 0, false},
		} {
			t.Run(agent+"/"+tc.name, func(t *testing.T) {
				f := sessionStepFixture(t, agent)
				tc.arrange(f)
				err := f.setUnconfined()
				if (err != nil) != tc.fails || !slices.Equal(f.inner.calls, tc.calls) || f.sessions != tc.sessions {
					t.Fatalf("calls=%v sessions=%d: %v", f.inner.calls, f.sessions, err)
				}
				if tc.sessions == 1 && f.preparations != 1 {
					t.Fatalf("preparations=%d, want one before the allocation", f.preparations)
				}
				if tc.sessions == 0 && len(tc.calls) == 0 && f.preparations != 0 {
					t.Fatalf("an in-sync set prepared a session")
				}
			})
		}
	}
}

// A session failure after a successful replacement keeps the typed startup
// error; it is not reported as a failed apply of the saved declaration.
func TestSetSessionFailureKeepsTheAppliedContainer(t *testing.T) {
	f := sessionStepFixture(t, "opencode")
	f.inSync()
	cause := errors.New("holder refused")
	f.onSession = func(context.Context, string, string) error { return cause }
	err := f.setUnconfined()
	var startErr *agentSessionStartError
	if !errors.As(err, &startErr) || !errors.Is(err, cause) || classifyError(err) != exitRuntime ||
		!slices.Equal(f.inner.calls, []string{"recreate"}) || f.sessions != 1 {
		t.Fatalf("calls=%v sessions=%d: %v", f.inner.calls, f.sessions, err)
	}
	saved, loadErr := agentbox.Load("work", "coder")
	if loadErr != nil || !saved.UnconfinedNetwork {
		t.Fatalf("saved declaration = %+v, %v", saved, loadErr)
	}
}

func TestEditRequestsTheAgentSessionAfterAllocation(t *testing.T) {
	operator := controller.Principal{Box: "operator", Incarnation: "tested"}
	for _, route := range []string{"local editor", "controller as host", "controller as operator"} {
		t.Run(route, func(t *testing.T) {
			f := sessionStepFixture(t, "opencode")
			f.actual = agentbox.ActualState{}
			var err error
			if route == "local editor" {
				err = f.editReplacement()
			} else {
				before, marshalErr := yaml.Marshal(f.cfg)
				if marshalErr != nil {
					t.Fatal(marshalErr)
				}
				payload, marshalErr := json.Marshal(editDocument{Revision: "current", Data: append(slices.Clone(before), "unconfined_network: true\n"...)})
				if marshalErr != nil {
					t.Fatal(marshalErr)
				}
				oldDoc, oldSync, oldValidate, oldGuard := controllerDocumentFn, syncNativeChatRolesFn, revalidateOperatorFn, operatorManagedServerTargetFn
				t.Cleanup(func() {
					controllerDocumentFn, syncNativeChatRolesFn, revalidateOperatorFn, operatorManagedServerTargetFn = oldDoc, oldSync, oldValidate, oldGuard
				})
				controllerDocumentFn = func(string, string, string) (editDocument, error) {
					return editDocument{Revision: "current", Data: before}, nil
				}
				syncNativeChatRolesFn = func(context.Context, string) error { return nil }
				revalidateOperatorFn = func(context.Context) error { return nil }
				guards := 0
				operatorManagedServerTargetFn = func(ctx context.Context, _, _ string) (bool, error) {
					guards++
					if !currentControllerPrincipal(ctx).Admin() && !spaceOperationHeld(ctx) {
						t.Fatal("operator target selection ran without the edit's space guard")
					}
					return false, nil
				}
				ctx := controller.WithEffectGate(t.Context(), func(context.Context, controller.EffectIntent) error { return nil })
				if route == "controller as operator" {
					ctx = withControllerPrincipal(ctx, operator)
				}
				_, err = runControllerDocument(ctx, controller.Request{Method: "box.edit.apply", Space: "work", Args: []string{"coder"}, Payload: payload}, "")
				if err == nil && guards != 2 {
					t.Fatalf("operator guard calls=%d, want preparation and start", guards)
				}
			}
			if err != nil || !slices.Equal(f.inner.calls, []string{"create"}) || f.sessions != 1 || f.preparations != 1 {
				t.Fatalf("calls=%v preparations=%d sessions=%d: %v", f.inner.calls, f.preparations, f.sessions, err)
			}
		})
	}
}

// The allocation's own run is the one the detached session binds: the fake
// apply starts the replacement through the client, so the operation records
// that run, and the real ensure checks it after the box lock is released. A
// stop or a new start in that gap ends the attempt without a restart or a
// holder; the unchanged run gets one connect, then one tracked session.
func TestSetAndEditSessionBindsTheAllocatedRun(t *testing.T) {
	operator := controller.Principal{Box: "operator", Incarnation: "tested"}
	for _, route := range []string{"set", "controller as host", "controller as operator"} {
		for _, outcome := range []string{"same run", "stopped", "changed start time"} {
			t.Run(route+"/"+outcome, func(t *testing.T) {
				// The identity fixture models the holder probes a tracked
				// launch reads; the start fixture then owns the box config.
				identity := newIdentityFixture(t)
				dir := setupAgentStartFixture(t)
				cfg, err := agentbox.Load("default", "coder")
				if err != nil {
					t.Fatal(err)
				}
				// The default resume policy tracks the conversation, so the
				// session reacquires the box lock in beginTrackedSession with
				// the delivered context.
				cfg.AgentSession = nil
				if err := cfg.Save(); err != nil {
					t.Fatal(err)
				}
				if tracking, _, err := sessionTrackingFor(cfg); err != nil || tracking == nil {
					t.Fatalf("fixture box is not tracked: %v", err)
				}
				started := filepath.Join(dir, "started")
				var steps []string
				var allocated container.Run
				replacement := &chatMemberEventApplier{start: func(ctx context.Context) error {
					steps = append(steps, "allocation")
					if err := container.New("default").Start(ctx, "coder"); err != nil {
						return err
					}
					var ok bool
					if allocated, ok = container.ExpectedRunsFrom(ctx).Started("coder"); !ok || allocated.StartedAt == "" {
						t.Fatalf("the allocation did not record its run: %+v", allocated)
					}
					return nil
				}}
				oldRuntime, oldPreflight := managedReconcileRuntime, preflightManagedReconcile
				oldConnect, oldHolder, oldTail := connectStartedChatParticipantFn, startHolderUnitFn, startSessionWithoutAttachFn
				oldDoc, oldSync, oldValidate, oldGuard := controllerDocumentFn, syncNativeChatRolesFn, revalidateOperatorFn, operatorManagedServerTargetFn
				t.Cleanup(func() {
					managedReconcileRuntime, preflightManagedReconcile = oldRuntime, oldPreflight
					connectStartedChatParticipantFn, startHolderUnitFn, startSessionWithoutAttachFn = oldConnect, oldHolder, oldTail
					controllerDocumentFn, syncNativeChatRolesFn, revalidateOperatorFn, operatorManagedServerTargetFn = oldDoc, oldSync, oldValidate, oldGuard
				})
				actual := agentbox.ActualState{}
				stubMissingChangeState(t)
				managedReconcileRuntime = func(*container.Client, io.Writer) (agentbox.StateInspector, agentbox.Applier) {
					return fixedInspector{state: &actual}, replacement
				}
				preflightManagedReconcile = func(context.Context, *container.Client, *agentbox.Config) (func(bool) error, error) {
					return nil, nil
				}
				connectStartedChatParticipantFn = func(context.Context, *agentbox.Config, io.Writer) { steps = append(steps, "connect") }
				startHolderUnitFn = func(_ context.Context, _ *container.Client, spec session.UnitSpec) error {
					steps = append(steps, "holder")
					identity.unit["coder"] = true
					identity.marker["coder"] = session.Marker{StartedAt: time.Unix(100, 0), HolderPID: 7, LaunchToken: spec.LaunchToken}
					return writeStartFixtureHolder(dir, spec.LaunchToken)
				}
				startSessionWithoutAttachFn = func(ctx context.Context, c *container.Client, space, name string, w io.Writer, noAutoupdate, updated bool, launch sessionStartOptions) error {
					if run, ok := container.ExpectedRunsFrom(ctx).Started(name); !ok || run != allocated {
						t.Fatalf("the session lost the allocated run: %+v, want %+v", run, allocated)
					}
					switch outcome {
					case "stopped":
						if err := os.Remove(started); err != nil {
							t.Fatal(err)
						}
					case "changed start time":
						path := filepath.Join(dir, "same-running.json")
						raw, err := os.ReadFile(path)
						if err != nil {
							t.Fatal(err)
						}
						if err := os.WriteFile(path, bytes.ReplaceAll(raw, []byte("2026-12-10T00:00:00Z"), []byte("2026-12-10T01:00:00Z")), 0o600); err != nil {
							t.Fatal(err)
						}
					}
					return oldTail(ctx, c, space, name, w, noAutoupdate, updated, launch)
				}
				if route == "set" {
					on := true
					ctx := container.WithExpectedRuns(held(t.Context()))
					err = runSet(ctx, io.Discard, "default", "coder", setOptions{UnconfinedNetwork: &on})
				} else {
					before, marshalErr := yaml.Marshal(cfg)
					if marshalErr != nil {
						t.Fatal(marshalErr)
					}
					payload, marshalErr := json.Marshal(editDocument{Revision: "current", Data: append(slices.Clone(before), "unconfined_network: true\n"...)})
					if marshalErr != nil {
						t.Fatal(marshalErr)
					}
					controllerDocumentFn = func(string, string, string) (editDocument, error) {
						return editDocument{Revision: "current", Data: before}, nil
					}
					syncNativeChatRolesFn = func(context.Context, string) error { return nil }
					revalidateOperatorFn = func(context.Context) error { return nil }
					operatorManagedServerTargetFn = func(ctx context.Context, _, _ string) (bool, error) {
						if !spaceOperationHeld(ctx) {
							t.Fatal("operator target selection ran without the edit's space guard")
						}
						return false, nil
					}
					ctx := controller.WithEffectGate(t.Context(), func(context.Context, controller.EffectIntent) error { return nil })
					if route == "controller as operator" {
						ctx = withControllerPrincipal(ctx, operator)
					}
					_, err = runControllerDocument(ctx, controller.Request{Method: "box.edit.apply", Space: "default", Args: []string{"coder"}, Payload: payload}, "")
				}
				if outcome == "same run" {
					rec, ok, loadErr := agentsession.Load("default", "coder")
					if err != nil || strings.Join(steps, " ") != "allocation connect holder" || loadErr != nil || !ok || rec.Launch == nil {
						t.Fatalf("steps=%v record=%v/%v: %v", steps, ok, loadErr, err)
					}
					return
				}
				if !stoppedDuring(err) || strings.Join(steps, " ") != "allocation connect" {
					t.Fatalf("the session escaped the run check: steps=%v: %v", steps, err)
				}
				if _, statErr := os.Stat(started); outcome == "stopped" && !os.IsNotExist(statErr) {
					t.Fatalf("the stopped run was started again: %v", statErr)
				}
			})
		}
	}
}
