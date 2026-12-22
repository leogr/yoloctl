package main

import (
	"context"
	"errors"
	"time"

	"github.com/leogr/yoloctl/internal/account"
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentplan"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/boxstate"
)

// sharedPlans folds the plan readings of resolved boxes: the newest per
// space, account and agent of the box's existing container. Any existing
// container feeds it, running or stopped, with its box record's reading
// when that record was written for the same account and agent; a box
// without a container feeds and gets nothing. No view asks a provider: the
// readings are the box records and their current reports.
func sharedPlans(ctx context.Context, boxes []boxstate.Box) map[agentplan.Key]agentplan.Shared {
	var reports []agentplan.Report
	for _, b := range boxes {
		key, ok := boxPlanKey(b)
		if !ok {
			continue
		}
		account, agent, plan := b.Conversation.PlanReading()
		if account != key.Account || agent != key.Agent {
			// The declaration no longer describes the container (an edit
			// before a recreate, an untracked or agentless declaration):
			// read what the container observed by its own identity.
			plan = agentsession.ContainerLaunchPlan(ctx, b.Space, b.Name, b.Config.ID, key.Account, key.Agent, b.Session.State == boxstate.SessionRunning, b.Session.LaunchToken, b.Session.LaunchPolicy, b.Session.Tracked)
		}
		if plan == nil {
			continue
		}
		reports = append(reports, agentplan.Report{Key: key, Box: b.Name, Reading: *plan})
	}
	return agentplan.Fold(reports)
}

// boxPlanKey is what a declared box's readings count for: its space and its
// container's account and agent labels, never the declaration's, which a
// re-point changes before a recreate.
func boxPlanKey(b boxstate.Box) (agentplan.Key, bool) {
	if b.Container == nil || b.Config == nil {
		return agentplan.Key{}, false
	}
	labels := parseLabels(b.Container.Labels)
	acct, agent := labels[agentbox.LabelAccount], labels[agentbox.LabelAgent]
	if acct == "" || acct == account.None || agent == "" || agent == account.None {
		return agentplan.Key{}, false
	}
	return agentplan.Key{Space: b.Space, Account: acct, Agent: agent}, true
}

// boxInventoryView is the box.inventory reply for a space's resolved boxes.
func boxInventoryView(ctx context.Context, boxes []boxstate.Box) []controllerBoxView {
	view := make([]controllerBoxView, 0, len(boxes))
	plans := sharedPlans(ctx, boxes)
	for _, box := range boxes {
		box.ModelNotice = storedModelNotice(box.Config)
		box.Reasons = box.ViewReasons()
		if box.Session.LaunchPolicy == "" && box.Conversation != nil {
			box.Session.LaunchPolicy = box.Conversation.LaunchPolicy
		}
		failure, piRead := piFailureView(box)
		var chatDeclared *bool
		if box.Config != nil {
			if declared, err := agentbox.DeclaresChat(box.Config); err == nil {
				chatDeclared = &declared
			}
		}
		view = append(view, controllerBoxView{
			State: box, Config: box.Config, Container: box.Container, ChatDeclared: chatDeclared,
			Report: boxReportedValues(box.Conversation), Plan: boxSharedPlan(plans, box), PiFailure: failure, PiSnapshotRead: piRead,
		})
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

// plansUnavailable is why resolved boxes cannot give an account's readings:
// the resolver keeps the rows of a runtime it could not read, without an
// error, and the readings of their containers are then unknown, not absent.
func plansUnavailable(boxes []boxstate.Box) error {
	for _, b := range boxes {
		if b.Runtime != boxstate.RuntimeUnavailable {
			continue
		}
		for _, r := range b.Reasons {
			if (r.Code == boxstate.ReasonRuntimeProbeFailed || r.Code == boxstate.ReasonRuntimeUnavailable) && r.Message != "" {
				return errors.New(r.Message)
			}
		}
		return errors.New("box runtime unavailable")
	}
	return nil
}

// telemetryBoxes resolves one inventory of the space view. Each inventory
// gets its own live-read allowance: the view stays open far longer than one
// command's minute, past which its live reports would no longer be read.
func telemetryBoxes(ctx context.Context, space string) ([]boxstate.Box, error) {
	beginObservationViewBudget(ctx)
	return telemetryResolveSpace(boxstate.WithHolderStatsAttempt(ctx, telemetryHolderStatsAttempt), space)
}

const telemetryHolderStatsAttempt = 500 * time.Millisecond

var telemetryResolveSpace = func(ctx context.Context, space string) ([]boxstate.Box, error) {
	return newBoxStateResolver().ResolveSpace(ctx, space, boxstate.RuntimeSummary)
}
