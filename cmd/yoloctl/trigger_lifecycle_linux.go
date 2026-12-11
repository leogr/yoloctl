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
	if fact.Event == controller.SessionStarted && fact.NewSessionOwnsListener {
		entries = slices.DeleteFunc(slices.Clone(entries), func(entry trigger.Entry) bool {
			return armsSourceListener(entry.Run, fact.Box)
		})
	}
	return triggerObservation{
		proof: controller.TriggerProof{
			DiskID: fact.DiskID, Space: fact.Space, Generation: generation,
			Source: fact.Box, Declaration: fact.DeclarationID, Event: fact.Event, Run: fact.Run,
			Holder: fact.Holder, LaunchToken: fact.LaunchToken, State: fact.State,
		},
		entries: entries, origin: fact.Origin,
		agent: fact.Agent, account: fact.Account, workdir: fact.Workdir,
		sessionGeneration: fact.Generation, sessionMode: fact.Mode,
		hookSource: fact.HookSource, hookSession: fact.HookSessionID,
	}
}

func armsSourceListener(action trigger.Action, source string) bool {
	const armingRecipe = "arm-chat-listener"
	if action.Recipe != "" {
		return action.Recipe == armingRecipe
	}
	cmd, err := parseTriggerCommand(action.Command)
	if err != nil || commandMethod(cmd) != "recipe.run" {
		return false
	}
	args := cmd.Flags().Args()
	return len(args) == 2 && args[0] == armingRecipe && args[1] == source
}
