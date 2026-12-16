package main

import (
	"context"
	"errors"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/agentsession/observe"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/features"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/recipe"
)

func openCodeAIRCView(box boxstate.Box, view controllerBoxView) *observe.OpenCodeAIRC {
	if box.Config == nil || agentprofile.BuiltinRecipeAdapter(box.Config.Agent) != agentprofile.RecipeRoutedRoot {
		return nil
	}
	generation := verifiedRecipeLaunch(view).Generation
	dir, err := layout.AgentObserveDir(box.Name)
	uid, _, ok := observationOwnerFn()
	if err != nil || !ok {
		return nil
	}
	evidence, err := observe.ReadOpenCodeAIRC(dir, generation, uid)
	if err != nil {
		return nil
	}
	return &evidence
}

func readRecipeNewSession(ctx context.Context, target controllerTarget, box string, expected recipeRuntime, foreground string) (recipe.NewSessionEvidence, error) {
	return readRecipeListener(ctx, target, box, expected, foreground, "")
}

// A named client opts into standalone arming. New-session keeps its stricter
// foreground startup checks and reads the enrolled space client.
func readRecipeListener(ctx context.Context, target controllerTarget, box string, expected recipeRuntime, foreground, client string) (recipe.NewSessionEvidence, error) {
	arming := client != ""
	if !arming {
		client = defaultChatClient
	}
	var evidence recipe.NewSessionEvidence
	v, err := readRecipeBox(ctx, target, box, true)
	if err != nil {
		return evidence, err
	}
	if arming {
		if err := checkRecipeListenerObservation(v, expected); err != nil {
			return evidence, err
		}
	} else if v.Config.ID == "" || v.Config.ID != expected.BoxID || expected.Launch.Holder == "" ||
		recipeBoxLaunch(v) != expected.Launch || v.State.Runtime != boxstate.RuntimeRunning {
		return evidence, errors.New("the box or holder changed during the new-session recipe")
	}
	agent := v.Config.Agent
	adapter := agentprofile.BuiltinRecipeAdapter(agent)
	evidence.ReadAt = v.RecipeReadAt
	evidence.Wake = chatWakeForRole(v.Config.Role)
	if arming {
		evidence.Wake = expected.ChatWake
	}
	c := v.State.Conversation
	switch adapter {
	case agentprofile.RecipeRoutedRoot:
		evidence.CanRestart = true
		evidence.Kind = "subscribe"
		if c != nil && c.Observed != nil && c.Observed.Live == "current" &&
			c.Observed.Generation == expected.Launch.Generation && c.Observed.Health == string(observe.HealthOK) {
			sl := c.Observed
			evidence.Home, evidence.ForegroundAt = sl.OpenCodeHome, sl.OpenCodeRouteAt
			if sl.OpenCodeDirectory != "" && (!arming || sl.OpenCodeRoot != "") {
				evidence.Foreground = recipe.NewSessionForeground{ID: sl.OpenCodeRoot, Directory: sl.OpenCodeDirectory}
			}
		}
		if b := v.OpenCodeAIRC; b != nil {
			evidence.Binding = recipe.NewSessionBinding{
				Foreground: recipe.NewSessionForeground{ID: b.Root, Directory: b.Directory},
				PID:        b.PID, Since: b.Since,
			}
		} else if !arming {
			return evidence, errors.New("the installed OpenCode plugin did not report its listener support; inspect the chat feature")
		}
		evidence.AwaitingForeground = arming && (v.OpenCodeAIRC == nil || evidence.Foreground.ID == "" && !evidence.Home)
	case agentprofile.RecipeHolderExtension:
		evidence.Kind = "subscribe"
		switch {
		case v.PiRecipe == nil && arming:
			evidence.AwaitingForeground = true
		case v.PiRecipe == nil || !v.PiRecipe.NewSessionReady:
			return evidence, errors.New("could not verify the Pi holder listener extension; inspect the box from the host")
		default:
			evidence.Foreground = recipe.NewSessionForeground{ID: v.PiRecipe.Session}
			evidence.ForegroundAt = v.PiRecipe.StartedAt
			evidence.Binding = recipe.NewSessionBinding{Foreground: evidence.Foreground, PID: v.PiRecipe.ListenerPID, Since: v.PiRecipe.ListenerSince}
		}
	case agentprofile.RecipeStatusPanel, agentprofile.RecipeObservedHook, agentprofile.RecipeNativeWait:
		evidence.CanRestart = true
		evidence.Kind = "subscribe"
		if adapter == agentprofile.RecipeNativeWait {
			evidence.Kind = "wait"
			// A fresh agy composer may not name a conversation until its
			// first turn. Only the exact replacement run may use this state.
			evidence.Home = c != nil && c.Current == nil
			evidence.ForegroundAt = v.RecipeReadAt
			_, evidence.ForegroundState = recipeNativeWaitForeground(c, expected.Launch.Generation)
		}
		if adapter == agentprofile.RecipeStatusPanel {
			evidence.Foreground = recipe.NewSessionForeground{ID: foreground}
			evidence.ForegroundAt = v.RecipeReadAt
		} else if c != nil && c.Current != nil && c.Current.Generation == expected.Launch.Generation &&
			c.Observed != nil && c.Observed.Live == "current" && c.Observed.Health == string(observe.HealthOK) {
			evidence.Foreground = recipe.NewSessionForeground{ID: c.Current.ID}
			evidence.ForegroundAt = c.Current.At
		}
	default:
		return evidence, errors.New("this agent does not have a managed new-session listener handoff")
	}
	if arming && client != defaultChatClient {
		evidence.Kind = "wait"
		evidence.Enrollment = expected.BoxID
		readNamedRecipeStatus(ctx, target, box, client, "", &evidence)
		return evidence, recheckRecipeListenerHolder(ctx, target, box, expected, arming)
	}
	var room managedchat.Status
	if err := callChatTargetInto(ctx, target, "chat.status", chatRuntimeRequest{}, &room, io.Discard); err != nil {
		return evidence, err
	}
	for _, m := range room.Members {
		if m.Name == box && m.BoxID == expected.BoxID && m.ID != "" && m.Bound && !m.Revoked {
			evidence.Enrollment = m.ID
			break
		}
	}
	if bound := expected.Listener; bound != nil &&
		(room.Room == nil || room.Room.ID != bound.Enrollment.RoomID || evidence.Enrollment != bound.Enrollment.MemberID) {
		return evidence, recipe.ErrListenerTargetChanged
	}
	if evidence.Enrollment == "" {
		return evidence, nil
	}
	account, err := managedchat.AuthAccount(evidence.Enrollment)
	if err != nil {
		return evidence, err
	}
	if !readNamedRecipeStatus(ctx, target, box, client, account, &evidence) && !arming {
		evidence.Stopped = false
		return evidence, nil
	}
	if adapter != agentprofile.RecipeRoutedRoot && adapter != agentprofile.RecipeHolderExtension && evidence.StatusRead && evidence.Connected {
		consumer := evidence.Consumer
		check, err := recipeExec(ctx, target, box, []string{features.AgentNewSessionListener, "ready", agent})
		if err != nil || check.Exit != 0 {
			return evidence, errors.New("could not verify that the box has a listener verifier; inspect the box from the host")
		}
		if evidence.Foreground.ID != "" && consumer.Kind == evidence.Kind {
			read, err := recipeExec(ctx, target, box, []string{features.AgentNewSessionListener, "inspect", agent,
				strconv.Itoa(consumer.PID), consumer.Wake, evidence.Foreground.ID})
			start, startErr := strconv.ParseUint(strings.TrimSpace(string(read.Stdout)), 10, 64)
			if err == nil && read.Exit == 0 && startErr == nil && start != 0 {
				again, err := recipeExec(ctx, target, box, []string{"airc", "status", defaultChatClient})
				if err != nil || again.Exit != 0 {
					evidence.StatusRead = false
				} else {
					evidence.ListenerSeen = arming
					parseNewSessionStatus(&evidence, string(again.Stdout), account)
					if evidence.StatusRead && evidence.Connected && evidence.Consumer == consumer {
						evidence.Binding = recipe.NewSessionBinding{Foreground: evidence.Foreground, PID: consumer.PID, Since: consumer.Since}
					}
				}
			}
		}
	}
	return evidence, recheckRecipeListenerHolder(ctx, target, box, expected, arming)
}

func readNamedRecipeStatus(ctx context.Context, target controllerTarget, box, client, account string, evidence *recipe.NewSessionEvidence) bool {
	status, err := recipeExec(ctx, target, box, []string{"airc", "status", client})
	if err != nil {
		return false
	}
	if status.Exit != 0 {
		evidence.Stopped = strings.HasPrefix(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(string(status.Stderr)), "!")), "session "+client+" is stopped;")
		return false
	}
	parseNewSessionStatus(evidence, string(status.Stdout), account)
	return true
}

// The status command is read-only. Confirm that it still refers to the same holder.
func recheckRecipeListenerHolder(ctx context.Context, target controllerTarget, box string, expected recipeRuntime, arming bool) error {
	latest, err := readRecipeBox(ctx, target, box, false)
	if arming {
		if err != nil {
			return err
		}
		return checkRecipeListenerObservation(latest, expected)
	}
	if err != nil || latest.Config.ID != expected.BoxID || recipeBoxLaunch(latest) != expected.Launch || latest.State.Runtime != boxstate.RuntimeRunning {
		return errors.New("the box or holder changed while reading the AIRC listener")
	}
	return nil
}

func checkRecipeListenerObservation(view controllerBoxView, expected recipeRuntime) error {
	target := triggerListenerTarget{BoxID: expected.BoxID, Holder: expected.Launch.Holder, Generation: expected.Launch.Generation}
	return target.check(view.Config.ID, view.State.Runtime, view.State.Session.Holder, recipeBoxLaunch(view))
}

// recipeNativeWaitForeground accepts native activity only from the current
// observation of this generation's foreground. A missing state is unknown.
func recipeNativeWaitForeground(c *agentsession.Status, generation uint64) (id, state string) {
	if c == nil || c.Current == nil || c.Current.Generation != generation || c.Observed == nil ||
		c.Observed.Generation != generation || c.Observed.Live != "current" || c.Observed.Health != string(observe.HealthOK) {
		return "", "unknown"
	}
	if c.Observed.State == nil {
		return c.Current.ID, "unknown"
	}
	return c.Current.ID, c.Observed.State.Kind
}

func parseNewSessionStatus(e *recipe.NewSessionEvidence, out, account string) {
	e.StatusRead = false
	e.Consumer = recipe.NewSessionConsumer{}
	e.Pending, e.Waiter, e.WaiterUnknown = false, false, false
	header, _, _ := strings.Cut(out, "\n")
	prefix, _, _ := strings.Cut(header, "); epoch=")
	_, actual, _ := strings.Cut(prefix, "(")
	matching := account == "" || actual == account
	e.Connected = strings.HasPrefix(header, "connected; ") && matching
	e.Stopped = strings.HasPrefix(header, "stopped; ") && matching
	var seenDelivery, seenWaiter, seenConsumer bool
	for line := range strings.SplitSeq(out, "\n") {
		switch {
		case strings.HasPrefix(line, "delivery: "):
			if seenDelivery {
				return
			}
			if line == "delivery: unused" {
				seenDelivery = true
				continue
			}
			for _, f := range strings.Fields(line) {
				if pending, ok := strings.CutPrefix(f, "pending="); ok {
					seenDelivery = pending != ""
					e.Pending = pending != "none"
					break
				}
			}
		case strings.HasPrefix(line, "waiter: "):
			if seenWaiter {
				return
			}
			seenWaiter = true
			e.Waiter = line != "waiter: none"
			e.WaiterUnknown = e.Waiter && !strings.HasPrefix(line, "waiter: armed wake=")
		case strings.HasPrefix(line, "delivery consumer: "):
			if seenConsumer {
				return
			}
			seenConsumer = true
			var ok bool
			e.Consumer, ok = parseNewSessionConsumer(strings.TrimPrefix(line, "delivery consumer: "))
			if !ok {
				return
			}
		}
	}
	e.StatusRead = seenDelivery && seenWaiter && seenConsumer
}

func parseNewSessionConsumer(line string) (recipe.NewSessionConsumer, bool) {
	var c recipe.NewSessionConsumer
	if line == "none" {
		return c, true
	}
	kind, fields, ok := strings.Cut(line, " ")
	if !ok || (kind != "wait" && kind != "subscribe") {
		return c, false
	}
	c.Kind = kind
	for _, f := range strings.Fields(fields) {
		key, value, _ := strings.Cut(f, "=")
		switch key {
		case "pid":
			c.PID, _ = strconv.Atoi(value)
		case "since":
			c.Since, _ = time.Parse(time.RFC3339Nano, value)
		case "wake":
			c.Wake = value
		}
	}
	return c, c.PID > 0 && !c.Since.IsZero() && (c.Wake == "mentions" || c.Wake == "messages" || c.Wake == "all")
}
