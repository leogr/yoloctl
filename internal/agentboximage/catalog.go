// Package agentboximage describes the images boxes run. The yoloctl-managed base
// is built locally from a Dockerfile context embedded in the binary; feature
// composition derives each box's runtime image from that base. The package
// renders recipes. The space's controller builds and retains their images, so
// a fresh space needs no prebuilt one.
package agentboximage

import (
	"github.com/leogr/yoloctl/internal/imagename"
	"github.com/leogr/yoloctl/internal/ocifeature"
)

// RefAgentbox is the one yoloctl-managed catalog image: the plain base every
// box composes its features onto. Other packages that need "the default agentbox
// image" reference this constant rather than re-declaring the string, keeping
// the catalog lookup and the default-image flag default in agreement.
const RefAgentbox = imagename.Base

// agentboxContext is the embedded Docker build context for RefAgentbox.
const agentboxContext = "containers/agentbox"

// The base and prepared composition stage declare this ARG before any RUN.
// Child stages inherit it. Its value is deliberately outside the composed tag
// hash: refresh replaces the same tag, while ordinary builds remain cacheable.
const imageRefreshArg = "YOLOCTL_IMAGE_REFRESH"

// Options selects how an image recipe is rendered.
type Options struct {
	FeaturePlan ocifeature.Plan

	// Force reruns image installers, preserving their download-cache mounts
	// where the recipe supports it. Used by image refresh and box rebuild.
	Force bool
}
