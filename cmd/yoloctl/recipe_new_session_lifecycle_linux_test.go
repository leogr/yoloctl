package main

import (
	"context"
	"slices"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/trigger"
)

func TestNewSessionReplacementOwnsListenerArming(t *testing.T) {
	f := newIdentityFixture(t)
	cfg := claudeBox()
	cfg.Agent, cfg.ID = "agy", agentbox.NewIdentity()
	cfg.Triggers = trigger.List{
		{Name: "before", On: trigger.SessionStarted, Run: trigger.Action{Command: []string{"box", "show", cfg.Name}}},
		{Name: "arm-chat", On: trigger.SessionStarted, Run: trigger.Action{Recipe: "arm-chat-listener"}},
		{Name: "arm-source-command", On: trigger.SessionStarted, Run: trigger.Action{
			Command: []string{"recipe", "run", "--input", "client=space", "arm-chat-listener", cfg.Name},
		}},
		{Name: "arm-peer", On: trigger.SessionStarted, Run: trigger.Action{
			Command: []string{"recipe", "run", "arm-chat-listener", "peer", "--input", "client=space"},
		}},
		{Name: "after", On: trigger.SessionStarted, Run: trigger.Action{Command: []string{"box", "session", cfg.Name}}},
	}
	var events []controller.LifecycleFact
	captureTrackedLaunchLifecycle(t, f, cfg, &events)
	startCtx := f.launchCtx
	for _, tc := range []struct {
		name      string
		ownerBox  string
		mode      string
		want      []string
		newThread bool
	}{
		{name: "fresh", mode: agentsession.KindLearn, want: []string{"before", "arm-chat", "arm-source-command", "arm-peer", "after"}},
		{name: "resumed", mode: agentsession.KindResume, want: []string{"before", "arm-chat", "arm-source-command", "arm-peer", "after"}},
		{name: "new-session replacement", ownerBox: cfg.Name, mode: agentsession.KindLearn, want: []string{"before", "arm-peer", "after"}, newThread: true},
		{name: "other box", ownerBox: "another", mode: agentsession.KindLearn, want: []string{"before", "arm-chat", "arm-source-command", "arm-peer", "after"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f.launchCtx = startCtx
			if tc.ownerBox != "" {
				f.launchCtx = withNewSessionListenerOwner(startCtx, tc.ownerBox)
			}
			events = nil
			rec, err := f.launchOnce(cfg, sessionStartOptions{NewSession: tc.newThread})
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				f.exit(cfg.Name, 0)
				f.noteExit(cfg)
			}()
			if len(events) != 1 || events[0].Event != trigger.SessionStarted ||
				events[0].Holder != rec.Launch.Holder || events[0].Generation != rec.Launch.Generation || events[0].Mode != tc.mode ||
				!slices.EqualFunc(events[0].Entries, cfg.Triggers, func(a, b trigger.Entry) bool { return a.Name == b.Name }) {
				t.Fatalf("session start event or its saved entries changed: %+v", events)
			}
			names := fixtureListenerDispatchNames(t, events[0], events[0].Listener)
			if !slices.Equal(names, tc.want) {
				t.Fatalf("dispatch entries = %v, want %v", names, tc.want)
			}
			if tc.name == "fresh" {
				// Record the native conversation learned by the first holder.
				launch := f.begin(cfg)
				id, at := "7c9e6679-7425-40de-944b-e07fc1f90ae7", sessionNow()
				launch.rec.Assigned = &agentsession.Assigned{ID: id, Source: agentsession.AssignedLearned, At: at}
				launch.rec.Current = &agentsession.Current{
					ID: id, Source: agentsession.SourceStatusLine, Generation: rec.Launch.Generation, At: at, ReadAt: at,
				}
				err := launch.save()
				launch.Release()
				if err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestNewSessionReplacementKeepsUnrelatedActionsOnBothStartEvents(t *testing.T) {
	for _, agent := range []string{"claude", "codex", "opencode", "agy"} {
		t.Run(agent, func(t *testing.T) {
			f := newIdentityFixture(t)
			cfg := claudeBox()
			cfg.Agent, cfg.ID = agent, agentbox.NewIdentity()
			namedClient := "review"
			for _, event := range []trigger.Event{trigger.SessionStarted, trigger.AgentSessionStarted} {
				cfg.Triggers = append(cfg.Triggers,
					trigger.Entry{Name: "recipe", On: event, Run: trigger.Action{Recipe: "arm-chat-listener"}},
					trigger.Entry{Name: "source", On: event, Run: trigger.Action{Command: []string{"recipe", "run", "arm-chat-listener", cfg.Name, "--input=client=space"}}},
					trigger.Entry{Name: "named-recipe", On: event, Run: trigger.Action{Recipe: "arm-chat-listener", Inputs: map[string]trigger.Input{"client": {Literal: &namedClient}}}},
					trigger.Entry{Name: "named-command", On: event, Run: trigger.Action{Command: []string{"recipe", "run", "--input", "client=review", "arm-chat-listener", cfg.Name}}},
					trigger.Entry{Name: "peer", On: event, Run: trigger.Action{Command: []string{"recipe", "run", "arm-chat-listener", "peer", "--input=client=space"}}},
					trigger.Entry{Name: "show", On: event, Run: trigger.Action{Command: []string{"box", "show", cfg.Name}}})
			}
			var events []controller.LifecycleFact
			captureTrackedLaunchLifecycle(t, f, cfg, &events)
			reporter := "yolo.agent.observe"
			if agent == "agy" || agent == "opencode" {
				reporter = ""
			}
			entries := cfg.Triggers
			cfg.Triggers = nil
			reportSessionStarted(f.launchCtx, container.New(cfg.Space), cfg, "token", "holder", 1, agentsession.KindLearn, reporter, nil)
			if len(events) != 0 {
				t.Fatalf("holder with no saved entries published %+v", events)
			}
			cfg.Triggers = entries
			for _, replacement := range []bool{false, true} {
				want := []string{"recipe", "source", "named-recipe", "named-command", "peer", "show"}
				ctx := f.launchCtx
				if replacement {
					ctx = withNewSessionListenerOwner(ctx, cfg.Name)
					want = want[4:]
				}
				events = nil
				listener := sessionListenerStart(ctx, cfg, nil, false, "")
				reportSessionStarted(ctx, container.New(cfg.Space), cfg, "token", "holder", 1, agentsession.KindLearn, reporter, listener)
				wantEvents := 1
				if reporter != "" {
					wantEvents++
				}
				if len(events) != wantEvents {
					t.Fatalf("published %+v, want %d start events", events, wantEvents)
				}
				for _, fact := range events {
					names := fixtureListenerDispatchNames(t, fact, listener)
					if (fact.Listener != nil) != (replacement && fact.Event == controller.SessionStarted) || !slices.Equal(names, want) {
						t.Fatalf("%s replacement=%t listener=%+v selected=%v, want %v", fact.Event, replacement, fact.Listener, names, want)
					}
				}
			}
		})
	}
}

func fixtureListenerDispatchNames(t *testing.T, fact controller.LifecycleFact, listener *controller.ListenerStart) []string {
	t.Helper()
	if listener != nil {
		fact.Arming = &controller.ListenerOpportunity{ListenerStart: *listener}
	}
	server := &controller.Server{DiskID: fact.DiskID, Hello: controller.Hello{Space: fact.Space, Generation: "fixture"},
		Receipts: controller.Receipts{Dir: t.TempDir()}}
	var names []string
	dispatchTriggerActions(t.Context(), server, triggerObservationForLifecycle("fixture", fact),
		func(_ context.Context, _ *controller.Server, _ controller.TriggerProof, entry trigger.Entry, _ []string) (triggerClientResult, error) {
			names = append(names, entry.Name)
			return triggerClientResult{}, nil
		})
	return names
}
