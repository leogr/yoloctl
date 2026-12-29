package vm

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/spaceconfig"
)

// SSH and VM logs can inspect a retained VM without a bootstrap. An exact
// local metadata check on the missing-name path keeps those recovery commands
// available even when a hypervisor CLI cannot run.
func RequireRuntimeTarget(name string, missing func(string) error, conflict func(error) error) error {
	_, err := spaceconfig.LoadBootstrap(name)
	if err == nil || (!errors.Is(err, fs.ErrNotExist) && !errors.Is(err, spaceconfig.ErrLegacySchema)) {
		return err
	}
	// Without a backend declaration the runtime commands would select Lima.
	// Refuse to use that fallback when Firecracker metadata survives.
	firecracker, err := layout.FirecrackerInstanceDir(name)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(firecracker); err == nil {
		return conflict(fmt.Errorf("space %q has conflicting firecracker VM metadata; restore its bootstrap before managing it", name))
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	bundle, err := layout.SpaceBundleDir(name)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(bundle); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	instance, err := layout.LimaInstanceDir("", name)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(instance); !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	// Another declaration may still name the home of an orphaned Lima VM.
	// Keep that recovery path without requiring limactl to prove absence.
	homes, err := spaceconfig.LimaHomes()
	if err != nil {
		return err
	}
	for _, home := range homes {
		dir, err := layout.LimaInstanceDir(home, name)
		if err != nil {
			return err
		}
		if dir == instance {
			continue
		}
		if _, err := os.Lstat(dir); !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return missing(name)
}
