package main

import (
	"context"
	"slices"
	"testing"

	"github.com/leogr/yoloctl/internal/agentsession/observe"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/trigger"
)

func TestTriggerHookFieldsReachTheActionBinding(t *testing.T) {
	fact := controller.LifecycleFact{
		Event: controller.AgentSessionStarted, Box: "writer", Generation: 9,
		HookSource: "resume", HookSessionID: "session-fixture",
	}
	entry := trigger.Entry{
		Name: "hook", On: trigger.AgentSessionStarted,
		When: trigger.Conditions{"hook.source": "resume"},
		Run: trigger.Action{Recipe: "show-hook", Inputs: map[string]trigger.Input{
			"source": {From: "hook.source"}, "session": {From: "hook.session_id"},
		}},
	}
	observation := triggerObservationForLifecycle("fixture", fact)
	fields := &triggerValues{seen: map[string]triggerValue{}, observe: func(field string) triggerValue {
		return observation.value(field, func() (bool, error) {
			t.Fatal("reading hook fields touched chat enrollment")
			return false, nil
		})
	}}
	argv, match, err := bindTriggerAction(fact.Box, entry, fields)
	want := []string{"recipe", "run", "show-hook", "writer", "--input=session=session-fixture", "--input=source=resume"}
	if err != nil || !match || !slices.Equal(argv, want) {
		t.Fatalf("bound hook action = %v, %v, %v, want %v", argv, match, err, want)
	}
}

func TestForegroundLifecycleReadsExistingReportsAndStopsAtTheFirstMatch(t *testing.T) {
	for _, source := range []string{"startup", "resume"} {
		t.Run(source, func(t *testing.T) {
			const generation = 9
			launch := controller.LifecycleFact{
				Event: controller.AgentSessionStarted, Generation: generation, Holder: "holder",
			}
			active := func(context.Context) (bool, error) { return true, nil }
			withSource := func(gen uint64, from string, subagent bool, id string) observe.Observation {
				return observe.Observation{Generation: gen, Event: "SessionStart", Source: from, Subagent: subagent, SessionID: id}
			}
			reports := []observe.Observation{
				{Generation: generation, Event: observe.StatusLine, SessionID: "status-only"},
				withSource(generation-1, source, false, "old"),
				withSource(generation, source, true, "subagent"),
				withSource(generation, "fork", false, "fork"),
				withSource(generation, "compact", false, "compact"),
				withSource(generation, source, false, "first"),
				withSource(generation, source, false, "duplicate"),
			}
			read := func(_ context.Context, cursor observe.Cursor) (observe.Result, error) {
				if cursor != (observe.Cursor{Generation: generation}) {
					t.Fatalf("initial observer cursor = %+v", cursor)
				}
				return observe.Result{Observations: reports}, nil
			}
			got, ok := awaitForegroundLifecycleStart(t.Context(), launch, active, read, nil)
			if !ok || got.Event != controller.AgentSessionStarted || got.HookSource != source ||
				got.HookSessionID != "first" || got.Holder != launch.Holder {
				t.Fatalf("foreground fact = %+v, qualified = %v", got, ok)
			}
		})
	}
}

func TestForegroundLifecycleIgnoresAReportFromARetiredHolder(t *testing.T) {
	launch := controller.LifecycleFact{Generation: 1}
	probes := 0
	current := func(context.Context) (bool, error) {
		probes++
		return probes == 1, nil
	}
	read := func(context.Context, observe.Cursor) (observe.Result, error) {
		return observe.Result{Observations: []observe.Observation{
			{Generation: 1, Event: "SessionStart", Source: "startup", SessionID: "retired"},
		}}, nil
	}
	if got, ok := awaitForegroundLifecycleStart(t.Context(), launch, current, read, nil); ok {
		t.Fatalf("published a retired launch: %+v", got)
	}
}
