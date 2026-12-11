package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/leogr/yoloctl/internal/agentbox"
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
const clearRestartFlag = "if-clear-session"

type clearRestartTarget struct {
	BoxID        string
	Generation   uint64
	Holder       string
	Enrollment   string
	LastNonFocus *uint64
}

type clearRestartResult struct {
	BoxID  string
	Launch recipeLaunch
	Run    container.Run
}

func checkClearRestartTarget(v controllerBoxView, from clearRestartTarget, tracked bool) error {
	if !tracked {
		return errors.New("this agent conversation is not managed; use the native clear and installed listener procedure from its attached session")
	}
	l := verifiedRecipeLaunch(v)
	if l.BoxID == "" || l.BoxID != from.BoxID || l.Generation != from.Generation ||
		l.Holder != from.Holder || from.Enrollment == "" {
		return errors.New("the selected box or holder changed before Clear; nothing was restarted")
	}
	return nil
}

type clearRestartAdmission struct {
	old   container.Run
	check clearStopCheck
}

func requireClearRestart(ctx context.Context, c *container.Client, space, name, raw string) (context.Context, clearRestartAdmission, error) {
	var from clearRestartTarget
	if err := decodeBoundedJSON(bytes.NewReader([]byte(raw)), &from, 4096); err != nil || from.LastNonFocus == nil {
		return ctx, clearRestartAdmission{}, errors.New("invalid Clear restart identity")
	}
	b, err := newBoxStateResolver().ResolveOneView(ctx, space, name, boxstate.RuntimeSummary)
	if err != nil {
		return ctx, clearRestartAdmission{}, err
	}
	if b.Config == nil {
		return ctx, clearRestartAdmission{}, missingBox(space, name)
	}
	tracking, _, err := sessionTrackingFor(b.Config)
	if err != nil {
		return ctx, clearRestartAdmission{}, err
	}
	if err := checkClearRestartTarget(controllerBoxView{State: b, Config: b.Config}, from, tracking != nil); err != nil {
		return ctx, clearRestartAdmission{}, err
	}
	store, err := controller.NativeChatStore()
	if err != nil {
		return ctx, clearRestartAdmission{}, err
	}
	r, err := store.Load()
	if err != nil {
		return ctx, clearRestartAdmission{}, err
	}
	cfg, member, err := resolveChatParticipant(r, []boxstate.Box{b}, name)
	if err != nil {
		return ctx, clearRestartAdmission{}, err
	}
	if member.ID != from.Enrollment {
		return ctx, clearRestartAdmission{}, errors.New("the active enrollment changed before Clear")
	}
	details, err := c.Inspect(ctx, name)
	run := container.RunOf(details)
	if err != nil || details == nil || !details.Running || !container.SameRun(run, run) {
		return ctx, clearRestartAdmission{}, errors.New("could not identify the box run before Clear")
	}
	if err := agentbox.VerifyChatRuntime(cfg, details); err != nil {
		return ctx, clearRestartAdmission{}, err
	}
	ctx = container.WithExpectedRuns(ctx)
	container.ExpectedRunsFrom(ctx).Expect(name, run)
	_, state := agentbox.ChatClientPaths(cfg)
	var out bytes.Buffer
	argv := []string{"/usr/local/bin/airc", "--state-dir", state, "status", "--", defaultChatClient}
	if err := runManagedChatExec(ctx, cfg, argv, nil, &boundedChatWriter{Out: &out, Remaining: managedchat.ControlLimit}, io.Discard); err != nil {
		return ctx, clearRestartAdmission{}, fmt.Errorf("read the named client before Clear: %w", err)
	}
	account, err := managedchat.AuthAccount(member.ID)
	if err != nil {
		return ctx, clearRestartAdmission{}, err
	}
	var evidence recipe.ClearEvidence
	parseClearStatus(&evidence, out.String(), account)
	if !evidence.StatusRead || !evidence.Connected || evidence.Pending {
		return ctx, clearRestartAdmission{}, errors.New("inspect airc status space and settle pending delivery before Clear")
	}
	check, err := newClearStopCheck(b.Config.Agent, *from.LastNonFocus, func(ctx context.Context) (recipe.Frame, error) {
		transport, err := session.DialVM(ctx, space, name)
		if err != nil {
			return recipe.Frame{}, err
		}
		screen, err := boxuse.ReadScreen(ctx, transport, from.Holder)
		return recipe.ObservationFrame(screen), err
	})
	if err != nil {
		return ctx, clearRestartAdmission{}, err
	}
	return ctx, clearRestartAdmission{old: run, check: check}, nil
}

type clearStopCheckKey struct{}

type clearStopCheck func(context.Context) error

func clearStopCheckFrom(ctx context.Context) clearStopCheck {
	check, _ := ctx.Value(clearStopCheckKey{}).(clearStopCheck)
	return check
}

func newClearStopCheck(agent string, lastNonFocus uint64, read func(context.Context) (recipe.Frame, error)) (clearStopCheck, error) {
	item, err := recipe.Lookup("clear")
	if err != nil {
		return nil, err
	}
	r, err := recipe.ParseRecipe(item.Raw)
	if err != nil {
		return nil, err
	}
	screens, found, err := r.ScreensFor(agent)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, errors.New("the Clear recipe has no screen definitions for this holder")
	}
	return func(ctx context.Context) error {
		ctx, cancel := recipe.ScreenWaitContext(ctx, recipeWaitFailSafe)
		defer cancel()
		frame, err := read(ctx)
		if err != nil {
			return fmt.Errorf("could not recheck the selected holder before Clear: %w", err)
		}
		if frame.LastNonFocus != lastNonFocus {
			return errors.New("input reached the old holder before Clear; wait for its idle composer and try again")
		}
		showing, matches, err := screens.Showing(frame, nil)
		if err != nil {
			return err
		}
		screen, _ := screens.Get(showing)
		if frame.Holding || screen.Kind != "free" {
			return errors.New("wait for the old conversation's idle composer before retrying Clear")
		}
		for _, name := range matches {
			match, _ := screens.Get(name)
			switch match.Kind {
			case "busy", "person", "closable":
				return errors.New("wait for the old conversation's idle composer before retrying Clear")
			}
		}
		return nil
	}, nil
}

func finishClearRestart(ctx context.Context, c *container.Client, space, name string, old container.Run, out, errw io.Writer) error {
	expected, ok := container.ExpectedRunsFrom(ctx).Started(name)
	if !ok || !container.SameRun(expected, expected) || container.SameRun(old, expected) {
		return errors.New("the Clear recipe could not confirm a new box run; inspect the restart operation before another effect")
	}
	if _, err := c.CheckExpectedRun(ctx, name, "starting the new Clear holder"); err != nil {
		return err
	}
	var updated bool
	if _, err := ensureAgentSession(ctx, c, space, name, errw, true, &updated, sessionStartOptions{}); err != nil {
		return err
	}
	if _, err := c.CheckExpectedRun(ctx, name, "reading the new Clear holder"); err != nil {
		return err
	}
	b, err := newBoxStateResolver().ResolveOneView(ctx, space, name, boxstate.RuntimeSummary)
	if err != nil {
		return err
	}
	v := controllerBoxView{State: b, Config: b.Config}
	l := verifiedRecipeLaunch(v)
	if l.BoxID == "" || l.Generation == 0 || l.Holder == "" || b.Conversation.Launch.Kind == agentsession.KindResume {
		return errors.New("the new managed holder could not be verified; inspect the box session before another effect")
	}
	return json.NewEncoder(out).Encode(clearRestartResult{
		BoxID: l.BoxID, Launch: recipeLaunch{Holder: l.Holder, Generation: l.Generation}, Run: expected,
	})
}

func restartRecipeBox(ctx context.Context, target controllerTarget, box string, current recipeRuntime, proof recipe.ClearRestartProof) (recipeRuntime, error) {
	from, err := json.Marshal(clearRestartTarget{BoxID: current.BoxID, Generation: current.Launch.Generation, Holder: current.Launch.Holder, Enrollment: proof.Enrollment, LastNonFocus: &proof.LastNonFocus})
	if err != nil {
		return recipeRuntime{}, err
	}
	req := controller.Request{ID: rand.Text(), Method: "box.restart", Space: target.Space, Args: []string{box}, Dash: -1,
		Flags: map[string][]string{clearRestartFlag: {string(from)}, "no-attach": {"true"}, "no-autoupdate": {"true"}, newSessionFlag: {"true"}}}
	var out, diag bytes.Buffer
	if err := target.Call(ctx, req, controller.ClientIO{Out: &out, Err: &diag}); err != nil {
		if reason := capturedLastLine(diag.Bytes()); reason != "" {
			return recipeRuntime{}, fmt.Errorf("restart request %s: %s", req.ID, reason)
		}
		return recipeRuntime{}, fmt.Errorf("restart request %s: %w", req.ID, err)
	}
	var result clearRestartResult
	if decodeBoundedJSON(&out, &result, 4096) != nil || result.BoxID != current.BoxID ||
		result.Launch.Holder == "" || result.Launch.Holder == current.Launch.Holder ||
		result.Launch.Generation <= current.Launch.Generation || !container.SameRun(result.Run, result.Run) {
		return recipeRuntime{}, fmt.Errorf("the fresh holder was not confirmed; inspect restart request %s", req.ID)
	}
	return recipeRuntime{State: boxstate.RuntimeRunning, Session: boxstate.SessionRunning, BoxID: result.BoxID, Launch: result.Launch}, nil
}
