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

var preparePiRecipeFn = observe.PreparePiRecipe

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
	if err := preparePiRecipeFn(dir, uid, gid); errors.Is(err, observe.ErrRootUnverified) {
		return "", fmt.Errorf("box %s binds an unverified agent observation root: %w", cfg.Name, err)
	} else if err != nil {
		return "", nil
	}
	return observe.PiRecipeBinding(token), nil
}

// A managed exact resume needs the extension. Pi refuses an unknown flag
// before accepting a turn, so requiring its flag also detects a load failure.
const piRecipeLaunchShell = `extension=$1
program=$2
shift 2
if [ -n "$YOLOCTL_PI_RESUME_ID" ]; then
    if [ ! -r "$extension" ]; then
        printf 'Pi resume validator is missing or unreadable: --%s\n' "$YOLOCTL_PI_RESUME_FLAG" >&2
        exit 1
    fi
    exec "$program" --extension "$extension" "--$YOLOCTL_PI_RESUME_FLAG" "$@"
fi
if [ -r "$extension" ]; then
    exec "$program" --extension "$extension" "$@"
fi
exec "$program" "$@"`

func piRecipeArgv(argv []string, binding, resumeID, flag string) []string {
	return slices.Concat([]string{
		"env", observe.PiRecipeBindingEnv + "=" + binding, "YOLOCTL_PI_RESUME_ID=" + resumeID,
		"YOLOCTL_PI_RESUME_FLAG=" + flag,
		"sh", "-c", piRecipeLaunchShell, "yoloctl-pi", features.PiRecipeExtension,
	}, argv)
}

func piRecipeView(box boxstate.Box) *observe.PiRecipeEvidence {
	if !hasPiHolderEvidence(box) {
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

func hasPiHolderEvidence(box boxstate.Box) bool {
	if !runningPiHolder(box, box.Config) {
		return false
	}
	_, holder := provenLaunch(box)
	return holder != "" || untrackedRecipeSelector(box) != "" || untrackedPiConversation(box.Conversation)
}

// piFailureView returns the current holder's failure and whether its snapshot
// was read. A verified snapshot can show that the failure cleared.
func piFailureView(box boxstate.Box) (*agentsession.StateView, bool) {
	if !hasPiHolderEvidence(box) {
		return nil, false
	}
	evidence := readPiHolderEvidence(box)
	if evidence == nil {
		return nil, false
	}
	if evidence.Failure == nil {
		return nil, true
	}
	state := &agentsession.StateView{
		Kind: observe.StateFailed, Source: agentsession.SourceHook,
		At: evidence.Failure.At, ReadAt: time.Now(),
	}
	if profile, err := agentprofile.Lookup(box.Config.Agent); err == nil {
		state.Category = profile.HolderFailure.Category(agentprofile.PiHolderFailureSource, evidence.Failure.Code, "")
	}
	return state, true
}
