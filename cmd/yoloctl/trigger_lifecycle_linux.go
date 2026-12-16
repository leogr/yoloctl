package main

import (
	"context"
	"slices"

	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/trigger"
)

func startControllerTriggers(ctx context.Context, server *controller.Server) func() {
	scheduler := controller.NewLifecycleScheduler(ctx, func(ctx context.Context, fact controller.LifecycleFact) {
		dispatchTriggerObservation(ctx, server, triggerObservationForLifecycle(server.Hello.Generation, fact))
	}, observeLifecycleStart)
	server.Lifecycle = scheduler
	return scheduler.Close
}

func triggerObservationForLifecycle(generation string, fact controller.LifecycleFact) triggerObservation {
	entries := fact.Entries
	if fact.Arming != nil && fact.Arming.Starter == controller.ListenerNewSession &&
		(fact.Event == controller.SessionStarted || fact.Event == controller.AgentSessionStarted) {
		// The replacement owns the composer across both session events.
		entries = slices.DeleteFunc(slices.Clone(entries), func(entry trigger.Entry) bool {
			return sourceListenerAction(fact.Box, entry.Run, nil, true)
		})
	}
	return triggerObservation{
		proof: controller.TriggerProof{
			DiskID: fact.DiskID, Space: fact.Space, Generation: generation,
			Source: fact.Box, Declaration: fact.DeclarationID, Event: fact.Event, Run: fact.Run,
			Holder: fact.Holder, LaunchToken: fact.LaunchToken, State: fact.State,
		},
		entries: entries, origin: fact.Origin, arming: fact.Arming,
		agent: fact.Agent, account: fact.Account, workdir: fact.Workdir,
		sessionGeneration: fact.Generation, sessionMode: fact.Mode,
		hookSource: fact.HookSource, hookSession: fact.HookSessionID,
	}
}
