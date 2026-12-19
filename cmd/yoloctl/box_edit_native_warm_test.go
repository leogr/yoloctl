package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/accountstate"
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentboximage"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/port"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/strictyaml"
	vmhost "github.com/leogr/yoloctl/internal/vm"
)

// box edit/set check the image before effects, then the reconcile's creation
// preflight checks it again after apply began. On a native box both checks
// must use the native creation mode: the first retains the preparation the
// second requires, so the first apply succeeds instead of reporting "native
// image recipe changed after apply began" on every edit.
func TestNativeBoxEditPreEffectCheckRetainsWhatReconcileRequires(t *testing.T) {
	if os.Getenv("YOLOCTL_TEST_NATIVE_BOX_EDIT_WARM") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestNativeBoxEditPreEffectCheckRetainsWhatReconcileRequires$", "-test.v")
		cmd.Env = append(os.Environ(), "YOLOCTL_TEST_NATIVE_BOX_EDIT_WARM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("native context fixture: %v\n%s", err, out)
		}
		return
	}
	disk := t.TempDir()
	if err := spaceenv.Configure(spaceenv.Context{Schema: 1, Space: "work", DiskID: strings.Repeat("a", 32), DiskUUID: "fixture", DiskMount: disk, ConfigDir: filepath.Join(disk, "config"), CatalogDir: spaceenv.CatalogRoot, HostConfigRoot: filepath.Join(disk, "host"), UID: 1000, GID: 1000, Bundle: "fixture", Generation: "fixture"}); err != nil {
		t.Fatal(err)
	}
	cfg := &agentbox.Config{Name: "showcase"}
	f := newNativeWorkerImageFixture(t)
	base := context.WithValue(t.Context(), warmKey{}, f.state)
	p := agentboximage.PreparedContext{DesiredRef: "local/showcase:cached", BaseRef: "local/showcase:cached"}

	// First pass: the edit's pre-effect check (the mode the edit now uses)
	// asks for retention even though the image is cached.
	edit := defaultCreationContext(base, cfg)
	var needed *imageWarmNeeded
	if err := requireWarmImage(edit, nil, p); !errors.As(err, &needed) || !needed.retain {
		t.Fatal("edit pre-effect check did not request native retention", err)
	}
	if err := f.state.prepareNativeCreationImage(edit, needed.prepared); err != nil {
		t.Fatal(err)
	}
	// Re-entered pass: the pre-effect check passes, then apply begins.
	if err := requireWarmImage(edit, nil, p); err != nil {
		t.Fatal("retained preparation unusable before apply", err)
	}
	f.state.applied = true
	// The reconcile's creation preflight after the save finds that preparation.
	reconcile := defaultCreationContext(base, cfg)
	if err := requireWarmImage(reconcile, nil, p); err != nil {
		t.Fatal("first apply after an edit refused", err)
	}
	if _, handled, err := f.state.consume(reconcile, p); err != nil || !handled {
		t.Fatal("recreation could not consume the edit's preparation", handled, err)
	}
}

// The pre-effect checks of box edit, box set and mutate-and-reconcile must
// not drop back to the plain request context (the original bug).
func TestBoxMutationPreEffectChecksUseTheCreationMode(t *testing.T) {
	for _, name := range []string{"controller_documents.go", "agentbox_reconcile.go"} {
		raw, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "warmBoxBeforeEffects(ctx,") {
			t.Errorf("%s runs a pre-effect image check outside defaultCreationContext", name)
		}
	}
}

// Exercise the real prepared-worker loop, the set mutation wrapper and the
// native editor worker. Only the disposable lock, engine observations and
// effects, storage identity and image-controller replies are substituted.
func TestNativeBoxPolicyAndPortEditsPrepareBeforeAdmission(t *testing.T) {
	const child = "YOLOCTL_TEST_NATIVE_BOX_POLICY_WARM"
	if os.Getenv(child) != "1" {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestNativeBoxPolicyAndPortEditsPrepareBeforeAdmission$")
		cmd.Env = append(os.Environ(), child+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("native fixture: %v\n%s", err, out)
		}
		return
	}
	store, _ := nativeTeamAdmissionFixture(t)
	space, err := spaceconfig.Load(store.Space)
	if err != nil {
		t.Fatal(err)
	}
	workdir, exists, err := agentbox.NewHostWorkdir(space.DefaultWorkdir)
	if err != nil || !exists {
		t.Fatalf("fixture workdir: %v", err)
	}
	for _, tc := range []struct {
		name, method     string
		ports, loseImage bool
	}{
		{name: "set-policy", method: "box.set"},
		{name: "edit-policy", method: "box.edit.apply"},
		{name: "edit-port", method: "box.edit.apply", ports: true},
		{name: "set-post-save-image-change", method: "box.set", loseImage: true},
		{name: "edit-post-save-image-change", method: "box.edit.apply", loseImage: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &agentbox.Config{Name: tc.name, ID: agentbox.NewIdentity(), Space: store.Space, Agent: "claude", Account: "fixture", Image: "local/showcase:cached", Workdir: workdir, AgentSession: &agentbox.AgentSession{Resume: agentbox.AgentSessionResumeManual}}
			if _, _, err := applyAgentStateMount(cfg); err != nil {
				t.Fatal(err)
			}
			if err := cfg.Save(); err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(cfg.Path())
			if err != nil {
				t.Fatal(err)
			}
			actual, err := agentbox.ExpectedActual(cfg)
			if err != nil {
				t.Fatal(err)
			}
			stubObservedChangeState(t, func() agentbox.ActualState { return actual })
			next := *cfg
			if tc.ports {
				next.Ports = []agentbox.Port{{Published: 9011, Target: 9011}}
			} else {
				next.Capabilities = append(slices.Clone(cfg.Capabilities), "network.go-modules")
			}
			f := newNativeWorkerImageFixture(t)
			f.state.enabled, f.state.imagesEnabled = true, true
			f.state.call = func(ctx context.Context, req controller.ImageRequest) (controller.ImageReply, error) {
				if req.Action == "check-desired" {
					return controller.ImageReply{}, nil
				}
				return f.call(ctx, req)
			}
			oldSpace, oldEdit, oldBox := acquireSpaceOperationLockFn, lockControllerDocument, lockSessionBoxFn
			oldSync, oldConnect := syncNativeChatRolesFn, connectStartedChatParticipantFn
			oldDoc, oldState := controllerDocumentFn, accountStateOperation
			oldResolver, oldForwards, oldStore := newBoxStateResolver, footprintForwards, nativeChatStoreFn
			oldPreflight, oldRuntime := preflightManagedReconcile, managedReconcileRuntime
			t.Cleanup(func() {
				acquireSpaceOperationLockFn, lockControllerDocument, lockSessionBoxFn = oldSpace, oldEdit, oldBox
				syncNativeChatRolesFn, connectStartedChatParticipantFn = oldSync, oldConnect
				controllerDocumentFn, accountStateOperation = oldDoc, oldState
				newBoxStateResolver, footprintForwards, nativeChatStoreFn = oldResolver, oldForwards, oldStore
				preflightManagedReconcile, managedReconcileRuntime = oldPreflight, oldRuntime
			})
			locked := false
			acquireSpaceOperationLockFn = func(context.Context, string) (func(), error) {
				if locked {
					t.Fatal("fixture guard acquired twice")
				}
				locked = true
				return func() { locked = false }, nil
			}
			lockControllerDocument = func(ctx context.Context, space string, entity func() (func(), error)) (func(), error) {
				release, err := acquireSpaceOperationLockFn(ctx, space)
				if err != nil {
					return nil, err
				}
				unlock, err := entity()
				if err != nil {
					release()
					return nil, err
				}
				return func() { unlock(); release() }, nil
			}
			lockSessionBoxFn = func(string, string) (*agentsession.BoxLock, error) { return &agentsession.BoxLock{}, nil }
			syncNativeChatRolesFn = func(context.Context, string) error { return nil }
			connectStartedChatParticipantFn = func(context.Context, *agentbox.Config, io.Writer) {}
			controllerDocumentFn = func(string, string, string) (editDocument, error) {
				raw, err := os.ReadFile(cfg.Path())
				return editDocument{Revision: "current", Data: raw}, err
			}
			accountStateOperation = func(context.Context, string, accountstate.Request) (accountstate.Result, error) {
				return accountstate.Result{}, nil
			}
			containerID := strings.Repeat("d", 64)
			labels := agentbox.LabelSpace + "=" + cfg.Space + "," + agentbox.LabelAgentbox + "=" + cfg.Name + "," + agentbox.LabelAgent + "=" + cfg.Agent + "," + agentbox.LabelAccount + "=" + cfg.Account
			newBoxStateResolver = func() boxstate.Resolver {
				return boxstate.Resolver{
					ListSpaces: func(context.Context) ([]vmhost.Instance, error) {
						return []vmhost.Instance{{Name: cfg.Space, Status: "Running"}}, nil
					},
					ListContainers: func(context.Context, string) ([]container.Container, error) {
						return []container.Container{{ID: containerID, Name: cfg.Name, Status: "Up 1 minute", Labels: labels}}, nil
					},
				}
			}
			footprintForwards = func(context.Context, string, string) ([]port.Spec, error) { return nil, nil }
			nativeChatStoreFn = func() (managedchat.Store, error) { return store, nil }
			inner := &fakeManagedInner{}
			cleanups, storage, preflights := 0, 0, 0
			var restartTargets []string
			managedReconcileRuntime = func(*container.Client, io.Writer) (agentbox.StateInspector, agentbox.Applier) {
				return fixedInspector{state: &actual}, managedApplier{
					inner: inner,
					inspect: func(_ context.Context, name string) (*container.Details, error) {
						if name != cfg.Name {
							t.Fatalf("restart selected another box %q", name)
						}
						restartTargets = append(restartTargets, containerID)
						return &container.Details{ID: containerID, Name: name, Running: true, Labels: actual.Labels}, nil
					},
					cleanup: func(context.Context, *agentbox.Config) (bool, error) { cleanups++; return true, nil },
				}
			}
			preflightManagedReconcile = func(ctx context.Context, client *container.Client, saved *agentbox.Config) (func(bool) error, error) {
				preflights++
				if !f.state.applied || !locked {
					t.Fatal("reconcile preflight preceded admission")
				}
				value, err := agentbox.Load(saved.Space, saved.Name)
				if err != nil || !slices.Equal(value.Capabilities, next.Capabilities) || !slices.Equal(value.Ports, next.Ports) {
					t.Fatalf("preflight did not see saved settings: %v", err)
				}
				prepare, err := prepareReconcileRuntime(ctx, client, saved, func(context.Context) error { storage++; return nil })
				if err != nil {
					return nil, err
				}
				return func(allocating bool) error {
					if allocating {
						t.Fatal("existing container would be replaced")
					}
					return prepare(false)
				}, nil
			}
			gates, retainedAtGate, passes := 0, 0, 0
			ctx := context.WithValue(t.Context(), controllerRequestKey{}, tc.name)
			ctx = controller.WithEffectGate(ctx, func(ctx context.Context, intent controller.EffectIntent) error {
				gates++
				retainedAtGate = len(f.state.entries)
				if !locked || !spaceOperationHeld(ctx) {
					t.Fatal("effects admitted without operation guard")
				}
				current, err := os.ReadFile(cfg.Path())
				if err != nil || !bytes.Equal(current, before) {
					t.Fatalf("admission followed declaration write: %v", err)
				}
				// Simulate the worker's checkpoint acknowledgement. A genuinely
				// changed recipe after this point must fail without replaying set.
				f.state.applied = true
				if tc.loseImage {
					clear(f.state.entries)
				}
				return nil
			})
			request := controller.Request{ID: tc.name, Method: tc.method, Space: cfg.Space, Args: []string{cfg.Name}, Dash: -1}
			if tc.method == "box.edit.apply" {
				raw, err := strictyaml.Marshal(&next)
				if err != nil {
					t.Fatal(err)
				}
				request.Payload, err = json.Marshal(editDocument{Revision: "current", Data: raw})
				if err != nil {
					t.Fatal(err)
				}
			}
			err = runPreparedControllerWorker(ctx, controller.WorkerInput{Request: request}, f.state, func(ctx context.Context, work controller.WorkerInput) error {
				passes++
				f.executing = true
				defer func() { f.executing = false }()
				if work.Request.Method == "box.edit.apply" {
					_, err := runControllerDocument(ctx, work.Request, "fixture")
					return err
				}
				root := newRootCmd()
				root.SilenceErrors, root.SilenceUsage = true, true
				root.SetArgs([]string{"box", "set", cfg.Name, "--space", cfg.Space, "--capability", "network.go-modules"})
				return root.ExecuteContext(ctx)
			})
			if passes != 2 || gates != 1 || retainedAtGate != 1 || len(f.recipes) != 1 || len(f.publications) != 0 || preflights != 1 || locked {
				t.Fatalf("preparation/admission order: passes=%d gates=%d retained=%d preflights=%d actions=%v error=%v", passes, gates, retainedAtGate, preflights, f.actions, err)
			}
			saved, loadErr := agentbox.Load(cfg.Space, cfg.Name)
			if loadErr != nil || saved.ID != cfg.ID || !slices.Equal(saved.Capabilities, next.Capabilities) || !slices.Equal(saved.Ports, next.Ports) {
				t.Fatalf("requested settings not saved: %v", loadErr)
			}
			if tc.loseImage {
				if err == nil || !strings.Contains(err.Error(), "native image recipe changed after apply began") || !strings.Contains(err.Error(), "inspect the current box state and fix the cause before running yoloctl box reconcile "+cfg.Name+" --space "+cfg.Space) || strings.Contains(err.Error(), "run the command again") || len(inner.calls) != 0 || len(restartTargets) != 0 || cleanups != 0 || storage != 0 {
					t.Fatalf("post-save failure: %v, effects %v", err, inner.calls)
				}
				return
			}
			want, wantCleanup, wantTargets := []string{"restart"}, 1, []string{containerID}
			if tc.ports {
				want, wantCleanup, wantTargets = []string{"add-port"}, 0, nil
			}
			if err != nil || !slices.Equal(inner.calls, want) || !slices.Equal(restartTargets, wantTargets) || cleanups != wantCleanup || storage != 1 {
				t.Fatalf("existing container apply: %v, calls=%v targets=%v cleanup=%d storage=%d", err, inner.calls, restartTargets, cleanups, storage)
			}
		})
	}
}
