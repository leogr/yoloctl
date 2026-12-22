package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/boxuse"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/recipe"
	"github.com/leogr/yoloctl/internal/session"
)

// A recipe supplies this precondition to the ordinary scoped box.restart
// operation. The controller checks it while holding the operation lock.
const newSessionRestartFlag = "if-clear-session"

type newSessionRestartTarget struct {
	BoxID               string
	Generation          uint64
	Holder              string
	Selector            string
	Enrollment          string
	ForegroundID        string
	ForegroundDirectory string
	ForegroundHome      bool
	ForegroundAt        time.Time
	LastNonFocus        *uint64
	Interrupt           bool
	WakeOverride        string
	Wake                string
	Consumer            recipe.NewSessionConsumer
}

type newSessionRestartResult struct {
	BoxID  string
	Launch recipeLaunch
	Run    container.Run
}

func checkNewSessionRestartTarget(v controllerBoxView, from newSessionRestartTarget, tracked bool) error {
	if !tracked {
		return errors.New("this agent conversation is not managed; use the native conversation reset and installed listener procedure from its attached session")
	}
	v.RecipeSelector = untrackedRecipeSelector(v.State)
	l := newSessionRecipeLaunch(v)
	if v.Config == nil || v.Config.ID == "" || v.Config.ID != from.BoxID || l.Generation != from.Generation ||
		l.Holder == "" || l.Holder != from.Holder || l.Selector != from.Selector || from.Enrollment == "" {
		return errors.New("the selected box or holder changed before running new-session; nothing was restarted")
	}
	if from.ForegroundHome && (from.ForegroundID != "" || v.Config == nil ||
		agentprofile.BuiltinRecipeAdapter(agentprofile.AdapterOf(v.Config.Agent)) != agentprofile.RecipeRoutedRoot) {
		return errors.New("invalid new-session restart identity")
	}
	return nil
}

type newSessionRestartAdmission struct {
	old   container.Run
	from  newSessionRestartTarget
	check newSessionStopCheck
}

func requireNewSessionRestart(ctx context.Context, c *container.Client, space, name, raw string, launch sessionStartOptions) (context.Context, newSessionRestartAdmission, error) {
	var from newSessionRestartTarget
	if err := decodeBoundedJSON(bytes.NewReader([]byte(raw)), &from, 4096); err != nil || from.LastNonFocus == nil || (from.ForegroundID == "" && !from.ForegroundHome) {
		return ctx, newSessionRestartAdmission{}, errors.New("invalid new-session restart identity")
	}
	b, err := newBoxStateResolver().ResolveOneView(ctx, space, name, boxstate.RuntimeSummary)
	if err != nil {
		return ctx, newSessionRestartAdmission{}, err
	}
	if b.Config == nil {
		return ctx, newSessionRestartAdmission{}, missingBox(space, name)
	}
	// The requested replacement is tracked even if the saved default is unmanaged.
	tracking, _, err := trackingForLaunch(b.Config, launch)
	if err != nil {
		return ctx, newSessionRestartAdmission{}, err
	}
	if err := checkNewSessionRestartTarget(controllerBoxView{State: b, Config: b.Config}, from, tracking != nil); err != nil {
		return ctx, newSessionRestartAdmission{}, err
	}
	store, err := controller.NativeChatStore()
	if err != nil {
		return ctx, newSessionRestartAdmission{}, err
	}
	cfg := b.Config
	details, err := c.Inspect(ctx, name)
	run := container.RunOf(details)
	if err != nil || details == nil || !details.Running || !container.SameRun(run, run) {
		return ctx, newSessionRestartAdmission{}, errors.New("could not identify the box run before running new-session")
	}
	if err := agentbox.VerifyChatRuntime(cfg, details); err != nil {
		return ctx, newSessionRestartAdmission{}, err
	}
	// The stop check loads a fresh config, which holds no verified chat paths.
	// Both client reads use this one; their exec requires this same run.
	_, state := agentbox.ChatClientPaths(cfg)
	ctx = container.WithExpectedRuns(ctx)
	container.ExpectedRunsFrom(ctx).Expect(name, run)
	account, err := managedchat.AuthAccount(from.Enrollment)
	if err != nil {
		return ctx, newSessionRestartAdmission{}, err
	}
	readClient := func(ctx context.Context, current boxstate.Box) error {
		r, err := store.Load()
		if err != nil {
			return err
		}
		cfg, member, err := resolveChatParticipant(r, []boxstate.Box{current}, name)
		if err != nil {
			return err
		}
		if member.ID != from.Enrollment {
			return errors.New("the active enrollment changed before running new-session")
		}
		if state == "" {
			return errors.New("could not verify the old client. Inspect airc status space in the original conversation")
		}
		var out bytes.Buffer
		argv := []string{"/usr/local/bin/airc", "--state-dir", state, "status", "--", defaultChatClient}
		if err := runManagedChatExec(ctx, cfg, argv, nil, &boundedChatWriter{Out: &out, Remaining: managedchat.ControlLimit}, io.Discard); err != nil {
			return fmt.Errorf("read the named client before running new-session: %w", err)
		}
		var evidence recipe.NewSessionEvidence
		parseNewSessionStatus(&evidence, out.String(), account)
		if err := checkNewSessionRestartClient(cfg, from, evidence); err != nil {
			return err
		}
		switch agentprofile.BuiltinRecipeAdapter(agentprofile.AdapterOf(cfg.Agent)) {
		case agentprofile.RecipeRoutedRoot:
			if err := checkOpenCodeRestartRoute(current, from); err != nil {
				return err
			}
			binding := openCodeAIRCView(current, controllerBoxView{State: current, Config: current.Config})
			if binding == nil || from.Consumer != (recipe.NewSessionConsumer{}) &&
				(binding.Root != from.ForegroundID || binding.Directory != from.ForegroundDirectory ||
					binding.PID != from.Consumer.PID || !binding.Since.Equal(from.Consumer.Since)) {
				return errors.New("the old foreground or named client changed before running new-session")
			}
		case agentprofile.RecipeObservedHook:
			id, _ := originalRecipeForeground(current, from)
			if id == "" || id != from.ForegroundID {
				return errors.New("the old foreground or named client changed before running new-session")
			}
		case agentprofile.RecipeHolderExtension:
			pi := readPiHolderEvidence(current)
			if pi == nil || !pi.NewSessionReady || pi.Session != from.ForegroundID ||
				evidence.Consumer != (recipe.NewSessionConsumer{}) && (pi.ListenerPID != evidence.Consumer.PID || !pi.ListenerSince.Equal(evidence.Consumer.Since)) {
				return errors.New("the old foreground or named client changed before running new-session")
			}
		}
		return nil
	}
	if err := readClient(ctx, b); err != nil {
		return ctx, newSessionRestartAdmission{}, err
	}
	var readActivity func(context.Context) (string, string)
	adapter := agentprofile.BuiltinRecipeAdapter(agentprofile.AdapterOf(b.Config.Agent))
	if adapter == agentprofile.RecipeNativeWait || adapter == agentprofile.RecipeRoutedRoot && !from.ForegroundHome {
		readActivity = func(context.Context) (string, string) {
			return originalRecipeForeground(b, from)
		}
	}
	check, err := buildNewSessionStopCheck(b.Config.Agent, space, name, from, func(ctx context.Context) (recipe.Frame, error) {
		transport, err := session.DialVM(ctx, space, name)
		if err != nil {
			return recipe.Frame{}, err
		}
		screen, err := boxuse.ReadScreen(ctx, transport, from.Holder)
		return recipe.ObservationFrame(screen), err
	}, readActivity)
	if err != nil {
		return ctx, newSessionRestartAdmission{}, err
	}
	return ctx, newSessionRestartAdmission{old: run, from: from, check: func(ctx context.Context) error {
		current, err := newBoxStateResolver().ResolveOneView(ctx, space, name, boxstate.RuntimeSummary)
		if err != nil {
			return err
		}
		if err := checkNewSessionRestartTarget(controllerBoxView{State: current, Config: current.Config}, from, tracking != nil); err != nil {
			return err
		}
		if current.Config.Agent != cfg.Agent || current.Config.Account != cfg.Account {
			return errors.New("the selected box or holder changed before running new-session; nothing was restarted")
		}
		if err := readClient(ctx, current); err != nil {
			return err
		}
		b = current
		return check(ctx)
	}}, nil
}

func checkOpenCodeRestartRoute(box boxstate.Box, from newSessionRestartTarget) error {
	route := openCodeRecipeForeground(box, recipeLaunch{Holder: from.Holder, Generation: from.Generation, Selector: from.Selector}, untrackedRecipeForeground(box))
	if route.Foreground.Directory == "" || route.ForegroundAt.IsZero() ||
		route.Foreground.ID != from.ForegroundID || route.Foreground.Directory != from.ForegroundDirectory ||
		route.Home != from.ForegroundHome || from.ForegroundAt.IsZero() || route.ForegroundAt.Before(from.ForegroundAt) {
		return errors.New("the old foreground or named client changed before running new-session")
	}
	return nil
}

func originalRecipeForeground(b boxstate.Box, from newSessionRestartTarget) (string, string) {
	if b.Config != nil && agentprofile.BuiltinRecipeAdapter(agentprofile.AdapterOf(b.Config.Agent)) == agentprofile.RecipeRoutedRoot {
		route := openCodeRecipeForeground(b, recipeLaunch{Holder: from.Holder, Generation: from.Generation, Selector: from.Selector}, untrackedRecipeForeground(b))
		return route.Foreground.ID, route.ForegroundState
	}
	if from.Selector != "" {
		if report := untrackedRecipeForeground(b); report != nil {
			return report.Session, report.State
		}
		return "", "unknown"
	}
	return recipeNativeWaitForeground(b.Conversation, from.Generation)
}

func checkNewSessionRestartClient(cfg *agentbox.Config, from newSessionRestartTarget, evidence recipe.NewSessionEvidence) error {
	if !evidence.StatusRead || !evidence.Connected {
		return errors.New("could not verify the old client. Inspect airc status space in the original conversation")
	}
	if evidence.Pending {
		return errors.New("delivery is pending. Review it in the original conversation using the installed AIRC recovery procedure")
	}
	adapter := agentprofile.BuiltinRecipeAdapter(agentprofile.AdapterOf(cfg.Agent))
	if evidence.Waiter || evidence.Consumer != from.Consumer {
		return errors.New("the old foreground or named client changed before running new-session")
	}
	wakes := []string{"mentions", "messages", "all"}
	if !slices.Contains(wakes, from.Wake) || from.WakeOverride != "" && !slices.Contains(wakes, from.WakeOverride) {
		return errors.New("invalid new-session restart identity")
	}
	wake := chatWakeForRole(cfg.Role)
	if from.WakeOverride != "" && from.WakeOverride != wake {
		switch {
		case adapter.CanSelectWake():
			wake = from.WakeOverride
		case adapter == agentprofile.RecipeObservedHook && evidence.Consumer.Kind == "subscribe" && evidence.Consumer.Wake == from.WakeOverride:
			wake = from.WakeOverride
		default:
			return errors.New("invalid new-session restart identity")
		}
	}
	if wake != from.Wake {
		return errors.New("the old foreground or named client changed before running new-session")
	}
	return nil
}

type newSessionStopCheckKey struct{}

type newSessionStopCheck func(context.Context) error

func newSessionStopCheckFrom(ctx context.Context) newSessionStopCheck {
	check, _ := ctx.Value(newSessionStopCheckKey{}).(newSessionStopCheck)
	return check
}

func buildNewSessionStopCheck(agent, space, box string, target newSessionRestartTarget, read func(context.Context) (recipe.Frame, error), readActivity func(context.Context) (id, state string)) (newSessionStopCheck, error) {
	item, err := recipe.Lookup("new-session")
	if err != nil {
		return nil, err
	}
	r, err := recipe.ParseRecipe(item.Raw)
	if err != nil {
		return nil, err
	}
	screens, found, err := r.ScreensFor(agentprofile.AdapterOf(agent))
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, errors.New("the new-session recipe has no screen definitions for this holder")
	}
	return func(ctx context.Context) error {
		ctx, cancel := recipe.ScreenWaitContext(ctx, recipeWaitFailSafe)
		defer cancel()
		var id, state string
		if readActivity != nil {
			id, state = readActivity(ctx)
		}
		frame, err := read(ctx)
		if err != nil {
			return fmt.Errorf("could not recheck the selected holder before running new-session: %w", err)
		}
		if frame.LastNonFocus != *target.LastNonFocus {
			return errors.New("input reached the old holder before running new-session; wait for its idle composer and try again")
		}
		showing, matches, err := screens.Showing(frame, nil)
		if err != nil {
			return err
		}
		screen, _ := screens.Get(showing)
		working := false
		if frame.Holding {
			return errors.New("the old holder is still holding output; inspect its current session before restarting")
		}
		for _, name := range matches {
			match, _ := screens.Get(name)
			switch match.Kind {
			case "person", "closable":
				return fmt.Errorf("the selected session changed before restart (showing %s). Inspect it with yoloctl box session %s --space %s", name, box, space)
			case "busy":
				working = true
			}
		}
		if readActivity != nil {
			switch {
			case id == "" || id != target.ForegroundID:
				return fmt.Errorf("could not verify the old foreground before restart. Inspect it with yoloctl box session %s --space %s", box, space)
			case recipe.ForegroundDecision(state) != "":
				return fmt.Errorf("%s reports %s. Have its owner resolve the %s prompt in the original conversation", agent, state, recipe.ForegroundDecision(state))
			case state == "working":
				working = true
			case state != "idle":
				return fmt.Errorf("could not confirm the foreground is idle or working. Inspect it with yoloctl box session %s --space %s", box, space)
			}
		}
		if working && !target.Interrupt {
			return fmt.Errorf("%s is working in the original conversation. No switch was made. Let the turn finish. %s", agent, recipe.NewSessionInterruptRemedy(box, space, target.WakeOverride))
		}
		if screen.Kind != "free" && !working {
			return fmt.Errorf("the old conversation has no verified composer. Inspect it with yoloctl box session %s --space %s", box, space)
		}
		return nil
	}, nil
}

type newSessionListenerOwnerKey struct{}

func withNewSessionListenerOwner(ctx context.Context, box string) context.Context {
	return context.WithValue(ctx, newSessionListenerOwnerKey{}, box)
}

func finishNewSessionRestart(ctx context.Context, c *container.Client, space, name string, admission newSessionRestartAdmission, launch sessionStartOptions, out, errw io.Writer) error {
	expected, ok := container.ExpectedRunsFrom(ctx).Started(name)
	if !ok || !container.SameRun(expected, expected) || container.SameRun(admission.old, expected) {
		return errors.New("the new-session recipe could not confirm a new box run; inspect the restart operation before another effect")
	}
	if _, err := c.CheckExpectedRun(ctx, name, "starting the replacement holder"); err != nil {
		return err
	}
	var updated bool
	if _, err := ensureAgentSession(withNewSessionListenerOwner(ctx, name), c, space, name, errw, true, &updated, launch); err != nil {
		return err
	}
	if _, err := c.CheckExpectedRun(ctx, name, "reading the replacement holder"); err != nil {
		return err
	}
	b, err := newBoxStateResolver().ResolveOneView(ctx, space, name, boxstate.RuntimeSummary)
	if err != nil {
		return err
	}
	result, ok := newSessionReplacement(controllerBoxView{State: b, Config: b.Config}, admission.from, expected)
	if !ok {
		return errors.New("the new managed holder could not be verified; inspect the box session before another effect")
	}
	return json.NewEncoder(out).Encode(result)
}

func newSessionReplacement(v controllerBoxView, from newSessionRestartTarget, expected container.Run) (newSessionRestartResult, bool) {
	l := verifiedRecipeLaunch(v)
	if l.BoxID == "" || l.BoxID != from.BoxID || l.Holder == from.Holder || l.Generation <= from.Generation ||
		!v.State.Session.Tracked || v.State.Session.LaunchPolicy != agentbox.AgentSessionNew {
		return newSessionRestartResult{}, false
	}
	kind := v.State.Conversation.Launch.Kind
	if kind != agentsession.KindAssign && kind != agentsession.KindLearn {
		return newSessionRestartResult{}, false
	}
	return newSessionRestartResult{
		BoxID: l.BoxID, Launch: recipeLaunch{Holder: l.Holder, Generation: l.Generation}, Run: expected,
	}, true
}

func restartRecipeBox(ctx context.Context, target controllerTarget, box string, current recipeRuntime, proof recipe.NewSessionRestartProof) (recipeRuntime, error) {
	from, err := json.Marshal(newSessionRestartTarget{
		BoxID: current.BoxID, Generation: current.Launch.Generation, Holder: current.Launch.Holder, Selector: current.Launch.Selector,
		Enrollment: proof.Enrollment, ForegroundID: proof.ForegroundID, LastNonFocus: &proof.LastNonFocus,
		ForegroundDirectory: proof.ForegroundDirectory, ForegroundHome: proof.ForegroundHome, ForegroundAt: proof.ForegroundAt,
		Interrupt: proof.Interrupt, WakeOverride: proof.WakeOverride, Wake: proof.Wake, Consumer: proof.Consumer,
	})
	if err != nil {
		return recipeRuntime{}, err
	}
	req := controller.Request{ID: rand.Text(), Method: "box.restart", Space: target.Space, Args: []string{box}, Dash: -1,
		Flags: map[string][]string{newSessionRestartFlag: {string(from)}, "no-attach": {"true"}, "no-autoupdate": {"true"}, sessionFlag: {"new"}}}
	var out, diag bytes.Buffer
	lookup := fmt.Sprintf("From the host, inspect yoloctl space operation %s %s.", target.Space, req.ID)
	if err := target.Call(ctx, req, controller.ClientIO{Out: &out, Err: &diag}); err != nil {
		reason := capturedLastLine(diag.Bytes())
		var remote *controller.ExitError
		if errors.As(err, &remote) && !cliUncertain(err) {
			if reason == "" {
				reason = remote.Error()
			}
			return recipeRuntime{}, fmt.Errorf("restart request %s: %s", req.ID, reason)
		}
		if reason != "" {
			return recipeRuntime{}, fmt.Errorf("restart request %s has no confirmed replacement: %s. %s", req.ID, reason, lookup)
		}
		return recipeRuntime{}, fmt.Errorf("restart request %s has no confirmed replacement: %w. %s", req.ID, err, lookup)
	}
	var result newSessionRestartResult
	if decodeBoundedJSON(&out, &result, 4096) != nil || result.BoxID != current.BoxID ||
		result.Launch.Holder == "" || result.Launch.Holder == current.Launch.Holder || result.Launch.Declaration != "" || result.Launch.Selector != "" ||
		result.Launch.Generation <= current.Launch.Generation || !container.SameRun(result.Run, result.Run) {
		return recipeRuntime{}, fmt.Errorf("restart request %s has no confirmed replacement. %s", req.ID, lookup)
	}
	return recipeRuntime{State: boxstate.RuntimeRunning, Session: boxstate.SessionRunning, BoxID: result.BoxID, Launch: result.Launch}, nil
}
