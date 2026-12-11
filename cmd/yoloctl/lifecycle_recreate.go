package main

import (
	"context"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
)

func reportBoxReplacement(ctx context.Context, cfg *agentbox.Config, before *container.Details, inspect func(context.Context, string) (*container.Details, error)) {
	if before == nil || inspect == nil {
		return
	}
	recreated, hasReplacement := lifecycleFact(ctx, cfg, controller.BoxRecreated)
	started, hasStart := lifecycleFact(ctx, cfg, controller.BoxStarted)
	if !hasReplacement && !hasStart {
		return
	}
	expected, ok := container.ExpectedRunsFrom(ctx).Started(cfg.Name)
	if !ok {
		return
	}
	after, err := inspect(ctx, cfg.Name)
	if err != nil {
		return
	}
	run, state := replacementObservation(cfg, before, after, expected)
	if state == "" {
		return
	}
	if hasReplacement {
		recreated.Run, recreated.PreviousRun, recreated.State = run, container.RunOf(before), state
		publishLifecycle(ctx, recreated)
	}
	if hasStart && state == "running" {
		started.Run, started.State = run, state
		publishLifecycle(ctx, started)
	}
}

// A changed container ID and the operation's own new run distinguish an
// observed replacement from initial creation, rollback or name reuse.
func replacementObservation(cfg *agentbox.Config, before, after *container.Details, expected container.Run) (container.Run, string) {
	belongs := func(d *container.Details) bool {
		return d != nil && !d.AmbiguousTaskStateObserved && container.ValidateContainerID(d.ID) == nil &&
			d.Name == cfg.Name && d.Labels[agentbox.LabelAgentbox] == cfg.Name && d.Labels[agentbox.LabelSpace] == cfg.Space
	}
	run := container.RunOf(after)
	if !belongs(before) || !belongs(after) || before.ID == after.ID || !container.SameRun(expected, run) {
		return container.Run{}, ""
	}
	if after.Running && after.Status == "running" {
		return run, "running"
	}
	if !after.Running && after.InactiveTaskFieldsObserved {
		return run, "stopped"
	}
	return container.Run{}, ""
}
