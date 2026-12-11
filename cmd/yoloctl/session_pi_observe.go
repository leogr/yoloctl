package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/agentsession/observe"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/features"
	"github.com/leogr/yoloctl/internal/layout"
)

func preparePiRecipeBinding(ctx context.Context, c *container.Client, cfg *agentbox.Config, token string) (string, error) {
	bound, err := observationBoundFn(ctx, c, cfg)
	if errors.Is(err, agentbox.ErrObservationBind) {
		return "", fmt.Errorf("box %s: %w", cfg.Name, err)
	}
	if err != nil || !bound {
		return "", nil
	}
	dir, err := layout.AgentObserveDir(cfg.Name)
	if err != nil {
		return "", err
	}
	uid, gid, ok := observationOwnerFn()
	if !ok {
		return "", nil
	}
	if err := observe.PreparePiRecipe(dir, uid, gid); errors.Is(err, observe.ErrRootUnverified) {
		return "", fmt.Errorf("box %s binds an unverified agent observation root: %w", cfg.Name, err)
	} else if err != nil {
		return "", nil
	}
	return observe.PiRecipeBinding(token), nil
}

// Older images still start their normal Pi command. The wrapper adds the
// image-owned extension only when the managed box has it and an evidence leaf.
const piRecipeLaunchShell = `extension=$1
program=$2
shift 2
if [ -r "$extension" ]; then
    exec "$program" --extension "$extension" "$@"
fi
exec "$program" "$@"`

func piRecipeArgv(argv []string, binding string) []string {
	return slices.Concat([]string{
		"env", observe.PiRecipeBindingEnv + "=" + binding,
		"sh", "-c", piRecipeLaunchShell, "yoloctl-pi", features.PiRecipeExtension,
	}, argv)
}

func piRecipeView(box boxstate.Box) *observe.PiRecipeEvidence {
	if existingPiRecipeLaunch(box, box.Config).Holder == "" {
		return nil
	}
	evidence := readPiHolderEvidence(box)
	if evidence != nil {
		evidence.Failure = nil
	}
	return evidence
}

var readPiRecipeFn = observe.ReadPiRecipe

func readPiHolderEvidence(box boxstate.Box) *observe.PiRecipeEvidence {
	dir, err := layout.AgentObserveDir(box.Name)
	uid, _, ok := observationOwnerFn()
	if err != nil || !ok {
		return nil
	}
	evidence, err := readPiRecipeFn(dir, box.Session.LaunchToken, uid)
	if err != nil {
		return nil
	}
	return &evidence
}

// piFailureView projects the current untracked holder's verified evidence into
// the same state and label vocabulary as the tracked agent reporters.
func piFailureView(box boxstate.Box) *agentsession.StateView {
	if !runningPiHolder(box, box.Config) {
		return nil
	}
	evidence := readPiHolderEvidence(box)
	if evidence == nil || evidence.Failure == nil {
		return nil
	}
	state := &agentsession.StateView{
		Kind: observe.StateFailed, Source: agentsession.SourceHook,
		At: evidence.Failure.At, ReadAt: time.Now(),
	}
	if profile, err := agentprofile.Lookup(box.Config.Agent); err == nil {
		state.Category = profile.HolderFailure.Category(agentprofile.PiHolderFailureSource, evidence.Failure.Code, "")
	}
	return state
}
