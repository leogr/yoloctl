package main

import (
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentplan"
	"github.com/leogr/yoloctl/internal/boxstate"
)

// sharedPlans folds the plan readings of resolved boxes: the newest per
// space, account the box's container was created with, and the box's agent.
// Any existing container feeds it, running or stopped; a box without a
// container feeds and gets nothing. It reads only the reports the resolver
// already read: no view asks a provider.
func sharedPlans(boxes []boxstate.Box) map[agentplan.Key]agentplan.Shared {
	var reports []agentplan.Report
	for _, b := range boxes {
		key, ok := boxPlanKey(b)
		if !ok || b.Conversation == nil || b.Conversation.Observed == nil || b.Conversation.Observed.Plan == nil {
			continue
		}
		reports = append(reports, agentplan.Report{Key: key, Box: b.Name, Reading: *b.Conversation.Observed.Plan})
	}
	return agentplan.Fold(reports)
}

// boxPlanKey is what b's readings count for: its space, its container's
// account label (not the declaration's, which a re-point changes before a
// recreate) and its agent.
func boxPlanKey(b boxstate.Box) (agentplan.Key, bool) {
	if b.Container == nil || b.Config == nil || !b.Config.HasAgent() {
		return agentplan.Key{}, false
	}
	account := parseLabels(b.Container.Labels)[agentbox.LabelAccount]
	if account == "" {
		return agentplan.Key{}, false
	}
	return agentplan.Key{Space: b.Space, Account: account, Agent: b.Config.Agent}, true
}

// boxInventoryView is the box.inventory reply for a space's resolved boxes.
func boxInventoryView(boxes []boxstate.Box) []controllerBoxView {
	view := make([]controllerBoxView, 0, len(boxes))
	plans := sharedPlans(boxes)
	for _, box := range boxes {
		view = append(view, controllerBoxView{State: box, Config: box.Config, Container: box.Container, Plan: boxSharedPlan(plans, box)})
	}
	return view
}

// boxSharedPlan is the shared reading b's views show, or nil.
func boxSharedPlan(shared map[agentplan.Key]agentplan.Shared, b boxstate.Box) *agentplan.Shared {
	key, ok := boxPlanKey(b)
	if !ok {
		return nil
	}
	s, ok := shared[key]
	if !ok {
		return nil
	}
	return &s
}
