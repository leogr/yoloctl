package main

import (
	"context"

	"github.com/leogr/yoloctl/internal/controller"
)

func startControllerTriggers(ctx context.Context, server *controller.Server) func() {
	scheduler := controller.NewLifecycleScheduler(ctx, func(ctx context.Context, fact controller.LifecycleFact) {
		proof := controller.TriggerProof{
			DiskID: fact.DiskID, Space: fact.Space, Generation: server.Hello.Generation,
			Source: fact.Box, Declaration: fact.DeclarationID, Event: fact.Event, Run: fact.Run,
			Holder: fact.Holder, LaunchToken: fact.LaunchToken, State: fact.State,
		}
		dispatchTriggerObservation(ctx, server, triggerObservation{
			proof: proof, entries: fact.Entries, origin: fact.Origin,
			agent: fact.Agent, account: fact.Account, workdir: fact.Workdir,
			sessionGeneration: fact.Generation, sessionMode: fact.Mode,
		}, nil)
	})
	server.Lifecycle = scheduler
	return scheduler.Close
}
