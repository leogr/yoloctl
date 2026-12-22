package main

import (
	"context"
	"fmt"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/spaceenv"
)

var lifecycleTryNativeStop = tryNativeAgentboxStop

// Inspect before holder or forward effects. A native Stop has its own strict
// endpoint/generation cleanup; it must not fall through to warning-only holder
// handling, a second Stop or the generic orphan-netns reaper. The retirement
// is returned only when the whole sequence, engine stop included, succeeded.
func tryNativeAgentboxStop(ctx context.Context, c *container.Client, name string, stopContainer bool) (bool, *agentbox.NativeRetirement, error) {
	if c == nil || !spaceenv.Native() && !container.RequiresStopRun(ctx) {
		return false, nil, nil
	}
	details, err := c.InspectStopTarget(ctx, name)
	if err != nil {
		if containerAbsenceProven(ctx, name, err) && newSessionStopCheckFrom(ctx) == nil {
			return true, nil, nil // old path: a missing container has nothing to stop
		}
		return false, nil, err
	}
	if !spaceenv.Native() {
		return false, nil, nil
	}
	native, err := agentbox.NativeRuntimeRoute(details)
	if err != nil || !native {
		return native, nil, err
	}
	retired, err := completeNativeCallerStopRetiring(ctx, stopContainer,
		func(check context.Context) error { return withdrawNativeHolder(check, c, name) },
		func(check context.Context) error { return agentbox.WithdrawNativeForwards(check, c, name) },
		func(check context.Context) (*agentbox.NativeRetirement, error) {
			return stopManagedAgentboxContainerRetiring(check, c, name)
		},
		func(check context.Context) error { return lifecycleCleanupStoppedSessionState(check, c, name) })
	return true, retired, err
}

// completeNativeCallerStopRetiring runs completeNativeCallerStop and keeps
// the engine stop's retirement only when every step succeeded: a failed step
// after the stop, or no stop at all, retires nothing.
func completeNativeCallerStopRetiring(ctx context.Context, stopContainer bool, holder, forwards func(context.Context) error,
	stop func(context.Context) (*agentbox.NativeRetirement, error), sessionState func(context.Context) error) (*agentbox.NativeRetirement, error) {
	var retired *agentbox.NativeRetirement
	err := completeNativeCallerStop(ctx, stopContainer, holder, forwards,
		func(check context.Context) error {
			var err error
			retired, err = stop(check)
			return err
		}, sessionState)
	if err != nil || !stopContainer {
		return nil, err
	}
	return retired, nil
}

func completeNativeCallerStop(ctx context.Context, stopContainer bool, holder, forwards, stop, sessionState func(context.Context) error) error {
	steps := []struct {
		name string
		run  func(context.Context) error
	}{{"session holder", holder}, {"retained forwards", forwards}}
	if stopContainer {
		steps = append(steps, struct {
			name string
			run  func(context.Context) error
		}{"native container", stop})
	}
	steps = append(steps, struct {
		name string
		run  func(context.Context) error
	}{"session state", sessionState})
	for _, step := range steps {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := step.run(ctx); err != nil {
			return fmt.Errorf("stop %s: %w", step.name, err)
		}
	}
	return nil
}
