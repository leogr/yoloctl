package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/leogr/yoloctl/internal/config"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	vmhost "github.com/leogr/yoloctl/internal/vm"
)

type absentSpaceError struct{ name, advice string }

func (e absentSpaceError) Error() string {
	return fmt.Sprintf("space %q does not exist%s", e.name, e.advice)
}
func (e absentSpaceError) Unwrap() error { return fs.ErrNotExist }

// missingSpace names the way on for the space that commands use without a name.
// "space use" can't change another name in --space, nor YOLOCTL_SPACE.
func missingSpace(name string) error {
	e := absentSpaceError{name: name}
	space, source, err := config.ResolveSpace("", false)
	if err == nil && space == name && source != config.SourceEnvironment {
		e.advice = fmt.Sprintf(". Create it with yoloctl space create %s --workdir PATH --account NAME, or choose another one with yoloctl space use NAME.", name)
	}
	return asUserError(e)
}

func loadRequiredSpaceBootstrap(name string) (*spaceconfig.Bootstrap, error) {
	boot, err := spaceconfig.LoadBootstrap(name)
	return boot, classifySpaceBootstrapError(name, err)
}

// A retained bundle with a missing bootstrap needs recovery. Keep the raw
// bootstrap loader available to discovery and creation paths.
func classifySpaceBootstrapError(name string, err error) error {
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	dir, pathErr := layout.SpaceBundleDir(name)
	if pathErr != nil {
		return pathErr
	}
	_, statErr := os.Lstat(dir)
	switch {
	case errors.Is(statErr, fs.ErrNotExist):
		return missingSpace(name)
	case statErr != nil:
		return statErr
	default:
		return fmt.Errorf("space %q has no declaration; restore its bundle: %w", name, err)
	}
}

// SSH and VM logs can inspect a retained VM without a bootstrap. An exact
// local metadata check on the missing-name path keeps those recovery commands
// available even when a hypervisor CLI cannot run.
func requireSpaceRuntimeTarget(name string) error {
	return vmhost.RequireRuntimeTarget(name, missingSpace, asUserError)
}
