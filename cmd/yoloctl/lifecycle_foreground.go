package main

import (
	"context"
	"time"

	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/agentsession/observe"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
)

// observeLifecycleStart runs in the controller, after releasing the origin.
// Its cursor belongs to this observer and never changes the conversation fold.
func observeLifecycleStart(ctx context.Context, launch controller.LifecycleFact) (controller.LifecycleFact, bool) {
	dir, err := layout.AgentObserveDir(launch.Box)
	uid, _, owned := observationOwnerFn()
	if err != nil || !owned {
		return controller.LifecycleFact{}, false
	}
	client := container.New(launch.Space)
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	return awaitForegroundLifecycleStart(ctx, launch,
		func(ctx context.Context) (bool, error) {
			return lifecycleLaunchCurrent(ctx, client, launch)
		},
		func(ctx context.Context, cursor observe.Cursor) (observe.Result, error) {
			return readObservationFn(ctx, dir, launch.Generation, cursor, uid, sessionNow())
		}, tick.C)
}

func lifecycleLaunchCurrent(ctx context.Context, c *container.Client, fact controller.LifecycleFact) (bool, error) {
	rec, present, err := agentsession.Load(fact.Space, fact.Box)
	if err != nil {
		return false, err
	}
	if !present || rec.BoxID != fact.DeclarationID || rec.Launch == nil || rec.Launch.Generation != fact.Generation ||
		!rec.Observable(fact.Generation) || rec.Launch.State != agentsession.StateLaunched || rec.Launch.Token != fact.LaunchToken || rec.Launch.Holder != fact.Holder {
		return false, nil
	}
	marker, present, err := probeVMMarkerFn(ctx, c, fact.Box)
	if err != nil || !present || marker.LaunchToken != fact.LaunchToken || marker.Identity() != fact.Holder {
		return false, err
	}
	active, err := holderUnitStateFn(ctx, c, fact.Box)
	if err != nil || !active {
		return false, err
	}
	details, err := c.Inspect(ctx, fact.Box)
	if err != nil {
		if isContainerGone(err) {
			return false, nil
		}
		return false, err
	}
	return details != nil && details.Running && details.Status == "running" && !details.AmbiguousTaskStateObserved && container.SameRun(fact.Run, container.RunOf(details)), nil
}

func awaitForegroundLifecycleStart(
	ctx context.Context,
	launch controller.LifecycleFact,
	current func(context.Context) (bool, error),
	read func(context.Context, observe.Cursor) (observe.Result, error),
	ticks <-chan time.Time,
) (controller.LifecycleFact, bool) {
	cursor := observe.Cursor{Generation: launch.Generation}
	for ctx.Err() == nil {
		active, err := current(ctx)
		if err == nil {
			if !active {
				break
			}
			observations, err := read(ctx, cursor)
			if err == nil {
				report, matched := foregroundStartReport(launch.Generation, observations.Observations)
				if matched {
					active, err = current(ctx)
					if err == nil && active && ctx.Err() == nil {
						launch.Event = controller.AgentSessionStarted
						launch.HookSource, launch.HookSessionID = report.Source, report.SessionID
						return launch, true
					}
					if err == nil && !active {
						break
					}
				} else {
					cursor = observations.Cursor
				}
			}
		}
		select {
		case <-ctx.Done():
		case <-ticks:
		}
	}
	return controller.LifecycleFact{}, false
}

func foregroundStartReport(generation uint64, reports []observe.Observation) (observe.Observation, bool) {
	for _, report := range reports {
		if report.Generation == generation && report.Event == "SessionStart" && !report.Subagent &&
			(report.Source == "startup" || report.Source == "resume") && report.SessionID != "" {
			return report, true
		}
	}
	return observe.Observation{}, false
}

// These shipped reporter features emit the typed startup and resume hook.
func reportsForegroundStart(reporter string) bool {
	return reporter == "yolo.agent.observe" || reporter == "yolo.agent.observe-codex"
}
