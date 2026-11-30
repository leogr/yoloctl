package vmguest

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/leogr/yoloctl/internal/vmwire"
)

func (m *unitRegistry) quiesceChatForArchive(spec vmwire.Unit, stop bool) error {
	disk, _, err := vmwire.ChatServiceBinding(spec)
	if err != nil {
		return err
	}
	if disk != m.boot.DiskID {
		return errors.New("chat archive writer check requires the booted disk")
	}
	_, unlock := m.lockName(spec.Name)
	unit := m.lookup(spec.Name)
	if unit != nil {
		if !slices.Equal(unit.spec.Args, spec.Args) {
			unlock()
			return errors.New("cannot identify the managed chat archive writer")
		}
		if stop {
			// Mark this exact incarnation while holding its name guard.
			unit.requestStop()
			unlock()
			if err := m.waitStopped(unit); err != nil {
				return err
			}
			return m.quiesceChatForArchive(spec, false)
		}
		select {
		case <-unit.done:
		default:
			unlock()
			return errors.New("managed chat service has not stopped; use space export --stop")
		}
	}
	defer unlock()
	return chatArchiveGroupEmpty(unitGroup(spec.Name))
}

func chatArchiveGroupEmpty(group string) error {
	raw, err := os.ReadFile(filepath.Join(group, "cgroup.events"))
	if errors.Is(err, os.ErrNotExist) {
		if _, statErr := os.Stat(group); errors.Is(statErr, os.ErrNotExist) {
			return nil
		}
	}
	if err != nil {
		return fmt.Errorf("cannot verify that the managed chat writer stopped: %w", err)
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if line == "populated 0" {
			return nil
		}
	}
	return errors.New("cannot verify that the managed chat writer stopped")
}
