package main

import (
	"context"
	"maps"
	"slices"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/trigger"
)

func lifecycleFact(ctx context.Context, cfg *agentbox.Config, event controller.LifecycleEvent) (controller.LifecycleFact, bool) {
	return lifecycleFactForListener(ctx, cfg, event, nil)
}

func lifecycleFactForListener(ctx context.Context, cfg *agentbox.Config, event controller.LifecycleEvent, listener *controller.ListenerStart) (controller.LifecycleFact, bool) {
	capture := controller.LifecycleCaptureFrom(ctx)
	if cfg.ID == "" || capture.DiskID == "" || capture.Record == nil {
		return controller.LifecycleFact{}, false
	}
	entries := lifecycleEntriesFor(cfg.Triggers, event)
	if len(entries) == 0 && listener == nil {
		return controller.LifecycleFact{}, false
	}
	return controller.LifecycleFact{
		Event: event, DiskID: capture.DiskID, Space: cfg.Space, DeclarationID: cfg.ID, Entries: entries, Listener: listener,
		Box: cfg.Name, Agent: cfg.Agent, Account: cfg.Account, Workdir: cfg.Workdir.ContainerPath(),
	}, true
}

func publishLifecycle(ctx context.Context, fact controller.LifecycleFact) {
	if record := controller.LifecycleCaptureFrom(ctx).Record; record != nil {
		if err := record(ctx, fact); err != nil {
			cliWarn(logging.Box, "could not report %s for %s: %v", fact.Event, fact.Box, err)
		}
	}
}

// Copy the saved grant before it leaves the producer's effect context.
func lifecycleEntriesFor(saved trigger.List, event trigger.Event) trigger.List {
	var entries trigger.List
	for _, entry := range saved {
		if entry.On != event {
			continue
		}
		entry.When = maps.Clone(entry.When)
		entry.Run.Command = slices.Clone(entry.Run.Command)
		entry.Run.Inputs = maps.Clone(entry.Run.Inputs)
		for name, input := range entry.Run.Inputs {
			if input.Literal != nil {
				literal := *input.Literal
				input.Literal = &literal
				entry.Run.Inputs[name] = input
			}
		}
		entries = append(entries, entry)
	}
	return entries
}

// bufferLifecycle keeps a tentative start's evidence until its result policy
// has confirmed that the operation did not roll it back.
func bufferLifecycle(ctx context.Context) (context.Context, func()) {
	capture := controller.LifecycleCaptureFrom(ctx)
	if capture.Record == nil {
		return ctx, func() {}
	}
	var facts []controller.LifecycleFact
	capture.Record = func(_ context.Context, fact controller.LifecycleFact) error {
		facts = append(facts, fact)
		return nil
	}
	return controller.WithLifecycleRecorder(ctx, capture), func() {
		for _, fact := range facts {
			publishLifecycle(ctx, fact)
		}
		facts = nil
	}
}

func reportBoxStarted(ctx context.Context, cfg *agentbox.Config, inspect func(context.Context, string) (*container.Details, error)) {
	fact, ok := lifecycleFact(ctx, cfg, controller.BoxStarted)
	if !ok || inspect == nil {
		return
	}
	expected, ok := container.ExpectedRunsFrom(ctx).Started(cfg.Name)
	if !ok {
		return
	}
	details, err := inspect(ctx, cfg.Name)
	if err != nil || details == nil || !details.Running || details.AmbiguousTaskStateObserved || details.Name != cfg.Name ||
		!container.SameRun(expected, container.RunOf(details)) {
		return
	}
	fact.State, fact.Run = "running", container.RunOf(details)
	publishLifecycle(ctx, fact)
}

// stoppedRunEvidence binds an explicit stop request to the exact running
// target and a separate terminal read. The engine can acknowledge a stop
// request after that task has already exited.
func stoppedRunEvidence(before, after boxTarget, requested bool) container.Run {
	if !requested || !before.Running || before.RunUncertain {
		return container.Run{}
	}
	if before.Run.ID == "" || before.Run.StartedAt == "" || before.Run.PID < 2 {
		return container.Run{}
	}
	if provenStoppedRun(before.Run, after) {
		return before.Run
	}
	return container.Run{}
}

func provenStoppedRun(expected container.Run, after boxTarget) bool {
	return !after.Running && !after.RunUncertain &&
		(after.Absent || after.RunStopped && container.SameRun(expected, after.Run))
}

func explicitStopLifecycle(ctx context.Context, space, name string) (controller.LifecycleFact, bool) {
	if controller.LifecycleCaptureFrom(ctx).Record == nil {
		return controller.LifecycleFact{}, false
	}
	// The busy entry must never acquire a declaration or space lock. Load
	// reads one atomically published declaration and verifies its native leaf.
	cfg, err := agentbox.Load(space, name)
	if err != nil {
		return controller.LifecycleFact{}, false
	}
	return lifecycleFact(ctx, cfg, controller.BoxStopped)
}

func reportSessionStarted(ctx context.Context, c *container.Client, cfg *agentbox.Config, token, holder string, generation uint64, mode, reporter string, listener *controller.ListenerStart) {
	if holder == "" {
		return
	}
	teamOutcome(ctx).listenerStarted(listener)
	started, start := lifecycleFactForListener(ctx, cfg, controller.SessionStarted, listener)
	foreground, report := lifecycleFact(ctx, cfg, controller.AgentSessionStarted)
	report = report && reportsForegroundStart(reporter)
	if !start && !report {
		return
	}
	details, err := c.CheckExpectedRun(ctx, cfg.Name, "reporting the new session")
	if err != nil || details == nil || details.AmbiguousTaskStateObserved {
		return
	}
	teamOutcome(ctx).session(nil)
	publish := func(fact controller.LifecycleFact) {
		fact.Run = container.RunOf(details)
		fact.Holder, fact.LaunchToken, fact.Generation, fact.Mode = holder, token, generation, mode
		publishLifecycle(ctx, fact)
	}
	if start {
		publish(started)
	}
	if report {
		publish(foreground)
	}
}

func sessionListenerStart(ctx context.Context, cfg *agentbox.Config, details *container.Details, newSession bool, resumeID string) *controller.ListenerStart {
	adapter := agentprofile.BuiltinRecipeAdapter(agentprofile.AdapterOf(cfg.Agent))
	if adapter == agentprofile.RecipeUnsupported {
		return nil
	}
	room, member := listenerIdentityFn(cfg)
	enrollment := controller.ListenerEnrollment{RoomID: room, MemberID: member, Wake: chatWakeForRole(cfg.Role)}
	owner, _ := ctx.Value(newSessionListenerOwnerKey{}).(string)
	if owner == cfg.Name && adapter != agentprofile.RecipeHolderExtension {
		if !enrollment.Valid() {
			enrollment = controller.ListenerEnrollment{}
		}
		return &controller.ListenerStart{Starter: controller.ListenerNewSession, Enrollment: enrollment}
	}
	if !enrollment.Valid() {
		return nil
	}
	starter := controller.ListenerRecipe
	if codexTrackedResume(cfg, newSession, resumeID) && agentbox.ClassifyRuntime(details).Mode == agentbox.RuntimeModeConfined {
		if cfg.Env["YOLOCTL_CODEX_AIRC_AUTOSTART"].Literal == "0" {
			return nil
		}
		// The native path owns this start even when listener setup reported
		// a specific failure or the holder has yet to register its subscriber.
		starter = controller.ListenerCodex
	}
	return &controller.ListenerStart{Starter: starter, Enrollment: enrollment}
}
