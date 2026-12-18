package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/session"
	"github.com/leogr/yoloctl/internal/spaceenv"
)

// managedApplier wraps the raw LiveApplier with session-aware cleanup before
// recreate and restart. Each launch is authorized first (guardPrivilegedLaunch),
// before this call's cleanup, build, stop or removal; the inner applier's own
// recovery starts belong to that one authorized operation.
type managedApplier struct {
	inner          agentbox.Applier
	client         *container.Client
	selectCreation func(*agentbox.Config) (agentbox.Applier, error)
	notice         io.Writer
	inspect        func(context.Context, string) (*container.Details, error)
	// cleanup reports ended when the holder is positively stopped and its
	// state (marker, tombstone, socket) removed; an error stops the operation.
	cleanup         func(context.Context, *agentbox.Config) (ended bool, err error)
	prepareRecreate func(context.Context) error
	// onSessionEnded records, under the caller's box lock, that the launch
	// ended. It runs right after a cleanup that proved it, before the
	// container operation, so a later failure cannot leave the record
	// claiming a launch whose evidence is gone.
	onSessionEnded func(detail string) error
}

// Launch close details for the cleanup that a restart or recreate performs.
const (
	sessionEndedByRestart  = "the container was restarted to reload its policy"
	sessionEndedByRecreate = "the container was recreated to apply its declaration"
	// A pre-native box is stopped, not restarted, when its policy changes.
	sessionEndedByLegacyRefusal = "the container predates the native runtime and was stopped; recreate it to continue"
)

func newManagedLiveApplier(c *container.Client, notice io.Writer) agentbox.Applier {
	base := agentbox.LiveApplier{Client: c, VerifyStorage: controller.VerifyRuntimeStorage, Notice: notice}
	a := managedApplier{inner: base, client: c, notice: notice, prepareRecreate: c.RequireWorkloadPool}
	if spaceenv.Native() {
		a.selectCreation = func(cfg *agentbox.Config) (agentbox.Applier, error) {
			return base.ForNativeCreation(cfg)
		}
	}
	return a
}

func (a managedApplier) allocationApplier(c *agentbox.Config) (agentbox.Applier, error) {
	if a.selectCreation != nil {
		return a.selectCreation(c)
	}
	return a.inner, nil
}

func (a managedApplier) Create(ctx context.Context, c *agentbox.Config, policy []byte) error {
	if err := guardPrivilegedLaunch(ctx, c, launchCreate, nil, nil); err != nil {
		return err
	}
	if err := checkDefaultNativeCreation(c); err != nil {
		return err
	}
	if err := agentbox.EnsureRoleSelected(c); err != nil {
		return err
	}
	inner, err := a.allocationApplier(c)
	if err != nil {
		return err
	}
	if err := inner.Create(ctx, c, policy); err != nil {
		return err
	}
	if !agentbox.StoppedCreation(ctx) {
		reportBoxStarted(ctx, c, a.inspector())
	}
	return nil
}

type replacementHookKey struct{}

// withReplacementHook carries the membership transition of this one request.
// The hook is called only after the retired container is confirmed absent.
func withReplacementHook(ctx context.Context, hook func(context.Context, *agentbox.Config) error) context.Context {
	return context.WithValue(ctx, replacementHookKey{}, hook)
}

func (a managedApplier) createReplacement(ctx context.Context, c *agentbox.Config, policy []byte) error {
	if hook, ok := ctx.Value(replacementHookKey{}).(func(context.Context, *agentbox.Config) error); ok {
		if err := ctx.Err(); err != nil {
			return err
		}
		inspect := a.inspector()
		if inspect == nil {
			return errors.New("cannot confirm the retired container is absent")
		}
		_, inspectErr := inspect(ctx, c.Name)
		if inspectErr == nil {
			return fmt.Errorf("box %s still has a container after retirement", c.Name)
		}
		if !containerAbsenceProven(ctx, c.Name, inspectErr) {
			return inspectErr
		}
		if err := hook(ctx, c); err != nil {
			return err
		}
		// Membership has changed since the policy was first composed. Read
		// the new projection in the saved declaration before allocating.
		var err error
		policy, err = agentbox.ComposePolicy(c)
		if err != nil {
			return err
		}
	}
	return a.inner.Create(ctx, c, policy)
}

func (a managedApplier) Recreate(ctx context.Context, c *agentbox.Config, policy []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	request, requested := agentbox.RequestedChangeFrom(ctx)
	if err := agentbox.ValidateCacheDeclaration(c); err != nil {
		return err
	}
	if err := agentbox.ValidateBrowserDeclaration(c); err != nil {
		return err
	}
	if err := agentbox.ValidateChatDeclaration(c); err != nil {
		return err
	}
	ctx, err := agentbox.PlanChatFolderPreservation(ctx, c)
	if err != nil {
		return err
	}
	if err := agentbox.ValidateChatAllocation(ctx, c); err != nil {
		return err
	}
	inspect := a.inspector()
	var details *container.Details
	missing := false
	if inspect != nil {
		var err error
		if details, err = inspect(ctx, c.Name); err != nil {
			if !isContainerGone(err) || requested && !containerAbsenceProven(ctx, c.Name, err) {
				return err
			}
			// Old path: recreating a box whose container is gone (for example
			// after a space recreate) simply creates it.
			details, missing = nil, true
		}
	}
	if requested {
		if err := container.ExpectedRunsFrom(ctx).Check(c.Name, details, "the requested replacement"); err != nil {
			return err
		}
		if missing {
			return fmt.Errorf("box %s no longer has the container whose replacement was planned", c.Name)
		}
	}
	if err := checkUpgradeRecreateTarget(ctx, details); err != nil {
		return err
	}
	if err := guardPrivilegedLaunch(ctx, c, launchRecreate, details, nil); err != nil {
		return err
	}
	if err := checkDefaultNativeCreation(c); err != nil {
		return err
	}
	nativeReplacement := false
	if details != nil {
		native, err := agentbox.NativeRuntimeRoute(details)
		if err != nil {
			return err
		}
		nativeReplacement = native
	}
	if err := agentbox.EnsureRoleSelected(c); err != nil {
		return err
	}
	inner, err := a.allocationApplier(c)
	if err != nil {
		return err
	}
	// The value receiver keeps this selection for both preflight and create,
	// including replacement of a native container after its holder ends.
	a.inner = inner
	if missing {
		if a.notice != nil {
			cliNotice(logging.Box, "box %s has no container; creating it", c.Name)
		}
		if err := a.endSession(ctx, c, sessionEndedByRecreate); err != nil {
			return err
		}
		if err := a.inner.Create(ctx, c, bytes.Clone(policy)); err != nil {
			return err
		}
		reportBoxStarted(ctx, c, inspect)
		return nil
	}
	if inspect != nil {
		chatChange := requested && request.AllowsChatReplacement()
		if !agentbox.ChatRecreateAllowed(ctx) && !chatChange {
			retained := *c
			if err := agentbox.VerifyChatDataUpgradeRuntime(&retained, details); err != nil {
				return err
			}
		}
		if details != nil {
			if err := agentbox.CheckSecretInjectionRecreate(ctx, c, details.Labels); err != nil {
				return err
			}
		}
		if err := agentbox.CheckRuntimeModeChange(ctx, c, details); err != nil {
			return err
		}
	}
	if a.prepareRecreate != nil {
		if err := a.prepareRecreate(ctx); err != nil {
			return err
		}
	}
	// Qualify the actual replacement before ending a healthy holder. Native
	// implementations check the retained prepared image and qualified helper
	// pair here; the actual replacement repeats its current identity checks.
	policy = bytes.Clone(policy)
	if prepare, ok := a.inner.(interface {
		PreflightRecreate(context.Context, *agentbox.Config, []byte) error
	}); ok {
		if err := prepare.PreflightRecreate(ctx, c, bytes.Clone(policy)); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, hook := ctx.Value(replacementHookKey{}).(func(context.Context, *agentbox.Config) error); hook && !nativeReplacement {
		return fmt.Errorf("box %s needs recreation first: yoloctl box recreate %s --space %s; then repeat this command", c.Name, c.Name, c.Space)
	}
	if nativeReplacement {
		if err := a.recreateNative(ctx, c, policy, details); err != nil {
			return err
		}
	} else {
		if err := a.endSession(ctx, c, sessionEndedByRecreate); err != nil {
			return err
		}
		if err := a.inner.Recreate(ctx, c, policy); err != nil {
			return err
		}
	}
	if !agentbox.StoppedCreation(ctx) {
		reportBoxReplacement(ctx, c, details, inspect)
	}
	return nil
}

func (a managedApplier) Restart(ctx context.Context, c *agentbox.Config, policy []byte) error {
	var details *container.Details
	var inspectErr error
	if inspect := a.inspector(); inspect != nil {
		details, inspectErr = inspect(ctx, c.Name)
	}
	if err := guardPrivilegedLaunch(ctx, c, launchRestart, details, inspectErr); err != nil {
		return err
	}
	policy = bytes.Clone(policy)
	if prepare, ok := a.inner.(interface {
		PreflightPolicyRestart(context.Context, *agentbox.Config, []byte) error
	}); ok {
		if err := prepare.PreflightPolicyRestart(ctx, c, bytes.Clone(policy)); err != nil {
			// The saved policy stays saved. A running pre-native confined box is
			// stopped and refused: only explicit recreation applies it. Its
			// session ends first, recorded as a restart would record it.
			var legacy *agentbox.LegacyRuntimeError
			if a.client != nil && errors.As(err, &legacy) {
				if endErr := a.endSession(ctx, c, sessionEndedByLegacyRefusal); endErr != nil {
					return fmt.Errorf("%w; ending its session failed: %w", err, endErr)
				}
				return refuseLegacyRun(ctx, a.client, c.Space, c.Name, a.notice, err, legacyPolicyApply)
			}
			return err
		}
	} else if prepare, ok := a.inner.(interface {
		PreflightRestart(context.Context, *agentbox.Config) error
	}); ok {
		if err := prepare.PreflightRestart(ctx, c); err != nil {
			return err
		}
	}

	// A box stop beside this policy restart ends the run its plan read: the
	// restart then has no further effect on the box.
	if a.client != nil {
		if _, err := a.client.CheckExpectedRun(ctx, c.Name, "the policy restart"); err != nil {
			return err
		}
	}
	if err := a.endSession(ctx, c, sessionEndedByRestart); err != nil {
		return err
	}
	if err := a.inner.Restart(ctx, c, policy); err != nil {
		return err
	}
	reportBoxStarted(ctx, c, a.inspector())
	return nil
}

func (a managedApplier) AddPortForward(ctx context.Context, c *agentbox.Config, pf agentbox.Port) error {
	return a.inner.AddPortForward(ctx, c, pf)
}

func (a managedApplier) RemovePortForward(ctx context.Context, c *agentbox.Config, pf agentbox.Port) error {
	return a.inner.RemovePortForward(ctx, c, pf)
}

// inspector observes the existing container; tests may replace it.
func (a managedApplier) inspector() func(context.Context, string) (*container.Details, error) {
	if a.inspect != nil {
		return a.inspect
	}
	if a.client != nil {
		return a.client.Inspect
	}
	return nil
}

// endSession runs the session cleanup and, when it proved the launch ended,
// records that before the container operation.
func (a managedApplier) endSession(ctx context.Context, c *agentbox.Config, detail string) error {
	ended, err := a.cleanupSession(ctx, c)
	if err != nil {
		return err
	}
	if ended && a.onSessionEnded != nil {
		if err := a.onSessionEnded(detail); err != nil {
			return fmt.Errorf("the session of box %s ended, but recording that for its conversation failed: %w", c.Name, err)
		}
	}
	return nil
}

func (a managedApplier) cleanupSession(ctx context.Context, cfg *agentbox.Config) (bool, error) {
	if a.cleanup != nil {
		return a.cleanup(ctx, cfg)
	}
	if a.client == nil {
		return false, nil
	}
	return cleanupManagedSession(ctx, a.client, cfg.Name, a.notice), nil
}

// cleanupManagedSession stops the box's holder and removes its session state.
// It reports true only when both succeeded, the proof that no holder of the
// launch survives; a failure is a warning, and the marker or tombstone it may
// leave is settled by the next start.
func cleanupManagedSession(ctx context.Context, c *container.Client, name string, notice io.Writer) bool {
	ended := true
	if err := session.StopHolderUnit(ctx, c, name); err != nil {
		ended = false
		if notice != nil {
			cliWarn(logging.Box, "session holder cleanup for %s: %v", name, err)
		}
	}
	if err := cleanupStoppedSessionState(ctx, c, name); err != nil {
		ended = false
		if notice != nil {
			cliWarn(logging.Box, "session state cleanup for %s: %v", name, err)
		}
	}
	return ended
}

func cleanupStoppedSessionState(ctx context.Context, c *container.Client, name string) error {
	return c.ShellQuiet(ctx, "sudo", "rm", "-rf", session.StateDirFor(name), session.SocketPath(name))
}

// stopManagedAgentboxContainer keeps all existing callers on the same inspected
// stop route, with native disk authority supplied only by controller code.
func stopManagedAgentboxContainer(ctx context.Context, c *container.Client, name string) error {
	return (agentbox.LiveApplier{Client: c, VerifyStorage: controller.VerifyRuntimeStorage}).Stop(ctx, name)
}

// stopManagedAgentboxContainerRetiring is the same stop, returning the
// completed retirement of a native run.
func stopManagedAgentboxContainerRetiring(ctx context.Context, c *container.Client, name string) (*agentbox.NativeRetirement, error) {
	return (agentbox.LiveApplier{Client: c, VerifyStorage: controller.VerifyRuntimeStorage}).StopRetiring(ctx, name)
}
