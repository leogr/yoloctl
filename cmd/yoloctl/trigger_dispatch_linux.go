package main

import (
	"context"
	"crypto/rand"
	"net"
	"strconv"
	"sync"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/recipe"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/trigger"
)

// The scheduler hands over the event as observed and the entries already
// selected in manifest order. Looking at the live manifest may withdraw a
// grant before admission; it cannot add an action to this earlier event.
type triggerObservation struct {
	proof             controller.TriggerProof
	entries           trigger.List
	origin            string
	agent             string
	account           string
	workdir           string
	sessionGeneration uint64
	sessionMode       string
	hookSource        string
	hookSession       string
	arming            *controller.ListenerOpportunity
}

func dispatchTriggerObservation(ctx context.Context, server *controller.Server, fact triggerObservation) {
	dispatchTriggerActions(ctx, server, fact, invokeTriggerObservation)
}

func dispatchTriggerActions(ctx context.Context, server *controller.Server, fact triggerObservation,
	invoke func(context.Context, *controller.Server, controller.TriggerProof, trigger.Entry, []string) (triggerClientResult, error)) {
	readRoom := sync.OnceValues(triggerChatRoom)
	chatEnrollment := func() (bool, error) {
		room, err := readRoom()
		return fact.enrolled(room), err
	}
	observed := &triggerValues{seen: map[string]triggerValue{}, observe: func(field string) triggerValue {
		return fact.value(field, chatEnrollment)
	}}
	dispatch := func(entry trigger.Entry, automatic bool) {
		proof := fact.proof
		proof.Entry, proof.Invocation = entry.Name, rand.Text()
		argv, matched, err := bindTriggerAction(proof.Source, entry, observed)
		if !matched {
			return
		}
		if arming := fact.arming; arming != nil && (automatic || sourceListenerAction(proof.Source, entry.Run, observed, false)) {
			if arming.Starter != controller.ListenerRecipe || arming.Claimed {
				return
			}
			arming.Claimed = true
			proof.Holder, proof.LaunchToken = arming.Holder, arming.LaunchToken
			proof.Listener = &controller.TriggerListenerProof{
				ListenerEnrollment: arming.Enrollment, Generation: arming.Generation, Default: automatic,
			}
		}
		proof.AttemptID = rand.Text()
		server.BeginTriggerAttempt(proof, fact.origin)
		finish := func(status int, outcome controller.TriggerOutcome) {
			if automatic {
				outcome = defaultListenerOutcome(outcome)
			}
			server.FinishTriggerAttempt(proof, status, outcome)
		}
		if err == nil {
			proof.Digest, err = triggerDigest(entry)
		}
		if err != nil {
			finish(exitRuntime, controller.TriggerOutcome{Failure: "bind"})
			return
		}
		if proof.Listener != nil {
			room, err := readRoom()
			if err != nil || !listenerEnrollmentCurrent(room, proof.Source, proof.Declaration, proof.Listener.ListenerEnrollment) {
				refusal := controller.TriggerSessionChanged
				if automatic && err != nil {
					refusal = controller.TriggerSessionUnverified
				}
				finish(exitRuntime, controller.TriggerOutcome{Refusal: refusal})
				return
			}
		}
		result, err := invoke(ctx, server, proof, entry, argv)
		if err != nil {
			if ctx.Err() != nil {
				server.InterruptTriggerAttempt(proof)
				return
			}
			outcome := controller.TriggerOutcome{Refusal: controller.TriggerRefusalFrom(err)}
			if outcome.Refusal == "" {
				outcome.Failure = "invoke"
			}
			finish(exitRuntime, outcome)
			return
		}
		finish(result.Exit, result.publicOutcome())
	}
	for _, entry := range fact.entries {
		if ctx.Err() != nil {
			return
		}
		dispatch(entry, false)
	}
	if arming := fact.arming; ctx.Err() == nil && fact.proof.Event == controller.SessionStarted &&
		arming != nil && arming.Starter == controller.ListenerRecipe && !arming.Claimed {
		dispatch(defaultListenerEntry(arming.Enrollment.Wake), true)
	}
}

func invokeTriggerObservation(ctx context.Context, server *controller.Server, proof controller.TriggerProof, entry trigger.Entry, argv []string) (triggerClientResult, error) {
	if err := (trigger.List{entry}).Validate(); err != nil {
		return triggerClientResult{}, err
	}
	p := proof.Principal()
	if _, err := checkTriggerGrant(controller.WithTriggerProof(ctx, &proof), p); err != nil {
		return triggerClientResult{}, err
	}
	cfg := &agentbox.Config{Name: proof.Source, Space: proof.Space}
	plan, err := planTriggerAction(cfg, entry, triggerRecipeCatalog, nil)
	if err != nil {
		return triggerClientResult{}, err
	}
	var snapshot *recipe.Snapshot
	if plan.recipe.Recipe.Name != "" {
		snapshot = &plan.recipe
	}
	input := triggerClientInput{Hello: server.Hello, DiskID: proof.DiskID, Source: proof.Source, Entry: proof.Entry, Argv: argv, Recipe: snapshot}
	if binding := proof.Listener; binding != nil {
		input.Listener = &triggerListenerTarget{
			Enrollment: binding.ListenerEnrollment, BoxID: proof.Declaration,
			Holder: proof.Holder, Generation: binding.Generation,
		}
	}
	return launchTriggerClient(ctx, spaceenv.Current(), input, func(ctx context.Context, conn net.Conn) {
		server.ServeTriggerConn(ctx, conn, proof)
	})
}

func (f triggerObservation) value(field string, chatEnrollment func() (bool, error)) triggerValue {
	var value string
	found := true
	switch field {
	case "event.name":
		value = string(f.proof.Event)
	case "space.name":
		value = f.proof.Space
	case "box.name":
		value = f.proof.Source
	case "box.agent":
		value = f.agent
	case "box.account":
		value = f.account
	case "box.workdir":
		value = f.workdir
	case "box.state":
		value = f.proof.State
	case "session.generation":
		found = f.sessionGeneration > 0
		value = strconv.FormatUint(f.sessionGeneration, 10)
	case "session.mode":
		value, found = f.sessionMode, f.sessionMode != ""
	case "hook.source":
		value, found = f.hookSource, f.hookSource != ""
	case "hook.session_id":
		value, found = f.hookSession, f.hookSession != ""
	case "chat.enrolled", "chat.client":
		enrolled, err := chatEnrollment()
		if err != nil {
			return triggerValue{err: err}
		}
		if field == "chat.enrolled" {
			return triggerValue{value: strconv.FormatBool(enrolled), found: true}
		}
		return triggerValue{value: defaultChatClient, found: enrolled}
	default:
		found = false
	}
	return triggerValue{value: value, found: found}
}

func (f triggerObservation) enrolled(room *managedchat.Room) bool {
	if room == nil {
		return false
	}
	for _, m := range room.Members {
		if !m.Revoked && m.Name == f.proof.Source && m.BoxID == f.proof.Declaration {
			return true
		}
	}
	return false
}
