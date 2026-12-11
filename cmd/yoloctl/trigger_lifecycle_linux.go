package main

import (
	"context"

	"github.com/leogr/yoloctl/internal/controller"
)

func startControllerTriggers(ctx context.Context, server *controller.Server) func() {
	scheduler := controller.NewLifecycleScheduler(ctx, func(ctx context.Context, fact controller.LifecycleFact) {
		dispatchTriggerObservation(ctx, server, triggerObservationForLifecycle(server.Hello.Generation, fact))
	}, observeLifecycleStart)
	server.Lifecycle = scheduler
	return scheduler.Close
}

func triggerObservationForLifecycle(generation string, fact controller.LifecycleFact) triggerObservation {
	return triggerObservation{
		proof: controller.TriggerProof{
			DiskID: fact.DiskID, Space: fact.Space, Generation: generation,
			Source: fact.Box, Declaration: fact.DeclarationID, Event: fact.Event, Run: fact.Run,
			Holder: fact.Holder, LaunchToken: fact.LaunchToken, State: fact.State,
		},
		entries: fact.Entries, origin: fact.Origin,
		agent: fact.Agent, account: fact.Account, workdir: fact.Workdir,
		sessionGeneration: fact.Generation, sessionMode: fact.Mode,
		hookSource: fact.HookSource, hookSession: fact.HookSessionID,
	}
}
