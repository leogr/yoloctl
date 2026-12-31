package vmapi

import (
	"errors"
	"fmt"
	"math"

	"github.com/leogr/yoloctl/internal/resources"
)

// Resources are a VM's concrete boot CPU count, memory size and optional
// Lima nested-virtualization value. Callers resolve "auto" before applying.
type Resources struct {
	CPUs   int
	Memory string
	// NestedVirtualization, when present, updates Lima's instance-file key.
	NestedVirtualization *bool
}

// ErrNotStopped refuses a resource change while a VM is running, paused,
// starting or of uncertain state. Nothing was changed.
var ErrNotStopped = errors.New("stop the space before changing its VM resources")

// MaxCPUs is an adapter's boot vCPU maximum; zero means no fixed maximum.
func MaxCPUs(backend string) int {
	if IsLibkrun(backend) {
		return math.MaxUint8
	}
	if backend == "firecracker" {
		return 32
	}
	return 0
}

// ValidateResources applies an adapter's boot bounds, so a caller can refuse
// values before saving them. An empty backend is a legacy Lima space.
func ValidateResources(backend string, r Resources) error {
	memory, err := resources.VMBytes(r.Memory)
	if err != nil {
		return err
	}
	if IsLibkrun(backend) {
		return ValidateLibkrunSize(r.CPUs, memory)
	}
	switch backend {
	case "firecracker":
		if r.CPUs < 1 || r.CPUs > MaxCPUs(backend) {
			return errors.New("firecracker requires 1–32 CPUs")
		}
		if memory < 128<<20 || memory%(1<<20) != 0 {
			return errors.New("firecracker memory must be at least 128MiB in whole MiB")
		}
	case "lima", "":
		if r.CPUs < 1 {
			return errors.New("lima requires at least one CPU")
		}
	default:
		return fmt.Errorf("VM backend %q has no resource bounds", backend)
	}
	return nil
}

// ValidateLibkrunSize checks the u8 CPU count and u32 MiB launcher fields
// at admission and when converting saved settings to a launch description.
func ValidateLibkrunSize(cpus int, memory uint64) error {
	if cpus < 1 || cpus > MaxCPUs("libkrun") || memory == 0 || memory%(1<<20) != 0 || memory>>20 > math.MaxUint32 {
		return errors.New("libkrun requires 1–255 CPUs and memory in whole MiB within launcher range")
	}
	return nil
}
