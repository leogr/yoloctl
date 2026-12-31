package vm

import (
	"context"
	"fmt"
	"strconv"

	"github.com/leogr/yoloctl/internal/lima"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/vmapi"
)

// ValidateNestedCreateRequest defers decisions that need the actual instance.
func ValidateNestedCreateRequest(preference, backend string, host vmapi.NestedHostFacts) error {
	if err := vmapi.ValidateNestedPreference(preference); err != nil {
		return err
	}
	if preference != "on" || (host.OS == "darwin" && !usesImageBundle(backend)) {
		return nil
	}
	_, err := vmapi.ResolveNestedVirtualization(preference, backend, vmapi.Instance{}, host)
	return fmt.Errorf("%w; create with --nested-virtualization off or auto", err)
}

// InspectBootResources resolves the saved settings for a stopped VM, including
// a newly created one. Show the notice only after applying the settings.
func InspectBootResources(ctx context.Context, boot *spaceconfig.Bootstrap, host vmapi.NestedHostFacts, lookup func(context.Context, string) (Instance, bool, error)) (Resources, string, error) {
	var instance vmapi.Instance
	if host.OS == "darwin" && !usesImageBundle(boot.VM.Backend) {
		row, found, err := lookup(ctx, boot.Name)
		if err != nil {
			return Resources{}, "", err
		}
		if !found {
			return Resources{}, "", fmt.Errorf("VM for space %q is not listed", boot.Name)
		}
		instance = row
	}
	result, err := vmapi.ResolveNestedVirtualization(boot.VM.NestedVirtualization, boot.VM.Backend, instance, host)
	if err != nil {
		return Resources{}, "", fmt.Errorf("nested virtualization: %w; use yoloctl space set %s --nested-virtualization off", err, boot.Name)
	}
	resources := vmapi.Resources{CPUs: boot.VM.CPUs, Memory: boot.VM.Memory}
	if result.Managed {
		resources.NestedVirtualization = &result.Enabled
	}
	return resources, nestedBootNotice(boot.Name, boot.VM.Backend, boot.VM.NestedVirtualization, result), nil
}

func nestedBootNotice(name, backend, preference string, result vmapi.NestedResolution) string {
	if usesImageBundle(backend) || vmapi.NestedPreference(preference) != "auto" || result.Enabled {
		return ""
	}
	return fmt.Sprintf("nested virtualization is not enabled by yoloctl for space %s: %s. To silence this: yoloctl space set %s --nested-virtualization off", name, result.Reason, name)
}

// NestedStatus separates the saved preference, configured value and current
// host eligibility. None of these establishes effective guest support.
type NestedStatus struct {
	Preference, Configured, ConfigurationNote, HostEligibility, Reason string
}

func InspectNesting(boot *spaceconfig.Bootstrap, instance Instance, hostFacts func() vmapi.NestedHostFacts) NestedStatus {
	var view NestedStatus
	view.Preference = vmapi.NestedPreference(boot.VM.NestedVirtualization)
	if usesImageBundle(boot.VM.Backend) {
		view.Configured = "not managed"
		view.HostEligibility = "not assessed"
		view.Reason = "Firecracker nested KVM depends on host KVM support and the guest kernel"
		if vmapi.IsLibkrun(boot.VM.Backend) {
			view.Reason = "yoloctl does not manage nested virtualization for libkrun"
		}
		return view
	}
	view.ConfigurationNote = " (configured in instance file)"
	host := hostFacts()
	view.HostEligibility = "not eligible"
	if host.Eligible() {
		view.HostEligibility = "eligible"
	}
	if host.OS != "darwin" {
		view.HostEligibility = "not managed on this system"
	} else if host.Chip == "" || host.Version == "" {
		view.HostEligibility = "unavailable"
	}
	result, _ := vmapi.ResolveNestedVirtualization("auto", boot.VM.Backend, instance, host)
	view.Reason = result.Reason
	value, err := lima.InstanceNestedVirtualization(boot.Name)
	switch {
	case err != nil:
		view.Configured = "unavailable"
	case value == nil:
		view.Configured = "not set"
	default:
		view.Configured = strconv.FormatBool(*value)
	}
	return view
}
