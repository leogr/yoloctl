package main

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/leogr/yoloctl/internal/controller"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/leogr/yoloctl/internal/vmapi"
)

// A non-running check may have a positive stop or only an unavailable VM.
type controllerSpaceNotRunning struct {
	space   string
	stopped bool
	missing bool
}

func (e controllerSpaceNotRunning) Error() string {
	switch {
	case e.stopped:
		return vmapi.SpaceStoppedError(e.space).Error()
	case e.missing:
		return fmt.Sprintf("space %s is not running; start it with: yoloctl space start %s", e.space, e.space)
	default:
		return fmt.Sprintf("space %s is not running", e.space)
	}
}

func (e controllerSpaceNotRunning) Unwrap() error {
	if e.stopped {
		return vmapi.SpaceStoppedError(e.space)
	}
	return nil
}

// Observe a failed read's pinned space. A stop in a replacement declaration,
// a mismatched build or a failed lookup cannot explain the old link.
func observeStoppedSpace(ctx context.Context, target controllerTarget) vmapi.SpaceStoppedError {
	if target.Operator || ctx.Err() != nil {
		return ""
	}
	boot, err := controllerSpaceBootstrap(target.Space)
	if err != nil || boot.DiskID != target.DiskID {
		return ""
	}
	return lookupStoppedSpace(ctx, boot.Name, boot.DiskID)
}

func lookupStoppedSpace(ctx context.Context, space, diskID string) vmapi.SpaceStoppedError {
	probe, cancel := context.WithTimeout(ctx, vmhost.GuestProbeTimeout)
	defer cancel()
	instance, found, err := controllerSpaceLookup(probe, space)
	if err != nil || probe.Err() != nil || !found || instance.Status != "Stopped" {
		return ""
	}
	// The adapter inventory can have waited across a declaration change.
	current, err := loadRequiredSpaceBootstrap(space)
	if err != nil || probe.Err() != nil || current.DiskID != diskID || current.ImageUpdate != nil {
		return ""
	}
	return vmapi.SpaceStoppedError(space)
}

// A failed stream keeps its original error, including any uncertain outcome.
func withStoppedSpaceHint(err error, stopped vmapi.SpaceStoppedError) error {
	if err == nil || stopped == "" {
		return err
	}
	return fmt.Errorf("%s (%w)", stopped.Error(), err)
}

func controllerReadLost(err error) bool {
	var unknown *controller.OutcomeUnknown
	return errors.As(err, &unknown) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}
