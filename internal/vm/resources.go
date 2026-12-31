package vm

import (
	"context"
	"fmt"

	"github.com/leogr/yoloctl/internal/resources"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/vmapi"
)

// AutomaticCPUs returns the boot count and the host measurement behind it.
func AutomaticCPUs(backend string, host resources.HostCPU) (int, string, error) {
	maximum := vmapi.MaxCPUs(backend)
	n, clipped, err := resources.VMCPUs(host, maximum)
	if err != nil {
		return 0, "", err
	}
	basis := host.Describe()
	if clipped {
		label := "Firecracker"
		if vmapi.IsLibkrun(backend) {
			label = backend
		}
		basis += fmt.Sprintf(", capped at %d on %s", maximum, label)
	}
	return n, basis, nil
}

// DeclaredInstances lists each driver represented by a saved space once for
// automatic memory selection. Unused drivers need no installed tools.
func DeclaredInstances(ctx context.Context) ([]Instance, error) {
	names, err := spaceconfig.List()
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var rows []Instance
	for _, name := range names {
		driver, err := ForSpace(name)
		if err != nil {
			return nil, err
		}
		if seen[driver.Kind()] {
			continue
		}
		seen[driver.Kind()] = true
		instances, err := driver.List(ctx)
		if err != nil {
			return nil, err
		}
		rows = append(rows, instances...)
	}
	return rows, nil
}

// SupportsSharedFileMemory reports whether a space can choose how its
// shared files are mapped by programs in the VM.
func SupportsSharedFileMemory(backend string) bool {
	return vmapi.IsLibkrun(backend)
}

// ResourceChange contains the editable VM boot settings. An edit does not
// select a new driver, image or disk. Data disk growth is a separate operation.
type ResourceChange struct {
	CPUs                               int
	Memory, Disk, NestedVirtualization string
}

// ResourceInputs keeps the observations lazy. A disk refusal must precede
// automatic memory sizing, and its warning must precede the sizing notice.
type ResourceInputs struct {
	BackingAvailable func(backend, space string) (uint64, string, error)
	Memory           func(requested string) (string, error)
	Warn             func(string)
}

// InvalidResource distinguishes rejected settings from failures reading the host.
type InvalidResource struct{ error }

func (e InvalidResource) Unwrap() error { return e.error }

// InspectResources resolves a proposed change without editing the saved
// settings or configuring the VM. The host holds the lock and has checked
// stopped state or admitted the pending import with no VM yet.
func InspectResources(boot *spaceconfig.Bootstrap, want ResourceChange, host ResourceInputs) (spaceconfig.VMSettings, error) {
	next := boot.VM
	if err := vmapi.ValidateNestedPreference(want.NestedVirtualization); err != nil {
		return next, InvalidResource{err}
	}
	disk, err := host.systemDisk(boot, want.Disk)
	if err != nil {
		return next, err
	}
	memory, err := host.Memory(want.Memory)
	if err != nil {
		return next, err
	}
	next.CPUs, next.Memory = want.CPUs, memory
	if err := ValidateBootSize(next); err != nil {
		return boot.VM, InvalidResource{err}
	}
	next.Disk, next.NestedVirtualization = disk, want.NestedVirtualization
	return next, nil
}

// ValidateBootSize checks resolved CPU and RAM settings before creation,
// when inspecting a change and when deciding if an import needs resizing.
func ValidateBootSize(settings spaceconfig.VMSettings) error {
	return vmapi.ValidateResources(settings.Backend, Resources{CPUs: settings.CPUs, Memory: settings.Memory})
}

func (host ResourceInputs) systemDisk(boot *spaceconfig.Bootstrap, requested string) (string, error) {
	if requested == "" || requested == boot.VM.Disk {
		return boot.VM.Disk, nil
	}
	size, err := spaceconfig.VMDiskBytes(requested)
	if err != nil {
		return "", InvalidResource{err}
	}
	saved, err := spaceconfig.VMDiskBytes(boot.VM.Disk)
	if err != nil {
		return "", err
	}
	switch {
	case size < saved:
		return "", InvalidResource{fmt.Errorf("the system disk only grows: %s is smaller than the saved %s", requested, boot.VM.Disk)}
	case size == saved:
		return boot.VM.Disk, nil
	}
	// A size that cannot be lowered must still be formattable at recreate.
	if available, path, err := host.BackingAvailable(boot.VM.Backend, boot.Name); err == nil {
		warning, err := InspectDiskCapacity(boot.VM.Backend, size, available, path, true)
		if err != nil {
			return "", InvalidResource{err}
		}
		if warning != "" {
			host.Warn(warning)
		}
	}
	return spaceconfig.DiskSize(size), nil
}

// InspectDiskCapacity checks format headroom and reports whether the sparse
// disk can be filled. Growing saves a size now for the next recreate.
func InspectDiskCapacity(backend string, size, available uint64, path string, growing bool) (string, error) {
	pause := ""
	if usesImageBundle(backend) {
		need := vmapi.HostStorageStartFree + vmapi.FormatAllocation(backend, size)
		if available < need {
			if growing {
				return "", fmt.Errorf("cannot grow the system disk: %s free on %s, at least %.1f GiB is needed to format a %d GiB system disk; free space first",
					resources.FormatGiB(available), path, float64(need)/float64(spaceconfig.GiB), size/spaceconfig.GiB)
			}
			return "", fmt.Errorf("cannot create space: %s free on %s, at least %.1f GiB is needed to format a %d GiB system disk; free space or choose another config root",
				resources.FormatGiB(available), path, float64(need)/float64(spaceconfig.GiB), size/spaceconfig.GiB)
		}
		pause = ", and the host pauses the VM at 2 GiB free"
	}
	if size <= available {
		return "", nil
	}
	return fmt.Sprintf("the host filesystem has %s free; the VM's %d GiB disk cannot be filled%s", resources.FormatGiB(available), size/spaceconfig.GiB, pause), nil
}
