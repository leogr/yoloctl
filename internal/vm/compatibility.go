package vm

import (
	"context"
	"errors"
	"io/fs"
	"slices"

	"github.com/leogr/yoloctl/internal/spaceconfig"
)

// RecreateArgs selects this build's VM while keeping the caller's flags in order.
func RecreateArgs(space, backend string, flags ...string) []string {
	args := append([]string{"space", "recreate", space}, flags...)
	if backend == "firecracker" {
		args = append(args, "--update-vm-image")
	}
	return args
}

// SharesAtOldPlaces reads configured mounts even when the VM is stopped.
func SharesAtOldPlaces(space string, configuredMounts func(string) ([]Mount, error)) (bool, error) {
	mounts, err := configuredMounts(space)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil // no VM yet
	}
	return slices.ContainsFunc(mounts, func(m Mount) bool { return m.MountPoint == "" || m.MountPoint == m.Location }), err
}

// CheckCommandImage never boots a VM. A bundle needs the running guest for
// its compatibility check. A template can be checked while stopped.
func CheckCommandImage(ctx context.Context, boot *spaceconfig.Bootstrap, lookup func(context.Context, string) (Instance, bool, error), check func(context.Context, *spaceconfig.Bootstrap) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if boot.ImageUpdate != nil {
		return PendingImageUpdate(boot)
	}
	if usesImageBundle(boot.VM.Backend) {
		inst, found, err := lookup(ctx, boot.Name)
		if err != nil || !found || inst.Status != "Running" {
			return err
		}
	}
	return check(ctx, boot)
}
