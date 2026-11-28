package main

import (
	"context"
	"errors"
	"fmt"

	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/leogr/yoloctl/internal/vmapi"
)

// Keep the shared preflight's CLI wording while live readers opt in to the
// stopped-space diagnostic.
type controllerSpaceNotRunning struct {
	space   string
	stopped bool
	missing bool
}

func (e controllerSpaceNotRunning) Error() string {
	return fmt.Sprintf("space %s is not running; start it with: yoloctl space start %s", e.space, e.space)
}

func (e controllerSpaceNotRunning) Unwrap() error {
	if e.stopped {
		return vmapi.SpaceStoppedError(e.space)
	}
	return nil
}

func viewSpaceError(err error) error {
	var stopped vmapi.SpaceStoppedError
	if errors.As(err, &stopped) {
		return asUserError(stopped)
	}
	var notRunning controllerSpaceNotRunning
	if errors.As(err, &notRunning) && !notRunning.missing {
		return asUserError(fmt.Errorf("space %s is not running", notRunning.space))
	}
	return err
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
	probe, cancel := context.WithTimeout(ctx, vmhost.GuestProbeTimeout)
	defer cancel()
	instance, found, err := controllerSpaceLookup(probe, boot.Name)
	if err == nil && probe.Err() == nil && found && instance.Status == "Stopped" {
		return vmapi.SpaceStoppedError(boot.Name)
	}
	return ""
}
