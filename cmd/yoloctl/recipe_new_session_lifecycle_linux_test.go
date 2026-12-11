package main

import (
	"slices"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentsession"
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
			observed := triggerObservationForLifecycle("fixture", events[0])
			var names []string
			for _, entry := range observed.entries {
				names = append(names, entry.Name)
			}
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
