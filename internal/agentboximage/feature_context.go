package agentboximage

import (
	"context"
	"fmt"
	"maps"

	"github.com/leogr/yoloctl/internal/browserbridge"
	"github.com/leogr/yoloctl/internal/nativerelease"
	"github.com/leogr/yoloctl/internal/ocifeature"
)

// FeatureBuildFiles assembles the OCI feature context of a manual or composed
// recipe. When the Dockerfile names the native release installer's context
// file, whatever the feature that wrote it is called, it also returns the
// selected installer's digest. The bytes are not among the files: the root
// controller adds them from its own verified program set
// (imagejob.Recipe.NativeReleaseInstaller), and a context tar built here adds
// them with WithNativeReleaseInstaller. Only a Linux build packages the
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

// WithNativeReleaseInstaller adds the named installer to a context this
// process sends as a tar, outside the controller's recipe.
func WithNativeReleaseInstaller(files map[string][]byte, digest string) (map[string][]byte, error) {
	if digest == "" {
		return files, nil
	}
	installer, err := browserbridge.NativeReleaseInstallerFor(digest)
	if err != nil {
		return nil, fmt.Errorf("prepare native release installer context: %w", err)
	}
	out := maps.Clone(files)
	if out == nil {
		out = map[string][]byte{}
	}
	out[nativerelease.InstallerContextFile] = installer
	return out, nil
}
