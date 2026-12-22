package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/leogr/yoloctl/internal/account"
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/container"
	"gopkg.in/yaml.v3"
)

// replacementFixture drives the real edit and chat reconcile seams of a
// tracked Claude box with only the VM faked: the inspector reports the
// observed container, the managed applier's session cleanup removes the
// holder evidence, and the inner applier records lifecycle calls.
type replacementFixture struct {
	*identityFixture
	cfg      *agentbox.Config
	actual   agentbox.ActualState
	inner    *fakeManagedInner
	failWith error
	cleanups int
	// cleanupFails makes the session cleanup fail to prove the launch ended:
	// the holder unit and marker stay.
	cleanupFails bool
	// sessions counts the detached session requests after a replacement;
	// onSession, when set, performs one.
	sessions     int
	preparations int
	onSession    func(ctx context.Context, space, name string) error
}

type fixedInspector struct{ state *agentbox.ActualState }

func (i fixedInspector) Inspect(context.Context, *agentbox.Config) (agentbox.ActualState, error) {
	return *i.state, nil
}

// failingInner fails the inner Recreate after the managed cleanup ran, as a
// replacement whose new container never came up.
type failingInner struct {
	*fakeManagedInner
	err error
}

func (f failingInner) Recreate(ctx context.Context, c *agentbox.Config, p []byte) error {
	_ = f.fakeManagedInner.Recreate(ctx, c, p)
	return f.err
}

// Restart fails after the managed cleanup ran, as a policy reload whose
// container never came back.
func (f failingInner) Restart(ctx context.Context, c *agentbox.Config, p []byte) error {
	_ = f.fakeManagedInner.Restart(ctx, c, p)
	return f.err
}

func (f failingInner) RemovePortForward(ctx context.Context, c *agentbox.Config, p agentbox.Port) error {
	_ = f.fakeManagedInner.RemovePortForward(ctx, c, p)
	return f.err
}

func newReplacementFixture(t *testing.T) *replacementFixture {
	t.Helper()
	f := &replacementFixture{identityFixture: newIdentityFixture(t), inner: &fakeManagedInner{}}
	saveSpaceForTest(t, "work", t.TempDir())
	if err := account.New("work", "main").Save(); err != nil {
		t.Fatal(err)
	}
	f.cfg = claudeBox()
	f.cfg.ID = agentbox.NewIdentity()
	f.cfg.Image = defaultAgentboxImage
	f.cfg.Workdir = agentbox.NewEphemeralWorkdir()
	if err := f.cfg.Save(); err != nil {
		t.Fatal(err)
	}
	// An image drift makes the next reconcile replace the container.
	f.actual = agentbox.ActualState{Exists: true, Image: "img:old"}
	stubObservedChangeState(t, func() agentbox.ActualState { return f.actual })
	oldRuntime, oldPreflight := managedReconcileRuntime, preflightManagedReconcile
	managedReconcileRuntime = func(*container.Client, io.Writer) (agentbox.StateInspector, agentbox.Applier) {
		var inner agentbox.Applier = f.inner
		if f.failWith != nil {
			inner = failingInner{fakeManagedInner: f.inner, err: f.failWith}
		}
		return fixedInspector{state: &f.actual}, managedApplier{inner: inner, cleanup: func(_ context.Context, cfg *agentbox.Config) (bool, error) {
			f.cleanups++
			if f.cleanupFails {
				return false, nil
			}
			f.unit[cfg.Name] = false
			delete(f.marker, cfg.Name)
			return true, nil
		}}
	}
	preflightManagedReconcile = func(context.Context, *container.Client, *agentbox.Config) (func(bool) error, error) { return nil, nil }
	oldBinary, oldSession := ensureVMBinaryFn, startSessionWithoutAttachFn
	ensureVMBinaryFn = func(context.Context, *container.Client) error { return nil }
	startSessionWithoutAttachFn = func(ctx context.Context, _ *container.Client, space, name string, _ io.Writer, _, _ bool, _ sessionStartOptions) error {
		f.sessions++
		if f.onSession != nil {
			return f.onSession(ctx, space, name)
		}
		return nil
	}
	t.Cleanup(func() {
		managedReconcileRuntime, preflightManagedReconcile = oldRuntime, oldPreflight
		ensureVMBinaryFn, startSessionWithoutAttachFn = oldBinary, oldSession
	})
	return f
}

// A real edit requests exactly the allocation or policy restart the test
// exercises; formatting alone no longer reconciles a declaration.
func (f *replacementFixture) editReplacement() error {
	if f.actual.Exists {
		f.inSync()
	}
	next := *f.cfg
	next.UnconfinedNetwork = true
	return f.editDeclaration(&next)
}

func (f *replacementFixture) editPolicy() error {
	f.inSync()
	next := *f.cfg
	next.Capabilities = append(slices.Clone(next.Capabilities), "network.go-modules")
	return f.editDeclaration(&next)
}

func (f *replacementFixture) editDeclaration(next *agentbox.Config) error {
	f.t.Helper()
	dir := f.t.TempDir()
	editor := filepath.Join(dir, "editor")
	body, err := yaml.Marshal(next)
	if err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "next.yaml"), body, 0600); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(editor, []byte("#!/bin/sh\ncat \"$(dirname \"$0\")/next.yaml\" > \"$1\"\n"), 0700); err != nil {
		f.t.Fatal(err)
	}
	f.t.Setenv("EDITOR", editor)
	return runEdit(f.t.Context(), io.Discard, "work", "coder")
}

func (f *replacementFixture) reconcileReplacement() error {
	lock, err := lockSessionBoxFn(f.cfg.Space, f.cfg.Name)
	if err != nil {
		return err
	}
	defer lock.Release()
	ctx := agentbox.WithChatRecreate(container.WithExpectedRuns(f.t.Context()))
	_, err = reconcileManaged(ctx, lock, container.New(f.cfg.Space), f.cfg, io.Discard)
	return err
}

func (f *replacementFixture) record() *agentsession.Record {
	f.t.Helper()
	rec, ok, err := agentsession.Load("work", "coder")
	if err != nil || !ok {
		f.t.Fatalf("load record: ok=%v err=%v", ok, err)
	}
	return rec
}

// A known launched conversation survives a verified replacement through
// either seam. Box edit resumes the same ID itself once the box lock is
// released; the raw chat recreation leaves the launch to its caller.
func TestReplacementSeamsResumeKnownConversation(t *testing.T) {
	for _, seam := range []string{"box edit", "box reconcile"} {
		t.Run(seam, func(t *testing.T) {
			f := newReplacementFixture(t)
			first, err := f.launchOnce(f.cfg, sessionStartOptions{})
			if err != nil {
				t.Fatal(err)
			}
			replace := f.editReplacement
			if seam == "box reconcile" {
				replace = f.reconcileReplacement
			}
			var next *agentsession.Record
			f.onSession = func(ctx context.Context, space, _ string) error {
				if !spaceOperationHeld(ctx) || ctx.Value(preparedSessionBinaryKey{}) != space || container.ExpectedRunsFrom(ctx) == nil {
					t.Fatal("the session request lost its space guard, preparation or expected runs")
				}
				next, err = f.launchOnce(f.cfg, sessionStartOptions{})
				return err
			}
			if err := replace(); err != nil {
				t.Fatalf("replacement: %v", err)
			}
			if f.cleanups != 1 || !slices.Equal(f.inner.calls, []string{"recreate"}) {
				t.Fatalf("replacement did not run once: cleanups=%d calls=%v", f.cleanups, f.inner.calls)
			}
			if seam == "box edit" {
				if f.sessions != 1 || len(f.starts) != 2 || next == nil {
					t.Fatalf("box edit did not request its session once: requests=%d starts=%d", f.sessions, len(f.starts))
				}
			} else {
				if f.sessions != 0 || len(f.starts) != 1 {
					t.Fatal("the raw chat recreation launched a session")
				}
				next, err = f.launchOnce(f.cfg, sessionStartOptions{})
				if err != nil {
					t.Fatalf("next launch after replacement: %v", err)
				}
			}
			if next.Assigned.ID != first.Assigned.ID || !slices.Contains(f.starts[1], "--resume") || !slices.Contains(f.starts[1], first.Assigned.ID) {
				t.Fatalf("next launch did not resume %s: %v", first.Assigned.ID, f.starts[1])
			}
		})
	}
}

// policyDrift makes the next reconcile restart the container to reload its
// policy instead of recreating it.
func (f *replacementFixture) policyDrift() {
	f.t.Helper()
	image, _, err := agentbox.ResolvedImage(f.cfg)
	if err != nil {
		f.t.Fatal(err)
	}
	f.actual = agentbox.ActualState{Exists: true, Image: image, PolicyContent: []byte("old policy"), ReadOnlyWD: true}
}

// A policy restart (box set --capability, a policy-only edit) ends the
// launch at its session cleanup: the record closes with the restart detail
// and the next plain start resumes the same conversation.
func TestPolicyRestartClosesTheLaunchAndResumes(t *testing.T) {
	f := newReplacementFixture(t)
	first, err := f.launchOnce(f.cfg, sessionStartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.editPolicy(); err != nil {
		t.Fatalf("policy restart: %v", err)
	}
	if f.cleanups != 1 || !slices.Equal(f.inner.calls, []string{"restart"}) {
		t.Fatalf("the restart did not run once: cleanups=%d calls=%v", f.cleanups, f.inner.calls)
	}
	if rec := f.record(); rec.Launch.State != agentsession.StateClosed || rec.Launch.Detail != sessionEndedByRestart {
		t.Fatalf("the restart did not close the launch: %+v", rec.Launch)
	}
	next, err := f.launchOnce(f.cfg, sessionStartOptions{})
	if err != nil {
		t.Fatalf("next launch after the restart: %v", err)
	}
	if next.Assigned.ID != first.Assigned.ID || !slices.Contains(f.starts[1], "--resume") || !slices.Contains(f.starts[1], first.Assigned.ID) {
		t.Fatalf("next launch did not resume %s: %v", first.Assigned.ID, f.starts[1])
	}
}

// The cleanup is the proof, not the container operation: a restart or
// recreate that fails after a successful cleanup still closes the launch,
// so the next start resumes instead of refusing an uncertain one.
func TestReplacementFailingAfterCleanupClosesTheLaunch(t *testing.T) {
	for _, tc := range []struct {
		name, detail string
		drift        func(*replacementFixture)
	}{
		{"restart", sessionEndedByRestart, (*replacementFixture).policyDrift},
		{"recreate", sessionEndedByRecreate, func(*replacementFixture) {}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newReplacementFixture(t)
			first, err := f.launchOnce(f.cfg, sessionStartOptions{})
			if err != nil {
				t.Fatal(err)
			}
			tc.drift(f)
			f.failWith = errors.New("the container did not come back")
			edit := f.editReplacement
			if tc.name == "restart" {
				edit = f.editPolicy
			}
			if err := edit(); err == nil {
				t.Fatal("a failed container operation succeeded")
			}
			if rec := f.record(); rec.Launch.State != agentsession.StateClosed || rec.Launch.Detail != tc.detail {
				t.Fatalf("a proved cleanup did not close the launch: %+v", rec.Launch)
			}
			f.failWith = nil
			next, err := f.launchOnce(f.cfg, sessionStartOptions{})
			if err != nil {
				t.Fatalf("next launch: %v", err)
			}
			if next.Assigned.ID != first.Assigned.ID || !slices.Contains(f.starts[1], first.Assigned.ID) {
				t.Fatalf("next launch did not resume %s: %v", first.Assigned.ID, f.starts[1])
			}
		})
	}
}

// A failed holder withdrawal alone gives no proof. A successful replacement
// subsequently proves the previous run ended, even without an exit status.
func TestUnprovedCleanupRequiresReplacementEvidence(t *testing.T) {
	for _, seam := range []string{"box edit", "box reconcile"} {
		for _, failed := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/failed=%t", seam, failed), func(t *testing.T) {
				f := newReplacementFixture(t)
				first, err := f.launchOnce(f.cfg, sessionStartOptions{})
				if err != nil {
					t.Fatal(err)
				}
				f.cleanupFails = true
				replace := f.editReplacement
				if seam == "box reconcile" {
					replace = f.reconcileReplacement
				}
				want := agentsession.StateClosed
				if failed {
					f.failWith = errors.New("replacement not confirmed")
					want = agentsession.StateLaunched
				}
				if err := replace(); (err != nil) != failed {
					t.Fatalf("replacement: %v", err)
				}
				rec := f.record()
				if rec.Launch.State != want || rec.Launch.ExitCode != nil || rec.Assigned.ID != first.Assigned.ID {
					t.Fatalf("want %s preserving %q, got %+v", want, first.Assigned.ID, rec)
				}
			})
		}
	}
}

func TestReplacementClosesInterruptedFirstAssignment(t *testing.T) {
	f := newReplacementFixture(t)
	f.startErr = errors.New("lost reply")
	_, _ = f.launchOnce(f.cfg, sessionStartOptions{})
	old := f.record()
	f.startErr = nil
	if err := f.reconcileReplacement(); err != nil {
		t.Fatal(err)
	}
	if rec := f.record(); rec.Launch.State != agentsession.StateClosed || rec.Launch.ExitCode != nil {
		t.Fatalf("interrupted dispatch: %+v", rec.Launch)
	}
	if got, err := f.launchOnce(f.cfg, sessionStartOptions{}); err != nil || got.Launch.Token == old.Launch.Token {
		t.Fatalf("attempt after a proven end: %+v %v", got, err)
	}
}

// Without a replacement there is no proof: an in-sync box keeps its record
// and its live holder untouched.
func TestInSyncReconcileDoesNotSettle(t *testing.T) {
	f := newReplacementFixture(t)
	if _, err := f.launchOnce(f.cfg, sessionStartOptions{}); err != nil {
		t.Fatal(err)
	}
	image, _, err := agentbox.ResolvedImage(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	policy, err := agentbox.ComposePolicy(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	f.actual = agentbox.ActualState{Exists: true, Image: image, PolicyContent: policy, ReadOnlyWD: true, BrowserMountVerified: true}
	if err := f.reconcileReplacement(); err != nil {
		t.Fatal(err)
	}
	if f.cleanups != 0 || len(f.inner.calls) != 0 {
		t.Fatalf("in-sync reconcile replaced: cleanups=%d calls=%v", f.cleanups, f.inner.calls)
	}
	if rec := f.record(); rec.Launch.State != agentsession.StateLaunched {
		t.Fatalf("in-sync reconcile changed the launch: %+v", rec.Launch)
	}
}

// Chat --recreate of a member whose container is missing materializes it
// through the shared create path: no session cleanup runs, the creation is
// the proof, and the next launch resumes the same conversation.
func TestChatRecreateMaterializesMissingMemberAndResumes(t *testing.T) {
	f := newReplacementFixture(t)
	first, err := f.launchOnce(f.cfg, sessionStartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// The container and its holder are gone; no exit record was written.
	f.actual = agentbox.ActualState{}
	f.unit["coder"] = false
	delete(f.marker, "coder")
	if err := f.reconcileReplacement(); err != nil {
		t.Fatalf("materialization: %v", err)
	}
	if f.cleanups != 0 || !slices.Equal(f.inner.calls, []string{"create"}) {
		t.Fatalf("materialization did not create once: cleanups=%d calls=%v", f.cleanups, f.inner.calls)
	}
	if rec := f.record(); rec.Launch.State != agentsession.StateClosed || len(f.starts) != 1 {
		t.Fatalf("creation did not settle the launch without launching: %+v starts=%d", rec.Launch, len(f.starts))
	}
	next, err := f.launchOnce(f.cfg, sessionStartOptions{})
	if err != nil {
		t.Fatalf("next launch after materialization: %v", err)
	}
	if next.Assigned.ID != first.Assigned.ID || !slices.Contains(f.starts[1], "--resume") || !slices.Contains(f.starts[1], first.Assigned.ID) {
		t.Fatalf("next launch did not resume %s: %v", first.Assigned.ID, f.starts[1])
	}
}
