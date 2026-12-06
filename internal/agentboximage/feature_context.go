package agentboximage

import (
	"context"
	"fmt"
	"slices"

	"github.com/leogr/yoloctl/internal/browserbridge"
	"github.com/leogr/yoloctl/internal/nativerelease"
	"github.com/leogr/yoloctl/internal/ocifeature"
)

// FeatureBuildFiles assembles the context for manual and composed recipes.
func FeatureBuildFiles(ctx context.Context, featureNames []string, plan ocifeature.Plan) (map[string][]byte, error) {
	files, err := plan.BuildFiles(ctx)
	if err != nil || !slices.Contains(featureNames, "agy") {
		return files, err
	}
	installer, err := browserbridge.NativeReleaseInstaller()
	if err != nil {
		return nil, fmt.Errorf("prepare native release installer context: %w", err)
	}
	files[nativerelease.InstallerContextFile] = installer
	return files, nil
}
