package vm

import (
	"errors"
	"os"

	"github.com/leogr/yoloctl/internal/spaceconfig"
)

// WorkloadSystemd selects the cgroup layout for a host operation that needs
// the runnable driver, even when the saved backend name is recognized.
func WorkloadSystemd(space string) (bool, error) {
	driver, err := ForSpace(space)
	if err != nil {
		return false, err
	}
	return !usesImageBundle(driver.Kind()), nil
}

// ServicesUseVMInit reads the saved service choice without requiring a linked
// driver. Missing and legacy records retain the systemd path.
func ServicesUseVMInit(space string) (bool, error) {
	b, err := spaceconfig.LoadBootstrap(space)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, spaceconfig.ErrLegacySchema) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return usesImageBundle(b.VM.Backend), nil
}
