package main

import (
	"context"
	"errors"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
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
	if box.Config == nil || agentprofile.BuiltinRecipeAdapter(agentprofile.AdapterOf(box.Config.Agent)) != agentprofile.RecipeRoutedRoot {
		return nil
	}
	view.RecipeSelector = untrackedRecipeSelector(box)
	launch := newSessionRecipeLaunch(view)
	if launch.Holder == "" {
		return nil
	}
	dir, err := layout.AgentObserveDir(box.Name)
	uid, _, ok := observationOwnerFn()
	if err != nil || !ok {
		return nil
	}
	var evidence observe.OpenCodeAIRC
	if launch.Selector != "" {
		evidence, err = observe.ReadLaunchOpenCodeAIRC(dir, launch.Selector, uid)
	} else {
		evidence, err = observe.ReadOpenCodeAIRC(dir, launch.Generation, uid)
	}
	if err != nil {
		return nil
	}
	return &evidence
}

// Only the new-session source can use this proof. The resolver sets the
// launch policy after matching the marker, ready holder stats and live run.
func untrackedRecipeSelector(b boxstate.Box) string {
	if b.Config == nil || b.Config.ID == "" || b.Runtime != boxstate.RuntimeRunning || b.Session.State != boxstate.SessionRunning ||
		b.Session.Holder == "" || b.Session.Tracked || b.Session.LaunchPolicy != agentbox.AgentSessionUnmanaged {
		return ""
	}
	switch agentprofile.BuiltinRecipeAdapter(agentprofile.AdapterOf(b.Config.Agent)) {
	case agentprofile.RecipeObservedHook, agentprofile.RecipeNativeWait, agentprofile.RecipeStatusPanel, agentprofile.RecipeHolderExtension, agentprofile.RecipeRoutedRoot:
		return observe.LaunchSelector(b.Session.LaunchToken)
	}
	return ""
}

func untrackedRecipeForeground(b boxstate.Box) *observe.RecipeForeground {
	selector := untrackedRecipeSelector(b)
	if selector == "" {
		return nil
	}
	switch agentprofile.BuiltinRecipeAdapter(agentprofile.AdapterOf(b.Config.Agent)) {
	case agentprofile.RecipeRoutedRoot:
		dir, err := layout.AgentObserveDir(b.Name)
		uid, _, ok := observationOwnerFn()
		if err == nil && ok {
			if report, err := observe.ReadOpenCodeRecipeForeground(dir, selector, uid); err == nil {
				return &report
			}
		}
	case agentprofile.RecipeObservedHook, agentprofile.RecipeNativeWait:
		dir, err := layout.AgentObserveDir(b.Name)
		uid, _, ok := observationOwnerFn()
		if err == nil && ok {
			if report, err := observe.ReadRecipeForeground(dir, selector, uid); err == nil {
				return &report
			}
		}
	}
	return nil
}

func newSessionRecipeLaunch(v controllerBoxView) recipeLaunch {
	mode := v.State.Session
	if mode.LaunchPolicy != "" && !mode.Tracked {
		if v.Config != nil && v.Config.ID != "" && mode.LaunchPolicy == agentbox.AgentSessionUnmanaged &&
			v.State.Runtime == boxstate.RuntimeRunning && mode.State == boxstate.SessionRunning && mode.Holder != "" &&
			observe.ValidLaunchSelector(v.RecipeSelector) {
			return recipeLaunch{Holder: mode.Holder, Declaration: v.Config.ID, Selector: v.RecipeSelector}
		}
		return recipeLaunch{}
	}
	if l := verifiedRecipeLaunch(v); l.Generation != 0 {
		return recipeLaunch{Holder: l.Holder, Generation: l.Generation}
	}
	return recipeLaunch{}
}

// OpenCode recipes identify the foreground route independently of the durable
// conversation. Home has a directory and sample time but no conversation ID.
func openCodeRecipeForeground(box boxstate.Box, launch recipeLaunch, private *observe.RecipeForeground) recipe.NewSessionEvidence {
	var evidence recipe.NewSessionEvidence
	if launch.Selector != "" {
		if private != nil {
			evidence.Foreground = recipe.NewSessionForeground{ID: private.Session, Directory: private.Directory}
			evidence.Home, evidence.ForegroundAt, evidence.ForegroundState = private.Home, private.ForegroundAt, openCodeRecipeActivity(private.State)
		}
		return evidence
	}
	c := box.Conversation
	if launch.Generation == 0 || c == nil || c.Observed == nil ||
		c.Observed.Live != "current" || c.Observed.Generation != launch.Generation ||
		c.Observed.Health != string(observe.HealthOK) {
		return evidence
	}
	sl := c.Observed
	if sl.OpenCodeDirectory == "" || sl.OpenCodeRouteAt.IsZero() ||
		sl.OpenCodeHome == (sl.OpenCodeRoot != "") {
		return evidence
	}
	evidence.Home, evidence.ForegroundAt = sl.OpenCodeHome, sl.OpenCodeRouteAt
	evidence.Foreground = recipe.NewSessionForeground{ID: sl.OpenCodeRoot, Directory: sl.OpenCodeDirectory}
	state := ""
	if sl.State != nil {
		state = sl.State.Kind
	}
	evidence.ForegroundState = openCodeRecipeActivity(state)
	return evidence
}

// Only work and an open decision hold a recipe back. After a failed turn, and
// in a conversation that never ran, the screen decides about the composer.
func openCodeRecipeActivity(state string) string {
	if state == observe.StateWorking || recipe.ForegroundDecision(state) != "" {
		return state
	}
	return observe.StateIdle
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
		newSessionRecipeLaunch(v) != expected.Launch || v.State.Runtime != boxstate.RuntimeRunning {
		return evidence, errors.New("the box or holder changed during the new-session recipe")
	}
	// The in-box verifier matches the listener by adapter; a copied profile
	// keeps its own name and passes its adapter.
	agent := agentprofile.AdapterOf(v.Config.Agent)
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
		route := openCodeRecipeForeground(v.State, expected.Launch, v.RecipeForeground)
		evidence.Home, evidence.ForegroundAt, evidence.Foreground = route.Home, route.ForegroundAt, route.Foreground
		evidence.ForegroundState = route.ForegroundState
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
			evidence.CanRestart = true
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
		} else if expected.Launch.Selector != "" {
			evidence.Home = false
			if report := v.RecipeForeground; report != nil {
				evidence.Foreground = recipe.NewSessionForeground{ID: report.Session}
				evidence.ForegroundAt = report.ForegroundAt
				if adapter == agentprofile.RecipeNativeWait && report.State != "" {
					evidence.ForegroundState = report.State
				}
			}
		} else if c != nil && c.Current != nil && c.Current.Generation == expected.Launch.Generation &&
			c.Observed != nil && c.Observed.Generation == expected.Launch.Generation &&
			c.Observed.Live == "current" && c.Observed.Health == string(observe.HealthOK) {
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
		// A client with no saved state prints this reply on stdout and exits 1.
		evidence.Stopped = strings.HasPrefix(string(status.Stdout), "! session "+client+" is stopped;")
		return false
	}
	parseNewSessionStatus(evidence, string(status.Stdout), account)
	return true
}

// The status command is read-only. Confirm that it still refers to the same holder.
func recheckRecipeListenerHolder(ctx context.Context, target controllerTarget, box string, expected recipeRuntime, arming bool) error {
	latest, err := readRecipeBox(ctx, target, box, !arming && expected.Launch.Selector != "")
	if arming {
		if err != nil {
			return err
		}
		return checkRecipeListenerObservation(latest, expected)
	}
	if err != nil || latest.Config.ID != expected.BoxID || newSessionRecipeLaunch(latest) != expected.Launch || latest.State.Runtime != boxstate.RuntimeRunning {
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

// parseNewSessionStatus reads one complete airc status report. StatusRead
// means one identity header and exactly one well-formed delivery, waiter and
// consumer row; a second identity or a malformed listener row is ambiguous. A
// stopped client is recognized from its header alone: its saved state has an
// unknown waiter and no consumer row.
func parseNewSessionStatus(e *recipe.NewSessionEvidence, out, account string) {
	e.StatusRead = false
	e.Consumer = recipe.NewSessionConsumer{}
	e.Pending, e.Waiter, e.WaiterUnknown = false, false, false
	header, rest, _ := strings.Cut(out, "\n")
	state, actual, ok := parseAIRCStatusHeader(header)
	matching := ok && (account == "" || actual == account)
	e.Connected = matching && state == "connected"
	e.Stopped = matching && state == "stopped"
	if !e.Connected {
		return
	}
	var seenDelivery, seenWaiter, seenConsumer bool
	for line := range strings.SplitSeq(rest, "\n") {
		switch {
		case strings.HasPrefix(line, "delivery: "):
			if seenDelivery {
				return
			}
			seenDelivery = true
			pending, ok := parseAIRCDelivery(strings.TrimPrefix(line, "delivery: "))
			if !ok {
				return
			}
			e.Pending = pending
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
		case aircIdentityHeader(line), strings.HasPrefix(line, "delivery:"), strings.HasPrefix(line, "waiter:"),
			strings.HasPrefix(line, "delivery consumer:"):
			return
		}
	}
	e.StatusRead = seenDelivery && seenWaiter && seenConsumer
}

// parseAIRCStatusHeader reads `STATE; NICK(ACCOUNT); epoch=...`, never the
// informational `connected; no automatic reconnect or resend` line.
func parseAIRCStatusHeader(header string) (state, account string, ok bool) {
	state, identity, ok := strings.Cut(header, "; ")
	if !ok || state != "connected" && state != "stopped" {
		return "", "", false
	}
	identity, _, ok = strings.Cut(identity, "); epoch=")
	if !ok {
		return "", "", false
	}
	_, account, ok = strings.Cut(identity, "(")
	return state, account, ok && account != ""
}

// aircIdentityHeader matches `STATE; NICK(ACCOUNT); epoch=...`, never the
// informational `connected; no automatic reconnect or resend` line.
func aircIdentityHeader(line string) bool {
	return (strings.HasPrefix(line, "connected; ") || strings.HasPrefix(line, "stopped; ") ||
		strings.HasPrefix(line, "unavailable; ")) && strings.Contains(line, "); epoch=")
}

// parseAIRCDelivery accepts `unused` or a cursor row with exactly one
// `pending=none` or `pending=UUID`. Every field is checked: a repeated,
// malformed or missing field fails.
func parseAIRCDelivery(value string) (pending, ok bool) {
	if value == "unused" {
		return false, true
	}
	seen := map[string]bool{}
	for at, field := range strings.Split(value, " ") {
		key, v, ok := strings.Cut(field, "=")
		if !ok || key == "" || seen[key] || (at == 0) != (key == "cursor") {
			return false, false
		}
		seen[key] = true
		switch key {
		case "cursor":
			if v == "" || strings.Trim(v, "0123456789") != "" {
				return false, false
			}
		case "pending":
			if v != "none" && !agentprofile.ValidSessionID(agentprofile.SessionIDFormatUUID, v) {
				return false, false
			}
			pending = v != "none"
		}
	}
	return pending, seen["pending"]
}

// parseNewSessionConsumer keeps the kind, positive PID, registration time and
// wake of a registration. A repeated field makes it unusable.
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
	seen := map[string]bool{}
	for f := range strings.SplitSeq(fields, " ") {
		key, value, _ := strings.Cut(f, "=")
		if seen[key] {
			return recipe.NewSessionConsumer{}, false
		}
		seen[key] = true
		switch key {
		case "pid":
			c.PID, _ = strconv.Atoi(value)
		case "since":
			c.Since, _ = time.Parse(time.RFC3339Nano, value)
		case "wake":
			c.Wake = value
		}
	}
	if c.PID <= 0 || c.Since.IsZero() || c.Wake != "mentions" && c.Wake != "messages" && c.Wake != "all" {
		return recipe.NewSessionConsumer{}, false
	}
	return c, true
}
