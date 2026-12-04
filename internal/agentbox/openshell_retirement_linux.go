package agentbox

import (
	"context"

	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/openshell"
)

// nativeRetiredRun is the run the completed stop selected before its effects.
type nativeRetiredRun struct{ OpenShellRuntime }

func newNativeRetirement(selected OpenShellRuntime) *NativeRetirement {
	return &NativeRetirement{run: &nativeRetiredRun{selected}}
}

// sameRun reports that observed is the run r stopped: the same container,
// control root, runtime record, launch and generation, not running, and no
// launch history other than the stopped run's. Missing or zero history is
// not counter-evidence, as for every inactive observation; any other history
// is.
func (r *NativeRetirement) sameRun(observed OpenShellRuntime) bool {
	if !r.present() {
		return false
	}
	run := r.run.OpenShellRuntime
	return nativeLowerHex(run.ContainerID, 32) && sameNativeStopBinding(run, observed) && !observed.Running &&
		(observed.StartedAt.IsZero() || observed.StartedAt.Equal(run.StartedAt))
}

// retires reports that r is the completed stop of exactly the run now
// observed inactive, by both the runtime read and the exact inspect.
func (r *NativeRetirement) retires(current OpenShellRuntime, d *container.Details) bool {
	if !r.sameRun(current) || d == nil || d.Running || d.ID != r.run.ContainerID {
		return false
	}
	run := r.run.OpenShellRuntime
	target := openshell.ActivationTarget{ContainerID: run.ContainerID, PID: run.PID, StartedAt: run.StartedAt}
	return validateNativeCleanupState(d, run.ContainerID, target, true) == nil
}

// CheckRestartTarget is the restart start's first look at its box: d is the
// one exact read of the container now behind the name (nil when there is
// none) and listedRunning the start's own listing. With the completed
// retirement this operation's stop handed over, d must be that container,
// stopped, with no launch since; anything else refuses before any effect.
// Without a retirement it returns nil.
func CheckRestartTarget(ctx context.Context, space, name string, d *container.Details, listedRunning bool) error {
	r := peekNativeRetirement(ctx)
	if !r.present() {
		return nil
	}
	run := r.run.OpenShellRuntime
	target := openshell.ActivationTarget{ContainerID: run.ContainerID, PID: run.PID, StartedAt: run.StartedAt}
	switch {
	case d == nil:
		return restartTargetChanged(space, name, "was removed", false)
	case listedRunning || d.Running:
		return restartTargetChanged(space, name, "was started again or replaced by a running container", true)
	case d.ID != run.ContainerID:
		return restartTargetChanged(space, name, "was replaced by another container", false)
	case validateNativeCleanupState(d, run.ContainerID, target, true) != nil:
		return restartTargetChanged(space, name, "was launched again", false)
	}
	return nil
}

// refuseChangedRetiredRun is the restart start's look at the native run it
// selected: with a completed retirement of another run, the start refuses
// before any effect. Without one it is a standalone start.
func refuseChangedRetiredRun(ctx context.Context, c *Config, selected OpenShellRuntime) error {
	if r := peekNativeRetirement(ctx); r.present() && !r.sameRun(selected) {
		return RestartTargetChanged(c.Space, c.Name)
	}
	return nil
}

// stopPreviousNativeRun is the start's retirement of the run it selected:
// one fresh read verifies that run is still the selected one and inactive.
// Without a retirement, as for every standalone start, the run is stopped
// through the native stop. With this operation's completed stop of exactly
// that run, the stop already did this retirement and it is not done again.
// With a completed stop of any other run, the box changed since the restart
// stopped it: the start refuses before any effect.
func stopPreviousNativeRun(ctx context.Context, c *Config, selected OpenShellRuntime, id string, retired *NativeRetirement,
	read func(context.Context) (OpenShellRuntime, *container.Details, error), stop func(context.Context) error) error {
	current, d, err := read(ctx)
	if err != nil {
		return err
	}
	if err := validateNativeStopObservation(selected, current, d, true); err != nil {
		return err
	}
	if _, err := nativeInactiveGenerationTarget(d, id); err != nil {
		return err
	}
	if !retired.present() {
		return stop(ctx)
	}
	if !retired.retires(current, d) {
		return RestartTargetChanged(c.Space, c.Name)
	}
	return nil
}
