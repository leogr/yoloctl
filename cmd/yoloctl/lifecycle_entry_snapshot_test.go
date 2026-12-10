package main

import (
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/trigger"
)

func TestLifecycleCaptureFreezesMatchingSavedEntries(t *testing.T) {
	literal := "recorded"
	cfg := &agentbox.Config{Name: "writer", Space: "dev", ID: "decl", Triggers: trigger.List{
		{Name: "holder", On: trigger.SessionStarted},
		{Name: "start", On: trigger.BoxStarted, When: trigger.Conditions{"box.state": "running"},
			Run: trigger.Action{Recipe: "fixture", Inputs: map[string]trigger.Input{"label": {Literal: &literal}}}},
		{Name: "after-start", On: trigger.BoxStarted},
	}}
	var facts []controller.LifecycleFact
	ctx := captureLifecycleForTest(t, &facts)
	fact, ok := lifecycleFact(ctx, cfg, controller.BoxStarted)
	if !ok {
		t.Fatal("effect has no declaration evidence")
	}
	capture, flush := bufferLifecycle(ctx)
	publishLifecycle(capture, fact)
	cfg.Triggers[1].When["box.state"] = "stopped"
	literal = "edited"
	flush()
	if len(facts) != 1 || len(facts[0].Entries) != 2 || facts[0].Entries[1].Name != "after-start" {
		t.Fatalf("matching snapshot = %+v", facts)
	}
	entry := facts[0].Entries[0]
	if entry.Name != "start" || entry.When["box.state"] != "running" || *entry.Run.Inputs["label"].Literal != "recorded" {
		t.Fatalf("entry was not retained at the effect: %+v", entry)
	}
}
