package vm

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/vmapi"
)

// BootMachine is the part of Client used after checking disk ownership and
// obtaining consent for the shared folders.
type BootMachine interface {
	AccountDiskBlank(context.Context, string) (bool, error)
	CreateWithSpec(context.Context, string, Spec) error
	SetResources(context.Context, string, Resources) error
	SetInstanceMounts(string, []Mount) error
	SetAccountDisk(string, string, bool) error
	Start(context.Context, string) error
}

// Boot keeps host observations, the final grant check and progress reporting
// with the caller. The caller holds the lifecycle lock through deployment.
type Boot struct {
	Machine        BootMachine
	HostFacts      func() vmapi.NestedHostFacts
	Lookup         func(context.Context, string) (Instance, bool, error)
	RecheckFolders func(context.Context, *spaceconfig.Bootstrap) error
	Step           func(context.Context, string, func(context.Context) error) error
	Formatting     func(string)
	Notice         func(string)
}

// Start creates a missing VM or configures a stopped one. Only a pending
// initialization with no UUID may ask for proof that the data disk is blank.
func (b Boot) Start(ctx context.Context, boot *spaceconfig.Bootstrap, mounts []Mount, found bool) error {
	format := false
	if boot.Initializing && boot.DiskUUID == "" {
		blank, err := b.Machine.AccountDiskBlank(ctx, boot.DiskID)
		if err != nil {
			return fmt.Errorf("check pending data disk initialization: %w", err)
		}
		format = blank
	}
	if found {
		return b.startExisting(ctx, boot, mounts, format)
	}
	if usesImageBundle(boot.VM.Backend) {
		b.Formatting(boot.VM.Disk)
	}
	if err := b.Step(ctx, "Preparing VM system disk", func(ctx context.Context) error {
		return b.Machine.CreateWithSpec(ctx, boot.Name, Spec{
			Mounts: mounts, DiskID: boot.DiskID, Format: format,
			CPUs: boot.VM.CPUs, Memory: boot.VM.Memory, Disk: boot.VM.Disk, Image: boot.VM.Image,
		})
	}); err != nil {
		return err
	}
	return b.bootConfigured(ctx, boot, mounts)
}

// StartRetained only boots an existing stopped VM for upgrade inspection.
// It keeps the mount locations needed by the old controller and never formats.
func (b Boot) StartRetained(ctx context.Context, boot *spaceconfig.Bootstrap, mounts []Mount) error {
	return b.startExisting(ctx, boot, mounts, false)
}

func (b Boot) startExisting(ctx context.Context, boot *spaceconfig.Bootstrap, mounts []Mount, format bool) error {
	if err := b.Machine.SetInstanceMounts(boot.Name, mounts); err != nil {
		return err
	}
	if err := b.Machine.SetAccountDisk(boot.Name, boot.DiskID, format); err != nil {
		return err
	}
	return b.bootConfigured(ctx, boot, mounts)
}

// ConfigureResources reapplies saved settings even after an interrupted start.
func (b Boot) ConfigureResources(ctx context.Context, boot *spaceconfig.Bootstrap) error {
	resources, notice, err := InspectBootResources(ctx, boot, b.HostFacts(), b.Lookup)
	if err != nil {
		return err
	}
	if err := b.Machine.SetResources(ctx, boot.Name, resources); err != nil {
		return fmt.Errorf("apply saved VM resources before starting: %w", err)
	}
	if notice != "" {
		b.Notice(notice)
	}
	return nil
}

func (b Boot) bootConfigured(ctx context.Context, boot *spaceconfig.Bootstrap, mounts []Mount) error {
	if err := b.ConfigureResources(ctx, boot); err != nil {
		return err
	}
	if err := b.RecheckFolders(ctx, boot); err != nil {
		return err
	}
	if err := CheckBootFolders(boot.VM.Backend, mounts); err != nil {
		return err
	}
	err := b.Step(ctx, "Booting VM", func(ctx context.Context) error { return b.Machine.Start(ctx, boot.Name) })
	// A replacement in progress has its own recovery command.
	if err != nil && boot.ImageUpdate == nil && vmapi.IsLibkrun(boot.VM.Backend) {
		return trialBootError(boot.Name, err)
	}
	// Lima can reject nesting at runtime even when host checks passed.
	if err != nil && vmapi.NestedPreference(boot.VM.NestedVirtualization) == "on" {
		return fmt.Errorf("%w; use yoloctl space set %s --nested-virtualization off to disable the requested setting", err, boot.Name)
	}
	return err
}

func trialBootError(space string, err error) error {
	var path *os.PathError
	if !errors.As(err, &path) || path.Path != "/dev/kvm" {
		return err
	}
	var advice string
	switch {
	case errors.Is(err, os.ErrNotExist):
		advice = "This space needs KVM. Ask your administrator to make /dev/kvm available on this computer."
	case errors.Is(err, os.ErrPermission):
		advice = "Your Linux account cannot open /dev/kvm for reading and writing. Ask your administrator for KVM access."
	default:
		return err
	}
	return fmt.Errorf("%s Space %s is saved. Once KVM is available, repeat your command with the same options if you used space start --update-controller or space upgrade. Otherwise, run yoloctl space start %s. %w", advice, space, space, err)
}
