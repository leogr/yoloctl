package main

import (
	"context"
	"crypto/rand"
	"errors"
	"net"
	"os"
	"strconv"
	"sync"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/controller"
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
}

func dispatchTriggerObservation(ctx context.Context, server *controller.Server, fact triggerObservation) {
	chatEnrollment := sync.OnceValues(fact.enrolled)
	observed := &triggerValues{seen: map[string]triggerValue{}, observe: func(field string) triggerValue {
		return fact.value(field, chatEnrollment)
	}}
	for _, entry := range fact.entries {
		if ctx.Err() != nil {
			return
		}
		proof := fact.proof
		proof.Entry, proof.Invocation = entry.Name, rand.Text()
		argv, matched, err := bindTriggerAction(proof.Source, entry, observed)
		if !matched {
			continue
		}
		proof.AttemptID = rand.Text()
		server.BeginTriggerAttempt(proof, fact.origin)
		if err == nil {
			proof.Digest, err = triggerDigest(entry)
		}
		if err != nil {
			server.FinishTriggerAttempt(proof, exitRuntime, controller.TriggerOutcome{Failure: "bind"})
			continue
		}
		result, err := invokeTriggerObservation(ctx, server, proof, entry, argv)
		if err != nil {
			if ctx.Err() != nil {
				server.InterruptTriggerAttempt(proof)
				return
			}
			outcome := controller.TriggerOutcome{Refusal: controller.TriggerRefusalFrom(err)}
			if outcome.Refusal == "" {
				outcome.Failure = "invoke"
			}
			server.FinishTriggerAttempt(proof, exitRuntime, outcome)
			continue
		}
		server.FinishTriggerAttempt(proof, result.Exit, result.publicOutcome())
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

func (f triggerObservation) enrolled() (bool, error) {
	store, err := nativeChatStoreFn()
	if err != nil {
		return false, err
	}
	room, err := store.Load()
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, m := range room.Members {
		if !m.Revoked && m.Name == f.proof.Source && m.BoxID == f.proof.Declaration {
			return true, nil
		}
	}
	return false, nil
}
