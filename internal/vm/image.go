package vm

import (
	"context"
	"errors"
	"fmt"

	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/vmapi"
	"github.com/leogr/yoloctl/internal/vmshare"
)

// A bundle-backed VM keeps its saved image until an explicit update.
// Other VMs use the current build's template at recreation.
func usesImageBundle(backend string) bool {
	return vmapi.UsesVMImage(backend)
}

// CheckImageUpdate validates the destination before host catalogue and disk
// checks. The request and any recovery checkpoint are inspected afterwards.
func CheckImageUpdate(boot *spaceconfig.Bootstrap) error {
	if !usesImageBundle(boot.VM.Backend) {
		return errors.New("VM image update flags apply only to Firecracker spaces")
	}
	if boot.Initializing || boot.DiskUUID == "" || boot.Import != nil {
		return errors.New("finish space initialization/import before updating its VM image")
	}
	return nil
}

// CheckRetainedImage checks a plain recreation that keeps the saved image.
func CheckRetainedImage(ctx context.Context, boot *spaceconfig.Bootstrap, bundle string) error {
	if bundle != boot.Bundle && usesImageBundle(boot.VM.Backend) {
		return errors.New("controller build differs; use space start --update-controller before recreating")
	}
	if vmapi.IsLibkrun(boot.VM.Backend) {
		trial, err := trialChecks(boot.VM.Backend)
		if err != nil {
			return err
		}
		return trial.CheckRetainedImage(ctx, boot.VM.Image)
	}
	return nil
}

// UpdateControllerOnReplacement selects the current build for a freshly
// provisioned VM. A retained bundle keeps its existing controller choice.
func UpdateControllerOnReplacement(boot *spaceconfig.Bootstrap) bool {
	return !usesImageBundle(boot.VM.Backend)
}

// PendingImageUpdate gives the remedy for a saved replacement checkpoint.
func PendingImageUpdate(boot *spaceconfig.Bootstrap) error {
	return fmt.Errorf("space %s has a pending VM image update; resume with space recreate %s --update-vm-image, or recover with --rollback-vm-image (compatible images only)", boot.Name, boot.Name)
}

// ImageChange identifies the requested media. An empty source asks for the
// build's default. A retry must resolve to the saved target.
type ImageChange struct {
	Source  string
	backend string
	retry   bool
}

// InspectImageUpdate selects the source without opening or preparing media.
// The host retains the lifecycle lock through preparation and publication.
func InspectImageUpdate(boot *spaceconfig.Bootstrap, source string, rollback bool, bundle string) (ImageChange, error) {
	u := boot.ImageUpdate
	if u != nil && u.Bundle != bundle {
		return ImageChange{}, errors.New("pending VM image update belongs to a different yoloctl build; resume with that build")
	}
	if rollback && u == nil {
		return ImageChange{}, errors.New("no pending VM image update to roll back; use --vm-image for an explicit replacement")
	}
	if u != nil && source != "" {
		return ImageChange{}, PendingImageUpdate(boot)
	}
	if rollback {
		source = u.Previous
	} else if u != nil {
		source = u.Target
	}
	if vmapi.IsLibkrun(boot.VM.Backend) && source == "" {
		return ImageChange{}, errors.New("select the libkrun trial image with --vm-image DIR")
	}
	return ImageChange{Source: source, backend: boot.VM.Backend, retry: u != nil && !rollback}, nil
}

// Prepare verifies protocol, manifest and bytes before any VM teardown.
// Rollback can use the previous image only when this build supports it.
func (change ImageChange) Prepare(ctx context.Context, resolve func(context.Context, string, string) (string, error)) (string, error) {
	target, err := resolve(ctx, change.backend, change.Source)
	if err != nil {
		return "", fmt.Errorf("verify replacement VM image (existing VM unchanged): %w", err)
	}
	if change.retry && target != change.Source {
		return "", errors.New("pending VM image identity changed; refusing replacement")
	}
	return target, nil
}

type trialPreflight interface {
	CheckSharedFileMemory(name, image string) error
	CheckRetainedImage(context.Context, string) error
	FolderLimit() int
	CheckBootFolders([]Mount) error
}

// CheckSharedFileMemory checks the stopped VM's recorded image before saving.
func CheckSharedFileMemory(boot *spaceconfig.Bootstrap) error {
	trial, err := trialChecks(boot.VM.Backend)
	if err != nil {
		return err
	}
	return trial.CheckSharedFileMemory(boot.Name, boot.VM.Image)
}

func trialChecks(backend string) (trialPreflight, error) {
	d, err := Driver(backend)
	if err != nil {
		return nil, err
	}
	trial, ok := d.(trialPreflight)
	if !ok {
		return nil, errors.New("use the libkrun trial build with folder support")
	}
	return trial, nil
}

// FolderLimit returns zero when there is no separate slot limit. Leave
// existing engines alone, including Firecracker on a non-amd64 host.
func FolderLimit(backend string) (int, error) {
	if !vmapi.IsLibkrun(backend) {
		return 0, nil
	}
	trial, err := trialChecks(backend)
	if err != nil {
		return 0, err
	}
	return trial.FolderLimit(), nil
}

// CheckBootFolders opens the approved folders as the selected helper will.
// The host handles consent and catalogue creation before this check.
func CheckBootFolders(backend string, mounts []Mount) error {
	if vmapi.IsLibkrun(backend) {
		trial, err := trialChecks(backend)
		if err != nil {
			return err
		}
		if limit := trial.FolderLimit(); len(mounts) > limit {
			return fmt.Errorf("these folders need %d slots. This launcher has %d. Use the trial build and image that support these folders", len(mounts), limit)
		}
		return trial.CheckBootFolders(mounts)
	}
	if backend != "firecracker" {
		return nil
	}
	for _, m := range mounts {
		share, err := vmshare.Open(m.Location, m.Writable)
		if err != nil {
			return err
		}
		_ = share.Close()
	}
	return nil
}

// WorkloadPoolImageAdvice names both commands because the guest knows
// only that it is a microVM.
func WorkloadPoolImageAdvice(space string) string {
	return fmt.Sprintf("On the host, run yoloctl space recreate %[1]s --update-vm-image for Firecracker. For libkrun, run yoloctl space recreate %[1]s --vm-image DIR with a verified image for this build.", space)
}
