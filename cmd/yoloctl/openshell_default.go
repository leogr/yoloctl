package main

import (
	"context"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/spaceenv"
)

// Only an actual new allocation/replacement selects the declared family. Existing
// containers continue through their inspected recorded-generation start path.
func defaultCreationContext(ctx context.Context, cfg *agentbox.Config) context.Context {
	if cfg != nil && spaceenv.Native() && (!cfg.Privileged || cfg.RequiresCodexRequirements()) {
		return withNativeCreationImagePreparation(ctx)
	}
	return ctx
}

func qualifyDefaultNativeCreation(ctx context.Context, client *container.Client, cfg *agentbox.Config) (bool, error) {
	if cfg.Privileged || !spaceenv.Native() {
		return false, nil
	}
	if err := checkDefaultNativeCreation(cfg); err != nil {
		return true, err
	}
	base := agentbox.LiveApplier{Client: client, VerifyStorage: controller.VerifyRuntimeStorage}
	a, err := base.ForNativeCreation(cfg)
	if err != nil {
		return true, err
	}
	policy, err := agentbox.ComposePolicy(cfg)
	if err != nil {
		return true, err
	}
	_, err = a.PreflightNativeCreate(ctx, cfg, policy)
	return true, err
}

// checkDefaultNativeCreation validates the operator grant of a native box.
// Operator-enabled boxes are created with a native registration served by the
// controller (leogr's relaxed decision), so the grant no longer refuses.
func checkDefaultNativeCreation(cfg *agentbox.Config) error {
	if cfg.Privileged || !spaceenv.Native() {
		return nil
	}
	_, err := agentbox.OperatorEnabled(cfg)
	return err
}

func checkAgentboxRuntimePreparation(ctx context.Context, c *container.Client, cfg *agentbox.Config, persisted bool) (runtimePreparation, error) {
	if err := agentbox.ValidateCacheDeclaration(cfg); err != nil {
		return runtimePreparation{}, err
	}
	if err := warmBoxBeforeEffects(ctx, c, cfg, persisted); err != nil {
		return runtimePreparation{}, err
	}
	return validateAgentboxRuntime(ctx, c, cfg, persisted)
}

// Normalize the declaration and retain the image before inspecting the box.
// The resulting strategy determines whether common preparation needs a new
// helper. Restart verifies its recorded generation through the managed applier.
func prepareReconcileRuntime(ctx context.Context, c *container.Client, cfg *agentbox.Config, verifyExistingStorage func(context.Context) error) (func(bool) error, error) {
	ctx = defaultCreationContext(ctx, cfg)
	prep, err := checkAgentboxRuntimePreparation(ctx, c, cfg, true)
	if err != nil {
		return nil, err
	}
	return func(allocating bool) error {
		return finishAgentboxRuntimePreparation(ctx, c, cfg, prep, func(check context.Context, declared *agentbox.Config) (bool, error) {
			if allocating {
				return qualifyDefaultNativeCreation(check, c, declared)
			}
			if declared.Privileged || !spaceenv.Native() {
				return false, nil
			}
			return true, verifyExistingStorage(check)
		})
	}, nil
}
