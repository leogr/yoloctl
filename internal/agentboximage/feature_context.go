package agentboximage

import (
	"context"
	"fmt"

	"github.com/leogr/yoloctl/internal/browserbridge"
	"github.com/leogr/yoloctl/internal/nativerelease"
	"github.com/leogr/yoloctl/internal/ocifeature"
)

// FeatureBuildFiles assembles the OCI feature context of a manual or composed
// recipe. When the Dockerfile names the native release installer's context
// file, whatever the feature that wrote it is called, it also returns the
// selected installer's digest. The bytes are not among the files: the root
// controller adds them from its own verified program set
// (imagejob.Recipe.NativeReleaseInstaller). Only a Linux build packages the
// program set, so only the space's own yoloctl can prepare such a recipe.
func FeatureBuildFiles(ctx context.Context, dockerfile string, plan ocifeature.Plan) (map[string][]byte, string, error) {
	files, err := plan.BuildFiles(ctx)
	if err != nil || !nativerelease.NeedsInstaller(dockerfile) {
		return files, "", err
	}
	if _, err := browserbridge.NativeReleaseInstaller(); err != nil {
		return nil, "", fmt.Errorf("prepare native release installer context: %w", err)
	}
	return files, browserbridge.NativeReleaseInstallerDigest(), nil
}
