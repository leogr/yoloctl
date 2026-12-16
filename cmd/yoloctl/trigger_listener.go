package main

import (
	"errors"
	"os"
	"slices"
	"strconv"

	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/features"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/recipe"
	"github.com/leogr/yoloctl/internal/trigger"
)

const armListenerRecipe = "arm-chat-listener"

func defaultListenerEntry(wake string) trigger.Entry {
	client := defaultChatClient
	return trigger.Entry{Name: armListenerRecipe, On: trigger.SessionStarted, Run: trigger.Action{
		Recipe: armListenerRecipe, Inputs: map[string]trigger.Input{
			"client": {Literal: &client}, "wake": {Literal: &wake},
		},
	}}
}

// sourceListenerAction uses the resolved target and client. If a structured
// binding failed, a possibly matching action still owns the attempt.
func sourceListenerAction(source string, action trigger.Action, values *triggerValues, anyClient bool) bool {
	if action.Recipe != "" {
		if action.Recipe != armListenerRecipe {
			return false
		}
		if anyClient {
			return true
		}
		client := action.Inputs["client"]
		if client.Literal != nil {
			return *client.Literal == defaultChatClient
		}
		if client.From != "" {
			value := values.get(client.From)
			return value.err != nil || !value.found || value.value == defaultChatClient
		}
		return true
	}
	cmd, err := parseTriggerCommand(action.Command)
	if err != nil || commandMethod(cmd) != "recipe.run" {
		return false
	}
	args := cmd.Flags().Args()
	if !slices.Equal(args, []string{armListenerRecipe, source}) {
		return false
	}
	if anyClient {
		return true
	}
	flags, _ := cmd.Flags().GetStringArray("input")
	inputs, err := parseRecipeInputs(cmd, flags, "")
	return err != nil || inputs["client"] == "" || inputs["client"] == defaultChatClient
}

// A default has no saved entry to repair. Use the existing recipe outcomes
// for admission failures and keep any result that already describes input.
func defaultListenerOutcome(outcome controller.TriggerOutcome) controller.TriggerOutcome {
	generic := recipe.UnconfirmedArmListener()
	if outcome.Recipe == "" || outcome.Recipe == generic.Outcome &&
		(outcome.LiteralReason == "" || outcome.LiteralReason == generic.PublicStopReason()) {
		result := generic
		switch outcome.Refusal {
		case controller.TriggerDeclarationChanged, controller.TriggerRunChanged, controller.TriggerRunStopped, controller.TriggerSessionChanged:
			result = recipe.ChangedArmListener()
		}
		outcome.Recipe, outcome.LiteralReason = result.Outcome, result.PublicStopReason()
	}
	outcome.Refusal, outcome.Failure = "", ""
	return outcome
}

func triggerChatRoom() (*managedchat.Room, error) {
	store, err := nativeChatStoreFn()
	if err != nil {
		return nil, err
	}
	room, err := store.Load()
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return room, err
}

func listenerEnrollmentCurrent(room *managedchat.Room, source, declaration string, binding controller.ListenerEnrollment) bool {
	return binding.Valid() && room != nil && room.RuntimeEnabled && room.Prepared && room.ID == binding.RoomID &&
		slices.ContainsFunc(room.Members, func(m managedchat.Member) bool {
			return !m.Revoked && m.Name == source && m.BoxID == declaration && m.ID == binding.MemberID
		})
}

// The automatic recipe has no saved operator grant. Its private client may
// only read the source, verify the space listener, and attach its exact holder.
func defaultListenerRequestAllowed(proof *controller.TriggerProof, req controller.Request) bool {
	switch req.Method {
	case "chat.status":
		return len(req.Args) == 0 && len(req.Flags) == 0
	case "box.inventory":
		return slices.Equal(req.Args, []string{proof.Source}) &&
			(len(req.Flags) == 0 || len(req.Flags) == 1 && slices.Equal(req.Flags["recipe-conversation"], []string{"true"}))
	case "box.attach":
		identityFlag, identity := "chat-generation", strconv.FormatUint(proof.Listener.Generation, 10)
		if proof.Listener.Generation == 0 {
			identityFlag, identity = recipeDeclarationFlag, proof.Declaration
		}
		return req.View && slices.Equal(req.Args, []string{proof.Source}) && len(req.Flags) == 4 &&
			slices.Equal(req.Flags["box-use"], []string{"true"}) && slices.Equal(req.Flags["no-autoupdate"], []string{"true"}) &&
			slices.Equal(req.Flags["chat-holder"], []string{proof.Holder}) && slices.Equal(req.Flags[identityFlag], []string{identity})
	case "box.exec":
		if req.Dash != 1 || len(req.Flags) != 0 || len(req.Args) < 4 || req.Args[0] != proof.Source {
			return false
		}
		if slices.Equal(req.Args[1:], []string{"airc", "status", defaultChatClient}) {
			return true
		}
		if req.Args[1] != features.AgentNewSessionListener || agentprofile.BuiltinRecipeAdapter(req.Args[3]) == agentprofile.RecipeUnsupported {
			return false
		}
		return req.Args[2] == "ready" && len(req.Args) == 4 ||
			req.Args[2] == "inspect" && len(req.Args) == 7
	default:
		return false
	}
}
