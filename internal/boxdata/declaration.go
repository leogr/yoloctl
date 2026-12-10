// Package boxdata describes and maintains the native per-box data leaves.
package boxdata

import (
	"fmt"
	"maps"
	"slices"

	"github.com/leogr/yoloctl/internal/layout"
)

const (
	ReadOnly  = "ro"
	ReadWrite = "rw"
)

// Declarations maps one literal folder name to its bind mode.
type Declarations map[string]string

func (d Declarations) Validate() error {
	for _, folder := range slices.Sorted(maps.Keys(d)) {
		if err := layout.ValidateName("data mount folder", folder); err != nil {
			return fmt.Errorf("data_mounts: %w", err)
		}
		switch mode := d[folder]; mode {
		case ReadOnly, ReadWrite:
		default:
			return fmt.Errorf("data_mounts.%s: mode %q must be ro or rw", folder, mode)
		}
	}
	return nil
}
