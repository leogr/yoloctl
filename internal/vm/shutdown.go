package vm

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/leogr/yoloctl/internal/vmapi"
)

// Shutdown runs the selected VM's stops with the host's progress reporting.
type Shutdown struct {
	Graceful func(context.Context) error
	Force    func(context.Context) error
	Warn     func()
}

// Stop starts the grace period after workload cleanup. The caller keeps
// controller admission closed until this returns.
func (s Shutdown) Stop(ctx context.Context) error {
	graceful, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	return s.finish(ctx, s.Graceful(graceful))
}

// StopLegacy includes the old guest cleanup in the same grace period.
func (s Shutdown) StopLegacy(ctx context.Context, cleanup func(context.Context)) error {
	graceful, cancel := context.WithTimeout(ctx, 2*time.Minute)
	cleanup(graceful)
	err := s.Graceful(graceful)
	cancel()
	return s.finish(ctx, err)
}

func (s Shutdown) finish(ctx context.Context, err error) error {
	if err == nil || errors.Is(err, vmapi.ErrHostStoragePaused) {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	s.Warn()
	return s.Force(ctx)
}

// Removal has no data disk operation. Stop drains the space and stops the VM.
// Lookup and Delete address the VM alone.
type Removal struct {
	Stop   func(context.Context, string) error
	Lookup func(context.Context, string) (Instance, bool, error)
	Delete func(context.Context, string, bool) error
	Stale  func(string)
}

// Remove takes process evidence before shutdown. Only a stale status needs
// that evidence. Always confirm absence, even if the first lookup found no VM.
func (r Removal) Remove(ctx context.Context, space string) error {
	pids, pidErr := vmProcessIDs(space)
	if err := r.Stop(ctx, space); err != nil {
		return err
	}
	if inst, found, err := r.Lookup(ctx, space); err != nil {
		return err
	} else if found {
		force := inst.Status != "Stopped"
		if force {
			if pidErr == nil {
				pidErr = requireVMProcessesStopped(space, inst.VMType, pids)
			}
			if pidErr != nil {
				if vmapi.IsLibkrun(inst.VMType) {
					return fmt.Errorf("VM still reports %s. The account disk and bundle were kept. Stop the space with its trial build before retrying: %w", inst.Status, pidErr)
				}
				return fmt.Errorf("VM still reports %s and shutdown could not be verified; repair its Lima configuration and stop it before retrying (account disk and bundle retained): %w", inst.Status, pidErr)
			}
			r.Stale(inst.Status)
		}
		if err := r.Delete(ctx, space, force); err != nil {
			return err
		}
	}
	if _, found, err := r.Lookup(ctx, space); err != nil {
		return err
	} else if found {
		return errors.New("old VM still exists; refusing replacement or account disk deletion")
	}
	return nil
}
