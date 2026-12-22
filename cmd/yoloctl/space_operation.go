package main

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/spacelock"
	"github.com/leogr/yoloctl/pkg/prettylog"
	"github.com/spf13/cobra"
)

// acquireSpaceOperationLock only shows prolonged contention. Its step ends at
// the lock result, before the command proceeds or returns the original error.
func acquireSpaceOperationLock(ctx context.Context, name string) (func(), error) {
	var step *prettylog.Step
	unlock, err := spacelock.AcquireWithWait(ctx, name, true, func() {
		title := fmt.Sprintf("Waiting for another operation in space %s; Ctrl-C cancels.", name)
		if call, ok := ctx.Value(controllerAdvisoryKey{}).(func(context.Context, controller.AdvisoryNotice) (controller.AdvisoryReply, error)); ok {
			if reply, err := call(ctx, controller.AdvisoryNotice{Action: "blocker"}); err == nil && reply.Holder != nil {
				title = fmt.Sprintf("Waiting for space lock held by %s; Ctrl-C cancels.", reply.Holder.String())
			}
		}
		step = cliStep(ctx, title, prettylog.Actor(logging.Host))
	})
	if step != nil {
		cliEndStep(step, err)
	}
	return unlock, err
}

type spaceReleaseKey struct{}
type spaceHeldKey struct{}
type controllerAdvisoryKey struct{}

// spaceOperationHeld reports whether this command still holds its native
// space-operation lock: the wrapper took it and nothing has released it.
// A release function in the context is a witness only while its guard holds.
func spaceOperationHeld(ctx context.Context) bool {
	held, ok := ctx.Value(spaceHeldKey{}).(func() bool)
	return ok && held()
}

// releaseSpaceOperation ends setup: the native guard first (with its role
// synchronization), then the controller's acknowledged setup checkpoint. A
// failed synchronization never announces a successful setup.
// controller.ErrClientDetached means an owned attach setup finished after
// its client left; the caller must not stream.
func releaseSpaceOperation(ctx context.Context) error {
	if release, ok := ctx.Value(spaceReleaseKey{}).(func() error); ok {
		if err := release(); err != nil {
			return err
		}
	}
	if release, ok := ctx.Value(controllerReleaseKey{}).(func() error); ok {
		return release()
	}
	return nil
}

// A plain admin attach can join without the space lock. Bind the
// observed holder before releasing setup. A replacement must refuse the
// viewer, and a failed join must never fall through to a fresh launch.
func joinActiveSession(cmd *cobra.Command, path, space string, args []string) error {
	name := args[0]
	if err := checkPresentedFastAttach(cmd, space, name); err != nil {
		return err
	}
	holder, err := joinHolderIdentity(cmd.Context(), container.New(space), name)
	if err != nil {
		return err
	}
	if err := beginOperationEffects(cmd, path, space, args); err != nil {
		return err
	}
	// selectSessionTransport releases setup after the dial and terminal preparation.
	ctx := withExpectedHolder(cmd.Context(), holder)
	return finishAttach(attachToSession(ctx, space, name), space, name)
}

// An override still needs normal validation even when joining.
func attachFastPathEligible(native, admin bool, path string, args []string, guardedAttach, newSession bool) bool {
	return native && admin && (path == "box attach" || path == "attach") && len(args) == 1 && !guardedAttach && !newSession
}

// Wrap mutations once at the command boundary, before box/account locks.
// Long-lived terminal attachment releases this guard after runtime setup.
func registerSpaceOperations(root *cobra.Command) {
	for _, cmd := range root.Commands() {
		registerSpaceOperations(cmd)
	}
	if root.RunE == nil {
		return
	}
	original := root.RunE
	root.RunE = func(cmd *cobra.Command, args []string) (result error) {
		path := strings.TrimPrefix(cmd.CommandPath(), cmd.Root().Name()+" ")
		if path == "box recreate" {
			cmd.SetContext(agentbox.WithRuntimeModeChange(agentbox.WithChatRecreate(cmd.Context())))
		}
		words := strings.Fields(path)
		if len(words) == 0 {
			return original(cmd, args)
		}
		mutates := false
		// Even box setup can boot the VM or prepare its data disk. Serialize
		// setup with replacement and account mutations, then release before
		// entering a live terminal. Reads do not lock; editors manage snapshot
		// transactions so they hold no locks while the editor is open.
		positional := false
		switch words[0] {
		case "space":
			if len(words) > 1 {
				switch words[1] {
				case "create", "start", "stop", "recreate", "destroy":
					mutates = true
					positional = true
				case "mount":
					if len(words) > 2 && words[2] != "list" {
						mutates = true
						positional = true
					}
				case "ssh":
					mutates = true
					positional = true
				}
			}
		case "account":
			mutates = path != "account edit" && path != "account list" && path != "account show" && path != "account secret list" && path != "account auth status"
		case "box":
			if len(words) > 1 {
				switch words[1] {
				case "create", "copy", "start", "stop", "restart", "recreate", "destroy", "reconcile", "set", "attach":
					mutates = true
				case "cache":
					mutates = len(words) == 3 && words[2] == "clear"
				case "exec":
					// An operator's exec, and one a person started from a
					// chip, take the lock so their target is checked under it.
					mutates = !currentControllerPrincipal(cmd.Context()).Admin() || presentedRequest(cmd.Context()) != nil
				}
			}
		case "attach":
			mutates = true
		case "port":
			mutates = path != "port list" && path != "port ls"
		case "image":
			if len(words) > 1 && words[1] != "list" {
				mutates = true
			}
		case "agent":
			mutates = len(words) > 1 && words[1] == "update"
		}
		if !mutates {
			return original(cmd, args)
		}
		var space string
		var err error
		if positional {
			selected := args
			if len(words) > 1 && words[1] == "ssh" {
				selected, _, err = splitSpaceShellArgs(args, cmd.ArgsLenAtDash())
				if err != nil {
					return err
				}
			}
			if len(selected) > 1 {
				selected = selected[:1]
			}
			space, err = resolveSpacePositional(selected)
		} else {
			space, err = selectedSpace(cmd)
		}
		if err != nil {
			return err
		}
		guardedAttach := chatAttachGuardPresent(cmd)
		newSession := launchOptions(cmd).Override != ""
		if attachFastPathEligible(spaceenv.Native(), currentControllerPrincipal(cmd.Context()).Admin(), path, args, guardedAttach, newSession) {
			if err := validateAgentboxName(args[0]); err != nil {
				return err
			}
			probe, cancel := context.WithTimeout(cmd.Context(), 5*time.Second)
			active := holderUnitActiveFn(probe, container.New(space), args[0])
			cancel()
			if active {
				return joinActiveSession(cmd, path, space, args)
			}
		}
		spaces := []string{space}
		if path == "box copy" && !spaceenv.Native() {
			if f := cmd.Flag("from-space"); f != nil && f.Value.String() != "" && f.Value.String() != space {
				spaces = append(spaces, f.Value.String())
			}
		}
		sort.Strings(spaces)
		releases := []func(){}
		complete, started, released := false, false, false
		syncRoles := words[0] == "box" && path != "box exec" && path != "box cache clear" || path == "attach" || path == "account destroy"
		// The execution's own outcome, captured only when original returned
		// normally; a panic or an early setup release leaves it unset.
		var outcome *error
		recordsCompletion := claimWorkerCompletion(cmd.Context())
		var releaseErr error
		var publishLifecycleFacts func()
		var roles chatRoleOutcome
		release := func() error {
			if released {
				return releaseErr
			}
			released = true
			// Reconcile/diff reads must not repair roles. Box lifecycle and
			// account destruction synchronize before releasing their guard.
			dryRun := cmd.Flag("dry-run") != nil && cmd.Flag("dry-run").Value.String() == "true"
			if complete && started && syncRoles && !dryRun {
				releaseErr = syncNativeChatRolesFn(roles.in(cmd.Context()), space)
				if releaseErr != nil && path == "box stop" && outcome != nil && *outcome == nil {
					// The box is stopped, whatever happens to the roles.
					warnChatRolesNotUpdated(space, releaseErr)
					releaseErr = nil
				}
			}
			if releaseErr == nil && publishLifecycleFacts != nil {
				publishLifecycleFacts()
			}
			// Completion follows a successful role publication and precedes
			// the lock release. A failed publication is not a completed run,
			// except after a stop that succeeded.
			if recordsCompletion && outcome != nil && releaseErr == nil {
				recordWorkerCompletion(cmd.Context(), *outcome)
			}
			for i := len(releases) - 1; i >= 0; i-- {
				releases[i]()
			}
			return releaseErr
		}
		defer func() {
			if err := release(); err != nil && !errors.Is(result, err) {
				result = errors.Join(result, err)
			}
		}()
		for _, name := range spaces {
			if path == "box stop" && len(args) == 1 {
				// box stop never waits for another operation: it tries the
				// lock once. Only real contention selects the busy path, which
				// runs none of this wrapper's suffix and records its own
				// completion; any other lock failure fails the command.
				unlock, err := trySpaceOperationLockFn(cmd.Context(), name)
				if errors.Is(err, spacelock.ErrBusy) {
					steps := liveBesideSteps(container.New(name), name, args[0])
					if p := presentedRequest(cmd.Context()); p != nil {
						// Beside a running operation there is no lock to
						// hold, as for any stop: the box is checked against
						// the chip, and the stop takes only the container
						// that check read.
						t, err := checkPresentedSettled(cmd, name, args[0], p)
						if err != nil {
							return err
						}
						steps = presentedBesideSteps(steps, name, args[0], t.container)
					}
					gated, busyErr := stopBoxBesideFn(cmd, args[0], steps)
					if recordsCompletion && gated {
						recordWorkerCompletion(cmd.Context(), busyErr)
					}
					return busyErr
				}
				if err != nil {
					return err
				}
				releases = append(releases, unlock)
				continue
			}
			unlock, err := acquireSpaceOperationLockFn(cmd.Context(), name)
			if err != nil {
				return err
			}
			releases = append(releases, unlock)
		}
		complete = true
		previous := cmd.Context()
		held := func() bool { return !released }
		// Each operation keeps, per box, the run it expects: what it read or
		// started, none after its own stop (container.ExpectedRuns).
		capture, publish := bufferLifecycle(previous)
		publishLifecycleFacts = publish
		if syncRoles {
			capture = roles.in(capture)
		}
		cmd.SetContext(container.WithExpectedRuns(context.WithValue(context.WithValue(capture, spaceReleaseKey{}, release), spaceHeldKey{}, held)))
		defer cmd.SetContext(previous)
		if (words[0] == "box" || words[0] == "attach") && !currentControllerPrincipal(cmd.Context()).Admin() {
			if err := revalidateOperatorFn(cmd.Context()); err != nil {
				return err
			}
		}
		if guardedAttach {
			if err := validateChatAttachCommand(cmd, space, args); err != nil {
				return err
			}
		}
		if presented != nil && commandMethod(cmd) == "space.stop" {
			// The host root replaces this handler and checks its own locked
			// bootstrap in hostControllerLifecycle.
			boot, err := loadSpaceBootstrapFn(space)
			if err != nil {
				return err
			}
			if err := checkPresentedStopDisk(space, boot.DiskID); err != nil {
				return err
			}
		}
		if p := presentedRequest(cmd.Context()); p != nil && runLines[commandMethod(cmd)].box {
			// Held from here through endpoint selection (exec) or the first
			// effect (destroy, recreate, cache clear): the box is the one the
			// chip showed and, for a Confirm, loses what the person confirmed.
			if err := validatePresentedBox(cmd, space, args[0], p); err != nil {
				return err
			}
		}
		// Every gated mutation durably records its footprint and receives
		// permission here, after the native lock and before any effect,
		// including the deferred role synchronization below.
		// The pass of image pull or refresh that publishes prepared images is
		// gated here like any other command, never before the lock: an image
		// reservation taken while waiting for the lock would wait for the
		// holder, and the holder's own gate for that reservation.
		lazy := warmingPath(path) && cmd.Context().Value(warmKey{}) != nil && !publishesPreparedImages(cmd.Context(), path)
		if teamBoxPreview(cmd.Context()) {
			return original(cmd, args)
		}
		if lazy {
			cmd.SetContext(context.WithValue(cmd.Context(), warmGateKey{}, func() error {
				if err := beginOperationEffects(cmd, path, space, args); err != nil {
					return err
				}
				started = true
				return nil
			}))
		} else {
			if wrapperGatesEffects(path) {
				if err := beginOperationEffects(cmd, path, space, args); err != nil {
					return err
				}
			}
			started = true
		}
		err = original(cmd, args)
		outcome = &err
		return err
	}
}

// Native worker fixtures substitute a disposable operation guard.
var acquireSpaceOperationLockFn = acquireSpaceOperationLock
