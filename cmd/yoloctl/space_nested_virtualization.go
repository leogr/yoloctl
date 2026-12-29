package main

import (
	"context"
	"fmt"

	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/leogr/yoloctl/internal/vmapi"
)

var nestedHostFacts = vmapi.ReadNestedHostFacts

func applySpaceBootResources(ctx context.Context, boot *spaceconfig.Bootstrap, vm controllerDeploymentVM) error {
	resources, notice, err := vmhost.InspectBootResources(ctx, boot, nestedHostFacts(), lookupDeploymentVM)
	if err != nil {
		return err
	}
	if err := vm.SetResources(ctx, boot.Name, resources); err != nil {
		return fmt.Errorf("apply saved VM resources before starting: %w", err)
	}
	if notice != "" {
		cliNotice(logging.Host, "%s", notice)
	}
	return nil
}

func fillNestedSpaceShow(view *spaceShowData, boot *spaceconfig.Bootstrap) {
	status := vmhost.InspectNesting(boot, view.Instance, nestedHostFacts)
	view.NestedPreference = status.Preference
	view.NestedConfigured = status.Configured
	view.nestedConfigNote = status.ConfigurationNote
	view.NestedHostEligibility = status.HostEligibility
	view.NestedReason = status.Reason
}

// startSpaceVM retains the off remedy for Lima's runtime support rejection,
// which cannot be predicted solely from host facts before first boot.
func startSpaceVM(ctx context.Context, boot *spaceconfig.Bootstrap, vm controllerDeploymentVM) error {
	if err := cliRunStep(ctx, "Booting VM", func(ctx context.Context) error { return vm.Start(ctx, boot.Name) }); err != nil {
		if vmapi.NestedPreference(boot.VM.NestedVirtualization) == "on" {
			return fmt.Errorf("%w; use yoloctl space set %s --nested-virtualization off to disable the requested setting", err, boot.Name)
		}
		return err
	}
	return nil
}
