package agentbox

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/leogr/yoloctl/internal/agentboximage"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/openshell"
	"github.com/leogr/yoloctl/internal/openshellrelease"
	"github.com/leogr/yoloctl/internal/spaceenv"
)

type nativeCreationRelease struct {
	release openshell.QualifiedRelease
	rego    []byte
}

// ForNativeCreation binds the declaration's built-in selection to one
// allocation. A privileged allocation goes through its own launcher.
func (a LiveApplier) ForNativeCreation(cfg *Config) (LiveApplier, error) {
	family, err := cfg.DeclaredHelperFamily()
	if err != nil {
		return LiveApplier{}, err
	}
	if family == "" {
		a.nativeCreation = nil
		return a, nil
	}
	release, rego, err := openshellrelease.LoadForFamily(family)
	if err != nil {
		return LiveApplier{}, err
	}
	return a.WithNativeCreationRelease(release, rego), nil
}

// WithNativeCreationRelease binds the controller's independently reviewed
// release selection. It is not a declaration/config switch or admission: the
// actual Linux adapters still require current native storage and effect gates.
// An invalid selection fails closed; it never falls back to legacy creation.
// Existing containers keep their inspected, recorded generation's lifecycle.
func (a LiveApplier) WithNativeCreationRelease(release openshell.QualifiedRelease, rego []byte) LiveApplier {
	a.nativeCreation = &nativeCreationRelease{release: release, rego: bytes.Clone(rego)}
	return a
}

// PreflightRecreate qualifies the exact replacement before a managed caller
// ends its holder or withdraws forwards. The immutable image is retained by
// the enclosing controller image-preparation pin across this check and Create.
// No container, endpoint, incarnation or per-box generation is created here.
func (a LiveApplier) PreflightRecreate(ctx context.Context, c *Config, policy []byte) error {
	if err := ValidateCacheDeclaration(c); err != nil {
		return err
	}
	if c == nil {
		return errors.New("replacement qualification requires its declaration")
	}
	if _, err := prepareBrowserMount(ctx, c); err != nil {
		return err
	}
	if err := validateReplacementProjectionMounts(c); err != nil {
		return err
	}
	if err := preflightReplacementCache(ctx, c); err != nil {
		return err
	}
	if len(c.Ports) > 0 {
		if err := a.preflightDeclaredForwards(ctx, c, true); err != nil {
			return err
		}
		if !c.Privileged && a.nativeCreation != nil {
			if err := preflightReplacementForwardCLI(ctx); err != nil {
				return err
			}
		}
	}
	ctx = agentboximage.WithImagePreview(ctx)
	if c.Privileged || a.nativeCreation == nil {
		if !spaceenv.Native() || !c.RequiresCodexRequirements() {
			return nil
		}
		image, err := preparedImageForAllocation(ctx, c)
		if err != nil {
			return err
		}
		return PreviewCodexReplacement(c, image)
	}
	image, err := a.preflightNativeCreate(ctx, c, policy)
	if err != nil {
		return err
	}
	return PreviewCodexReplacement(c, image)
}

// Check the projected skill and observation mounts using the same options
// as creation, without preparing the per-box directories.
func validateReplacementProjectionMounts(c *Config) error {
	mounts, err := buildMounts(c)
	if err != nil {
		return err
	}
	enabled, err := OperatorEnabled(c)
	if err != nil {
		return err
	}
	opts := container.RunOptions{Mounts: mounts}
	if err := addBoxSkillMounts(c, enabled, &opts); err != nil {
		return err
	}
	if c.HasAgent() {
		return validateObservationMountTargets(opts.Mounts)
	}
	return nil
}

// PreflightNativeCreate is also used before ordinary common preparation
// (account directories, declaration normalization and workdir preparation).
// Production callers must bind the compiled release before selecting this
// route. The returned image is the retained OCI target, never a mutable tag.
func (a LiveApplier) PreflightNativeCreate(ctx context.Context, c *Config, policy []byte) (string, error) {
	image, err := a.preflightNativeCreate(ctx, c, policy)
	return image.Reference, err
}

func (a LiveApplier) preflightNativeCreate(ctx context.Context, c *Config, policy []byte) (agentboximage.RuntimeImage, error) {
	if err := ValidateCacheDeclaration(c); err != nil {
		return agentboximage.RuntimeImage{}, err
	}
	if err := ValidateBrowserDeclaration(c); err != nil {
		return agentboximage.RuntimeImage{}, err
	}
	if c == nil || c.Privileged || a.nativeCreation == nil || a.Client == nil {
		return agentboximage.RuntimeImage{}, errors.New("native creation qualification requires an ordinary box and selected release")
	}
	if err := ctx.Err(); err != nil {
		return agentboximage.RuntimeImage{}, err
	}
	if c.WorkdirSource() == "" {
		return agentboximage.RuntimeImage{}, errors.New("native creation requires its actual workdir")
	}
	if err := a.nativeCreationPrerequisite(ctx); err != nil {
		return agentboximage.RuntimeImage{}, err
	}
	image, err := preparedImageForAllocation(ctx, c)
	if err != nil {
		return agentboximage.RuntimeImage{}, err
	}
	if err := a.preflightQualifiedNativeCreation(ctx, c, image.Reference, policy); err != nil {
		return agentboximage.RuntimeImage{}, err
	}
	return image, nil
}

func preparedImageForAllocation(ctx context.Context, c *Config) (agentboximage.RuntimeImage, error) {
	candidates, err := RuntimeFeatures(c)
	if err != nil {
		return agentboximage.RuntimeImage{}, err
	}
	plan, err := c.FeaturePlan()
	if err != nil {
		return agentboximage.RuntimeImage{}, err
	}
	image, err := agentboximage.RequirePreparedRuntimeImage(ctx, c.Image, candidates, agentboximage.Options{FeaturePlan: plan})
	if err != nil {
		return agentboximage.RuntimeImage{}, fmt.Errorf("ensure runtime image for %s: %w", c.Name, err)
	}
	return image, nil
}

func nativeCreationImage(image string) error {
	digest := strings.TrimPrefix(image, "sha256:")
	_, err := hex.DecodeString(digest)
	if !strings.HasPrefix(image, "sha256:") || len(digest) != 64 || strings.ToLower(digest) != digest || err != nil {
		return errors.New("native creation requires the retained prepared OCI target digest")
	}
	return nil
}
