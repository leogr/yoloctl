package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/openshell"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/spaceenv"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/leogr/yoloctl/pkg/prettylog"
)

// New grants exclude every Lima root a space may use, including the one new
// spaces would select; existing grants are revalidated only against storage
// that exists now. Placement still refuses new storage under an old grant.
var (
	limaHomesForNewGrants      = spaceconfig.LimaHomes
	limaHomesForExistingGrants = spaceconfig.RecordedLimaHomes
)

func rejectManagedHostPath(path string) error {
	return rejectManagedHostPathWith(path, limaHomesForNewGrants, hostPathsIntersect)
}

func rejectManagedHostPathWith(path string, limaHomes func() ([]string, error), intersect func(a, b string) bool) error {
	root, err := layout.ConfigRoot()
	if err != nil {
		return err
	}
	buildCache, err := layout.VMImageBuildDir("firecracker")
	if err != nil {
		return err
	}
	candidate, _, err := agentbox.CanonicalizeWorkdir(path)
	if err != nil {
		return err
	}
	protectedPaths := []string{root, buildCache}
	if !spaceenv.Native() {
		homes, err := limaHomes()
		if err != nil {
			return err
		}
		protectedPaths = append(protectedPaths, homes...)
	}
	for _, protected := range protectedPaths {
		canonical, _, err := agentbox.CanonicalizeWorkdir(protected)
		if err != nil {
			return err
		}
		if intersect(candidate, canonical) {
			return asUserError(fmt.Errorf("host mount %s intersects yoloctl managed storage %s", path, canonical))
		}
	}
	return nil
}

// Host paths retain their names in the guest. Reject both native account
// aliases (and their ancestors) before a share can shadow the data disk.
func rejectSpaceHostPath(path string, cfg *spaceconfig.Config) error {
	return rejectSpaceHostPathWith(path, cfg, limaHomesForNewGrants, hostPathsIntersect)
}

// hostPathsIntersect also compares the spelling on the disk. A typed path has it
// already, but YOLOCTL_HOME may name the same folder in another one.
func hostPathsIntersect(a, b string) bool {
	return pathsIntersect(a, b) || volumeFoldsNames && pathsIntersect(diskSpelling(a), diskSpelling(b))
}

// rejectExistingSpaceHostPath revalidates a saved grant at start. It compares
// the text only, as when the grant was saved: a refusal here would leave a space
// that cannot start, and removing a grant needs a running one. Removal uses the
// same check.
func rejectExistingSpaceHostPath(path string, cfg *spaceconfig.Config) error {
	return rejectSpaceHostPathWith(path, cfg, limaHomesForExistingGrants, pathsIntersect)
}

func rejectSpaceHostPathWith(path string, cfg *spaceconfig.Config, limaHomes func() ([]string, error), intersect func(a, b string) bool) error {
	if err := rejectManagedHostPathWith(path, limaHomes, intersect); err != nil {
		return err
	}
	root, err := layout.AccountStateRoot()
	if err != nil {
		return err
	}
	canonical, _, err := agentbox.CanonicalizeWorkdir(path)
	if err != nil {
		return err
	}
	roots := []string{root, "/var/lib/yoloctl", "/etc/yoloctl", "/opt/yoloctl", "/run/yoloctl"}
	if native := spaceenv.Current(); native != nil {
		roots = append(roots, native.ConfigDir, native.HostConfigRoot)
	}
	if cfg != nil {
		roots = append(roots, layout.AccountDiskMount(cfg.AccountDiskID))
	}
	for _, reserved := range roots {
		// Check the literal guest name as well as the host canonical name:
		// a host symlink must not hide a collision with a guest mountpoint.
		resolved, _, err := agentbox.CanonicalizeWorkdir(reserved)
		if err != nil {
			return err
		}
		if pathsIntersect(canonical, reserved) || intersect(canonical, resolved) || pathsIntersect(path, reserved) {
			return asUserError(fmt.Errorf("host mount %s intersects managed account or controller storage (%s); choose a project directory", path, reserved))
		}
	}
	return nil
}

// Lifecycle requires a successful runtime probe; read-side resolver degradation
// must not be mistaken for proof that no account consumers remain.
var resolveTeardownBoxes = func(ctx context.Context, space string) ([]boxstate.Box, error) {
	return boxstate.NewResolver().ResolveSpace(ctx, space, boxstate.RuntimeInventory)
}

// Each container gets its normal graceful stop, concurrently with independent
// boxes. Serial 30-second container grace periods can exhaust the entire space
// shutdown budget. Keep per-box ordering and run the space-wide reaper only
// after all stops finish. A failed box must not prevent the others stopping.
// stopSpaceBoxes stops every box, up to eight at a time. With steps, each box
// that was running gets one step ("Stopping box NAME") ended with that box's
// own outcome, and a box that was not running gets none; without steps each
// running box gets the "stopping box" notice, as before. The returned error is
// the result either way: steps are presentation only.
func stopSpaceBoxes(ctx context.Context, space string, boxes []boxstate.Box, notice io.Writer, steps *prettylog.Logger) error {
	w := &lifecycleWriter{Writer: notice}
	errs := make([]error, len(boxes))
	jobs := make(chan int)
	var workers sync.WaitGroup
	for range min(8, len(boxes)) {
		workers.Go(func() {
			c := container.New(space)
			for i := range jobs {
				box := boxes[i]
				running := box.Container != nil && boxstate.ContainerRunning(box.Container.Status)
				var step *prettylog.Step
				switch {
				case !running:
				case steps != nil:
					step = steps.StartStep("Stopping box "+box.Name, prettylog.Actor(logging.Host))
				default:
					cliNotice(logging.Host, "stopping box %s", box.Name)
				}
				// A busy namespace unmount after a verified stop counts as
				// stopped. The unmount attempt stays recorded for recovery.
				if err := stopAgentboxRuntimePartsObserved(ctx, c, space, box.Name, w, running, false, box.Container == nil); err != nil && !isContainerGone(err) && !onlyStoppedRunMountBusy(err) {
					errs[i] = fmt.Errorf("stop box %s: %w", box.Name, plainStopError(err))
				}
				saveLastReports(ctx, space, box, errs[i] == nil)
				endStopStep(step, errs[i])
			}
		})
	}
enqueue:
	for i := range boxes {
		select {
		case jobs <- i:
		case <-ctx.Done():
			break enqueue
		}
	}
	close(jobs)
	workers.Wait()
	if ctx.Err() != nil {
		return errors.Join(append(errs, ctx.Err())...)
	}
	errs = append(errs, lifecycleReapOrphanedNetns(ctx, space, w))
	return errors.Join(errs...)
}

// saveLastReports saves a box's remaining reports under the box lock, also for
// a box that was already stopped: the VM's observation tmpfs disappears on
// shutdown. A failed optional fold cannot fail the stop.
func saveLastReports(ctx context.Context, space string, box boxstate.Box, ended bool) {
	foldLaunchReports(ctx, space, box.Name, foldStop)
	freezeSpaceReports(ctx, box.Config, ended)
}

// onlyStoppedRunMountBusy reports whether err is a stopped run's busy
// namespace unmount and nothing else. It follows ordinary wrappers and joins of
// one error (kernel cleanup joins its close result even when that is nil); a
// join of two or more errors is a mixed failure and stays one.
func onlyStoppedRunMountBusy(err error) bool {
	for err != nil {
		switch e := err.(type) {
		case *openshell.StoppedRunMountBusy:
			return true
		case interface{ Unwrap() []error }:
			errs := e.Unwrap()
			if len(errs) != 1 {
				return false
			}
			err = errs[0]
		default:
			err = errors.Unwrap(err)
		}
	}
	return false
}

type lifecycleWriter struct {
	io.Writer
	mu sync.Mutex
}

func (w *lifecycleWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.Writer.Write(p)
}

func stopAccountUsers(ctx context.Context, space, acct string, force bool, notice io.Writer) error {
	boxes, err := resolveTeardownBoxes(ctx, space)
	if err != nil {
		return err
	}
	// Check every box before the first stop: a refusal must stop nothing.
	var users []string
	for _, b := range boxes {
		if b.Container == nil || !boxstate.ContainerRunning(b.Container.Status) {
			continue
		}
		selected := b.Config != nil && b.Config.Account == acct
		labels := parseLabels(b.Container.Labels)
		actual, actualKnown := labels[agentbox.LabelAccount]
		actualKnown = actualKnown && actual != ""
		// Generic shells deliberately omit the account label. The runtime's
		// explicit agent=none label proves that omission is intentional.
		if !actualKnown && labels[agentbox.LabelAgent] == "none" {
			actualKnown = true
		}
		selected = selected || actual == acct
		// Old/unknown runtime metadata is not proof that a native leaf is unused.
		if !actualKnown {
			return fmt.Errorf("cannot determine runtime account for box %s; stop it first", b.Name)
		}
		if !selected {
			continue
		}
		if !force {
			return asUserError(fmt.Errorf("account %s is used by running box %s; stop its boxes before modifying native state", acct, b.Name))
		}
		users = append(users, b.Name)
	}
	c := container.New(space)
	for _, name := range users {
		// "not found" can also come from a tool in the VM that a stop step ran.
		if err := stopAgentboxRuntime(ctx, c, space, name, notice); err != nil && (!isContainerGone(err) || !consumerStopped(ctx, c, name)) {
			return err
		}
	}
	return nil
}

// consumerStopped looks the box up again after a failed stop. Its native
// state may be removed only when the container is gone or explicitly stopped.
func consumerStopped(ctx context.Context, c *container.Client, name string) bool {
	d, err := c.Inspect(ctx, name)
	if err != nil {
		return containerAbsenceProven(ctx, name, err)
	}
	return d.InactiveTaskFieldsObserved
}

func stopSpaceRuntime(ctx context.Context, space string, notice io.Writer) error {
	if !spaceenv.Native() {
		if boot, err := spaceconfig.LoadBootstrap(space); err == nil {
			return stopControllerSpace(ctx, boot, notice, false)
		} else if !errors.Is(err, spaceconfig.ErrLegacySchema) && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	inst, found, err := spaceDestroyFindInstance(ctx, space)
	if err != nil {
		return err
	}
	if !found || inst.Status == "Stopped" {
		return nil
	}
	graceful, cancel := context.WithTimeout(ctx, 2*time.Minute)
	boxes, resolveErr := resolveTeardownBoxes(graceful, space)
	if resolveErr == nil {
		for _, b := range boxes {
			if err := stopAgentboxRuntimePartsObserved(graceful, container.New(space), space, b.Name, notice, b.Container != nil && boxstate.ContainerRunning(b.Container.Status), false, b.Container == nil); err != nil && !isContainerGone(err) {
				cliWarn(logging.Host, "stop box %s: %v", b.Name, err)
			}
		}
	} else {
		cliWarn(logging.Host, "guest cleanup unavailable: %v", resolveErr)
	}
	if resolveErr == nil {
		if err := lifecycleReapOrphanedNetns(graceful, space, notice); err != nil {
			cliWarn(logging.Host, "leaked netns cleanup: %v", err)
		}
	}
	err = vmhost.New().Stop(graceful, space)
	cancel()
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	cliWarn(logging.Host, "graceful shutdown failed; forcing VM stop; unflushed writes may be lost")
	return forceVMStop(ctx, space)
}

// forceVMStop is the forced VM stop after a failed graceful stop. It follows
// the caller's context (its deadline or Ctrl+C), never a fixed bound of its
// own. Tests replace it.
var forceVMStop = func(ctx context.Context, name string) error {
	return vmhost.New().ForceStop(ctx, name, true)
}

func deleteSpaceRuntime(ctx context.Context, space string, notice io.Writer) error {
	pids, pidErr := vmhost.VMProcessIDs(space)
	if err := stopSpaceRuntime(ctx, space, notice); err != nil {
		return err
	}
	if inst, found, err := spaceDestroyFindInstance(ctx, space); err != nil {
		return err
	} else if found {
		force := inst.Status != "Stopped"
		if force {
			if pidErr == nil {
				pidErr = vmhost.RequireVMProcessesStopped(space, inst.VMType, pids)
			}
			if pidErr != nil {
				return fmt.Errorf("VM still reports %s and shutdown could not be verified; repair its Lima configuration and stop it before retrying (account disk and bundle retained): %w", inst.Status, pidErr)
			}
			cliNotice(logging.Host, "VM reports %s after shutdown; verified its processes exited, removing stale runtime metadata", inst.Status)
		}
		if err := spaceDestroyDelete(ctx, space, force); err != nil {
			return err
		}
	}
	if _, found, err := spaceDestroyFindInstance(ctx, space); err != nil {
		return err
	} else if found {
		return errors.New("old VM still exists; refusing replacement or account disk deletion")
	}
	return nil
}
