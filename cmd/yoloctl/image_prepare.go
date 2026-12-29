package main

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentboximage"
	"github.com/leogr/yoloctl/internal/controller"
)

func renderImagePreparation(space, box string) (agentboximage.ComposedPreparation, error) {
	if box == "" {
		return agentboximage.RenderComposed(agentboximage.RefAgentbox, nil, agentboximage.Options{})
	}
	cfg, err := agentbox.Load(space, box)
	if missingBoxLeaf(space, box, err) {
		return agentboximage.ComposedPreparation{}, asUserError(fmt.Errorf("box %q has no declaration in space %q. Choose a declared box from `yoloctl box list --space %s`", box, space, space))
	}
	if err != nil {
		return agentboximage.ComposedPreparation{}, fmt.Errorf("load box manifest: %w", err)
	}
	if err := cfg.Validate(); err != nil {
		return agentboximage.ComposedPreparation{}, err
	}
	if err := cfg.ValidateImage(); err != nil {
		return agentboximage.ComposedPreparation{}, err
	}
	candidates, err := agentbox.RuntimeFeatures(cfg)
	if err != nil {
		return agentboximage.ComposedPreparation{}, err
	}
	plan, err := cfg.FeaturePlan()
	if err != nil {
		return agentboximage.ComposedPreparation{}, err
	}
	return agentboximage.RenderComposed(cfg.Image, candidates, agentboximage.Options{FeaturePlan: plan})
}

func runImagePrepare(ctx context.Context, space, box string) error {
	state, _ := ctx.Value(warmKey{}).(*imageWarmState)
	gate, _ := ctx.Value(warmGateKey{}).(func() error)
	if state == nil || gate == nil {
		return errors.New("image prepare requires the running space controller")
	}
	inputs, err := renderImagePreparation(space, box)
	if err != nil {
		return err
	}
	ref := inputs.Rendered.DesiredRef
	if err := controller.ValidatePublicImageReference(ref); err != nil {
		return err
	}
	if _, err := state.call(ctx, controller.ImageRequest{Action: "check-desired", Reference: ref}); err != nil {
		return err
	}
	state.box, state.changeImage = box, changeImageCommand(space, box)
	prepared := inputs.Rendered
	if reflect.DeepEqual(state.imagePrepare, &inputs) {
		if entry, ok := state.entries[ref]; ok {
			prepared = entry.context
		}
	} else {
		// A base from the previous preparation must not be published with
		// a different recipe. The controller still owns and releases its pins.
		clear(state.entries)
		state.imagePrepare = nil
	}
	if err := requireWarmImage(withNativeCreationImagePreparation(ctx), nil, prepared); err != nil {
		var needed *imageWarmNeeded
		if errors.As(err, &needed) {
			needed.composed = &inputs
		}
		return err
	}
	if err := gate(); err != nil {
		return err
	}
	return state.publishPrepared(ctx, prepared, state.entries[ref])
}
