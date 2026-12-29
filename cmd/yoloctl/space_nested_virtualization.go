package main

import (
	"github.com/leogr/yoloctl/internal/spaceconfig"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/leogr/yoloctl/internal/vmapi"
)

var nestedHostFacts = vmapi.ReadNestedHostFacts

func fillNestedSpaceShow(view *spaceShowData, boot *spaceconfig.Bootstrap) {
	status := vmhost.InspectNesting(boot, view.Instance, nestedHostFacts)
	view.NestedPreference = status.Preference
	view.NestedConfigured = status.Configured
	view.nestedConfigNote = status.ConfigurationNote
	view.NestedHostEligibility = status.HostEligibility
	view.NestedReason = status.Reason
}
