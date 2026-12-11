package activityui

import (
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/trigger"
)

func TestTriggerActivityShowsOnlyPublicOutcome(t *testing.T) {
	model := New(Options{Now: time.Now})
	base := controller.Receipt{
		Method: "trigger.run", State: "complete", Status: 1, Target: "writer",
		Trigger: &controller.TriggerAttempt{
			Entry: "resume", Event: trigger.BoxStopped, Origin: "originating-request",
			ChildIDs: []string{"child-admission"},
		},
	}
	for _, test := range []struct {
		outcome controller.TriggerOutcome
		want    string
	}{
		{controller.TriggerOutcome{Refusal: controller.TriggerRecreateConfirmation}, "--force"},
		{controller.TriggerOutcome{Recipe: "needs_human", Step: "arm.yaml:12", LiteralReason: "Return to the agent prompt"}, "Return to the agent prompt"},
		{controller.TriggerOutcome{Recipe: "needs_human", Step: "arm.yaml:13"}, "recipe outcome needs_human at arm.yaml:13"},
	} {
		base.Trigger.Outcome = test.outcome
		body := strings.Join(model.steps(Operation{Receipt: base}), "\n")
		for _, required := range []string{"saved action resume matched box.stopped on box writer", "originating-request", "child-admission", test.want} {
			if !strings.Contains(body, required) {
				t.Errorf("Activity needs %q in %s", required, body)
			}
		}
		for _, private := range []string{"child-output-sentinel", "bound-input-sentinel", "expanded-message-sentinel"} {
			if strings.Contains(body, private) {
				t.Errorf("Activity disclosed %q: %s", private, body)
			}
		}
	}
}

func TestTriggerActivityRefusalWithoutChild(t *testing.T) {
	model := New(Options{Now: time.Now})
	base := controller.Receipt{
		Method: "trigger.run", State: "complete", Status: 2, Target: "writer",
		Trigger: &controller.TriggerAttempt{Entry: "resume", Event: trigger.BoxStopped},
	}
	body := strings.Join(model.steps(Operation{Receipt: base}), "\n")
	if strings.Contains(body, "child operation") || !strings.Contains(body, "saved entry") {
		t.Fatalf("failure without an admission points to unavailable evidence: %s", body)
	}
	base.Trigger.Outcome.Refusal = controller.TriggerEntryChanged
	body = strings.Join(model.steps(Operation{Receipt: base}), "\n")
	if !strings.Contains(body, "entry was changed or removed") || !strings.Contains(body, "source box") {
		t.Fatalf("Activity lost the refusal or remedy: %s", body)
	}

	base.Trigger.ChildIDs = []string{"changed-entry-exec"}
	base.Trigger.Outcome.Recipe = "delivery_unknown"
	base.Trigger.Outcome.Step = "submit.yaml:27"
	body = strings.Join(model.steps(Operation{Receipt: base}), "\n")
	for _, evidence := range []string{"entry was changed or removed", "recipe outcome delivery_unknown at submit.yaml:27", "changed-entry-exec"} {
		if !strings.Contains(body, evidence) {
			t.Errorf("Activity lost %q: %s", evidence, body)
		}
	}
}
