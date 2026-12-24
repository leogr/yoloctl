package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/port"
	"github.com/leogr/yoloctl/internal/session"
	"github.com/leogr/yoloctl/internal/spaceenv"
)

// boxStopResult is what `box stop` and the rollback of `box start` end with:
// the container state read after one attempt, and what the attempt left.
type boxStopResult struct {
	Running               bool
	ContainerAbsent       bool // both reads proved absence
	EndingRun             container.Run
	SameContainerInactive bool
	BoundResolved         bool
	// Leftovers are things still there, with why; they never change the
	// result. Notes explain a stop that did not take (shown only then).
	Leftovers, Notes []string
}

// boxTarget is one read of the box's container. A stop targets the ID of its
// first read, never a later read of the name.
type boxTarget struct {
	ID                       string
	Absent                   bool
	Present, Running, Native bool
	// Run is the read run's identity (ID, start time, PID) when the read
	// knows it; used only to bind a cleanup to an exact run.
	Run          container.Run
	RunUncertain bool
	RunStopped   bool
}

// boxStopSteps are the operations of the result-mode stop, injectable for
// tests. read reports a missing container as absent, never as an error.
type boxStopSteps struct {
	space          string
	expectedRun    *container.Run // explicit space-upgrade stop only
	leafAbsent     func() bool
	read           func(context.Context) (boxTarget, error)
	holder         func(context.Context, bool) error
	listedHolder   func(context.Context) error // start: only a unit the holder inventory lists
	forwards       func(context.Context, bool) error
	stop           func(context.Context, boxTarget) error
	endpoint       func(context.Context) error
	sessionState   func(context.Context) error
	reapNamespaces func(context.Context) error
}

func liveBoxStopSteps(c *container.Client, spaceName, name string, errw io.Writer) boxStopSteps {
	applier := agentbox.LiveApplier{Client: c, VerifyStorage: controller.VerifyRuntimeStorage}
	return boxStopSteps{
		space:      spaceName,
		leafAbsent: func() bool { return boxLeafAbsent(spaceName, name) },
		read: func(ctx context.Context) (boxTarget, error) {
			details, err := c.Inspect(ctx, name)
			if err != nil {
				if isContainerGone(err) {
					return boxTarget{Absent: containerAbsenceProven(ctx, name, err)}, nil
				}
				return boxTarget{}, err
			}
			if err := container.ValidateContainerID(details.ID); err != nil {
				return boxTarget{}, err
			}
			target := boxTarget{ID: details.ID, Present: true, Running: details.Running, Run: container.RunOf(details)}
			target.RunUncertain = details.AmbiguousTaskStateObserved
			target.RunStopped = details.InactiveTaskFieldsObserved
			if spaceenv.Native() {
				if target.Native, err = agentbox.NativeRuntimeRoute(details); err != nil {
					return boxTarget{}, err
				}
			}
			return target, nil
		},
		holder: func(ctx context.Context, native bool) error {
			if native {
				return withdrawNativeHolder(ctx, c, name)
			}
			return session.StopHolderUnit(ctx, c, name)
		},
		listedHolder: func(ctx context.Context) error { return withdrawNativeHolder(ctx, c, name) },
		forwards: func(ctx context.Context, native bool) error {
			if native {
				return agentbox.WithdrawNativeForwards(ctx, c, name)
			}
			return port.UnforwardAgentbox(ctx, c, name)
		},
		stop:           func(ctx context.Context, t boxTarget) error { return applier.StopRuntimeForResult(ctx, name, t.ID) },
		endpoint:       func(ctx context.Context) error { return applier.RemoveStoppedEndpoint(ctx, name) },
		sessionState:   func(ctx context.Context) error { return lifecycleCleanupStoppedSessionState(ctx, c, name) },
		reapNamespaces: func(ctx context.Context) error { return lifecycleReapOrphanedNetns(ctx, spaceName, errw) },
	}
}

// stopAgentboxForResult is `box stop`'s policy (and the rollback of `box
// start`'s): each step once, in today's order, a failing step recorded and the
// next one run, and the result taken from a read of the container at the end.
// The engine stop targets the first read's container ID. No step's error, and
// so no typed uncertainty marker, leaves it: only the final read's error
// does, when the box's state cannot be read. engineStopDone is set when this
// call already invoked an engine stop (a failed start's own cleanup): then no
// second one is made and the read decides.
func stopAgentboxForResult(ctx context.Context, steps boxStopSteps, engineStopDone bool) (boxStopResult, error) {
	var result boxStopResult
	target, err := steps.read(ctx)
	if err != nil {
		return result, err // nothing was changed
	}
	if steps.expectedRun != nil {
		expected := *steps.expectedRun
		if target.Absent || !target.Running && target.Present && provenStoppedRun(expected, target) {
			result.BoundResolved = true
			return result, nil
		}
		if !target.Present || !target.Running || target.RunUncertain || target.Run != expected {
			return result, errors.New("box run changed before the final upgrade stop")
		}
	}
	leftover := func(what string, err error) {
		if err != nil {
			result.Leftovers = append(result.Leftovers, fmt.Sprintf("%s: %v", what, err))
		}
	}
	holderErr := steps.holder(ctx, target.Native)
	if steps.expectedRun != nil && (workerEffectsUncertain(holderErr) || ctx.Err() != nil) {
		return result, errors.Join(ctx.Err(), holderErr)
	}
	leftover("session holder", holderErr)
	forwardErr := steps.forwards(ctx, target.Native)
	if steps.expectedRun != nil && (workerEffectsUncertain(forwardErr) || ctx.Err() != nil) {
		return result, errors.Join(ctx.Err(), forwardErr)
	}
	leftover("port forwards", forwardErr)
	var requestedStop bool
	var stopErr error
	switch {
	case target.Present && target.Running && engineStopDone:
		result.Notes = append(result.Notes, "container stop: already attempted by the start's own cleanup; not repeated")
	case target.Present && target.Running:
		// One engine stop of the first read's container; on unconfined_network
		// the namespace retirement performs it. It no longer waits for the
		// forwards: their check guards the endpoint removal below.
		err := steps.stop(ctx, target)
		stopErr = err
		if steps.expectedRun != nil {
			if workerEffectsUncertain(err) || ctx.Err() != nil {
				return result, errors.Join(ctx.Err(), err)
			}
			var ended *container.StoppedDuringOperation
			if errors.As(err, &ended) {
				result.BoundResolved = true
				return result, nil
			}
		}
		var rest *agentbox.ResultLeftover
		switch {
		case err == nil:
			requestedStop = true
		case errors.As(err, &rest):
			requestedStop = true
			leftover(rest.What, rest.Cause)
		default:
			result.Notes = append(result.Notes, fmt.Sprintf("container stop: %v", plainStopError(err)))
		}
	}
	if target.Native && target.Present {
		leftover("endpoint socket", steps.endpoint(ctx))
	}
	leftover("session state", steps.sessionState(ctx))
	if !target.Native {
		// The generic route reaps orphan namespaces; a native route's
		// retirement already did, and the generic reaper is not its own.
		leftover("orphan network namespaces", steps.reapNamespaces(ctx))
	}
	final, err := steps.read(ctx)
	if err != nil {
		return result, fmt.Errorf("read the container of the box after the stop: %v", err)
	}
	final = afterUnfinishedStop(stopErr, target.ID, final)
	result.Running = final.Present && final.Running
	result.ContainerAbsent = target.Absent && final.Absent
	result.EndingRun = stoppedRunEvidence(target, final, requestedStop)
	result.SameContainerInactive = target.Present && final.Present && target.ID == final.ID && provenStoppedRun(target.Run, final)
	result.BoundResolved = final.Absent || result.SameContainerInactive
	return result, nil
}

// runBoxStop is the `box stop` command: stopped (exit 0) with its leftovers,
// or a failure when the container still runs.
func runBoxStop(ctx context.Context, name string, steps boxStopSteps) error {
	fact, subscribed := explicitStopLifecycle(ctx, steps.space, name)
	result, err := stopAgentboxForResult(ctx, steps, false)
	if err != nil {
		return err
	}
	if result.Running {
		return fmt.Errorf("stop failed: box %s is still running%s", name, joinStopLines(result.Notes, result.Leftovers))
	}
	if result.ContainerAbsent && steps.leafAbsent != nil && steps.leafAbsent() {
		cliNotice(logging.Box, "%v", &missingBoxError{space: steps.space, name: name})
	} else {
		cliNotice(logging.Box, "box %s stopped", name)
	}
	if subscribed && result.EndingRun.ID != "" {
		fact.Run, fact.State = result.EndingRun, "stopped"
		publishLifecycle(ctx, fact)
	}
	for _, line := range result.Leftovers {
		cliWarn(logging.Box, "box %s: still there: %s", name, line)
	}
	return nil
}

func joinStopLines(groups ...[]string) string {
	var lines []string
	for _, g := range groups {
		lines = append(lines, g...)
	}
	if len(lines) == 0 {
		return ""
	}
	return "\n  " + strings.Join(lines, "\n  ")
}

// removeStartLeftovers removes what a previous run left before box start
// starts its stopped container: the session holder unit when the holder
// inventory lists it (today's exact unit name) and, on the native
// route, the endpoint socket a container that stopped without a stop command
// left, each under its own checks. One that cannot be removed fails the
// start here; the box stays stopped.
func removeStartLeftovers(ctx context.Context, steps boxStopSteps) error {
	target, err := steps.read(ctx)
	if err != nil {
		return fmt.Errorf("start failed: read the container: %v", err)
	}
	if !target.Present || target.Running {
		return nil // the start's own checks decide
	}
	if err := steps.listedHolder(ctx); err != nil {
		return fmt.Errorf("start failed: the session holder of a previous run could not be removed: %v", err)
	}
	if target.Native {
		if err := steps.endpoint(ctx); err != nil {
			return fmt.Errorf("start failed: the endpoint socket of a previous run could not be removed: %v", err)
		}
	}
	return nil
}

// runStartForResult is box start's result policy around one start attempt
// (engine start, activation, readiness, session start and autoupdate, for a
// stopped or a missing container): the engine calls the attempt makes are
// recorded at the container client, and settleStartForResult decides.
func runStartForResult(ctx context.Context, name string, steps boxStopSteps, attempt func(context.Context) error) error {
	calls := &container.EngineCalls{}
	capture, publish := bufferLifecycle(ctx)
	err := attempt(container.WithEngineCalls(capture, calls))
	err = settleStartForResult(ctx, name, err, calls, steps)
	if err == nil {
		publish()
	}
	return err
}

// settleStartForResult decides box start from a read after its one attempt.
// Before an engine start was invoked the box is still as it was and the
// start's error stands. After it, a failure or a container that is not
// running is rolled back with box stop's policy, which ends with its own
// read; when the start's own cleanup already invoked an engine stop, the
// rollback makes none. No error carries an uncertainty marker out.
func settleStartForResult(ctx context.Context, name string, startErr error, calls *container.EngineCalls, steps boxStopSteps) error {
	if !calls.Started() {
		return startErr
	}
	if startErr == nil {
		target, err := steps.read(ctx)
		switch {
		case err != nil:
			startErr = fmt.Errorf("read the container after the start: %v", err)
		case !target.Present || !target.Running:
			startErr = fmt.Errorf("the container is not running after the start")
		default:
			return nil
		}
	}
	reason := startErr.Error()
	result, err := stopAgentboxForResult(ctx, steps, calls.StoppedAfterStart())
	lines := joinStopLines(result.Notes, result.Leftovers)
	switch {
	case err != nil:
		return fmt.Errorf("start failed: %s; the rollback could not read the box: %v%s", reason, err, lines)
	case result.Running:
		return fmt.Errorf("start failed: %s; box %s is still running%s", reason, name, lines)
	}
	return fmt.Errorf("start failed: %s%s", reason, joinStopLines(result.Leftovers))
}

// plainStopError is a stop's error for the person: a container that has not
// ended is the whole story, without the layers that report a lost reply.
func plainStopError(err error) error {
	var unfinished *container.StopUnfinished
	if errors.As(err, &unfinished) {
		return unfinished
	}
	return err
}

// afterUnfinishedStop is the read after a stop. A container whose stop came
// back unfinished runs, whatever the engine reports: its state can be empty, or
// name a main process that is dead while another one cannot be ended.
func afterUnfinishedStop(stopErr error, target string, after boxTarget) boxTarget {
	var unfinished *container.StopUnfinished
	if errors.As(stopErr, &unfinished) && after.ID == target {
		after.Running = true
	}
	return after
}
