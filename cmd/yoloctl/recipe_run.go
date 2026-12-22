package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession/observe"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/chatui"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/recipe"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

// newRecipeRunCmd runs a recipe against one running box from the caller's
// side: it reads the box's metadata (box.inventory) and runs commands through
// the ordinary box.exec request, with the caller's own authority (host, or an
// operator box). A screen recipe attaches to the exact running session
// through box use. Only the built-in new-session recipe can restart its target.
func newRecipeRunCmd() *cobra.Command {
	var file, space, stdinInput string
	var inputs []string
	var asJSON bool
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "run [NAME] BOX",
		Short: "Run a recipe against a running box and print its outputs",
		Long: `Runs a recipe against one running box and prints its outcome first, then its
outputs as key=value lines (--json for one JSON object). The box's metadata
comes in as ${box.name}, ${box.agent}, ${box.account}, ${box.state},
${box.session}, ${box.workdir} and ${box.agent_version}.

Operators run recipes in their current space, using the same controller checks
as box use. The caller reads recipe names and --file paths locally.

A box that is not running gets the command to start it. The new-session recipe
restarts the box with --agent-session=new for Claude, Codex, agy, OpenCode and Pi.
It leaves the saved default unchanged. Restart interrupts processes and forwards
and clears tmpfs contents. Recipes can run box exec with your authority and change
files in the box. Recipe check lists every command the recipe can run. Only declared outputs
are printed. The exit status is 0 only for outcome=ok.

Commands and screen waits follow --timeout (for the whole run) and Ctrl+C.
With neither a terminal on standard input or error nor a caller deadline,
each command and each screen wait without a recipe deadline gets a two-minute
fail-safe. A command cut off this way may still be running in the box: the run
says so (outcome=unconfirmed) and never runs it again.`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			var it recipe.Item
			parse := recipe.ParseRecipe
			var err error
			switch {
			case file != "" && len(args) == 1:
				it, err = recipe.FromFile(file)
			case file == "" && len(args) == 2:
				it, parse, err = namedCommandRecipe(cmd.Context(), args[0])
				args = args[1:]
			default:
				return asUserError(errors.New("give a recipe NAME and a BOX, or --file PATH and a BOX"))
			}
			if err != nil {
				return asUserError(err)
			}
			if strings.HasPrefix(it.Name, recipe.ScreensPrefix) {
				return asUserError(errors.New("run takes a recipe, not a screen set"))
			}
			box := args[0]
			if err := validateAgentboxName(box); err != nil {
				return err
			}
			r, err := parse(it.Raw)
			if err != nil {
				check := "yoloctl recipe check " + it.Name
				if it.Source == recipe.SourceFile {
					check = fmt.Sprintf("yoloctl recipe check --file %q", it.Path)
				}
				res := recipe.Result{Outcome: recipe.OutcomeInvalid, Reason: err.Error(), Remedy: "Check it with " + check + "."}
				return printRecipeResult(cmd, it, res, nil, asJSON)
			}
			if timeout < 0 {
				return asUserError(errors.New("--timeout must not be negative"))
			}
			given, err := parseRecipeInputs(cmd, inputs, stdinInput)
			if err != nil {
				return asUserError(err)
			}
			resolved, err := r.ResolveInputs(given)
			if err != nil {
				return asUserError(err)
			}
			if it.Source == recipe.SourceBuiltin && it.Name == "new-session" && !recipe.ValidNewSessionInterrupt(resolved["interrupt"]) {
				return asUserError(errors.New("use --input interrupt=yes or --input interrupt=no"))
			}
			// The run's deadline covers everything from here, box read included.
			ctx := cmd.Context()
			if timeout > 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, timeout)
				defer cancel()
			}
			target, err := controllerTargetForCommand(ctx, cmd)
			if err != nil {
				return err
			}
			newSession := it.Source == recipe.SourceBuiltin && it.Name == "new-session"
			fields, runtime, err := recipeBoxFields(ctx, target, box, newSession)
			if err != nil {
				return err
			}
			armListener := it.Source == recipe.SourceBuiltin && it.Name == armListenerRecipe
			if trigger := currentTriggerClient(ctx); trigger != nil && trigger.startup.Listener != nil {
				runtime.Listener = trigger.startup.Listener
				if !armListener || resolved["client"] != defaultChatClient {
					return printRecipeResult(cmd, it, recipe.ChangedArmListener(), r.Outputs, asJSON)
				}
				if err := runtime.Listener.check(runtime.BoxID, runtime.State, runtime.Holder, runtime.Launch); err != nil {
					result := recipe.UnconfirmedArmListener()
					if errors.Is(err, recipe.ErrListenerTargetChanged) {
						result = recipe.ChangedArmListener()
					}
					return printRecipeResult(cmd, it, result, r.Outputs, asJSON)
				}
				runtime.ChatWake = runtime.Listener.Enrollment.Wake
			}
			applyRecipeWakeDefault(it, fields["agent"], runtime.ChatWake, given, resolved)
			switch runtime.State {
			case boxstate.RuntimeRunning:
			case boxstate.RuntimeStopped, boxstate.RuntimeMissing:
				res := recipe.Result{Outcome: recipe.OutcomeNoRunningSession}
				switch {
				case runtime.StartRefusal != "":
					res.Reason = runtime.StartRefusal
				case runtime.Privileged:
					res.Reason = "Only the host can start this privileged box."
					res.Remedy = "yoloctl box start " + box + " --space " + target.Space
				default:
					res.Reason = "Box " + box + " has no running container."
					res.Remedy = "Start it with yoloctl box start " + box + " --space " + target.Space + "."
				}
				return printRecipeResult(cmd, it, res, r.Outputs, asJSON)
			default:
				reason := "Could not read the runtime of " + box + " (" + string(runtime.State) + ")"
				if runtime.Detail != "" {
					reason += ": " + runtime.Detail
				}
				res := recipe.Result{Outcome: recipe.OutcomeUnconfirmed, Reason: reason,
					Remedy: "Inspect it with yoloctl box inspect " + box + " --space " + target.Space + "."}
				return printRecipeResult(cmd, it, res, r.Outputs, asJSON)
			}
			// Give each unattended wait its own fail-safe if the caller has
			// no deadline. Interactive runs can be ended with Ctrl+C.
			var failSafe time.Duration
			if _, ok := ctx.Deadline(); !ok && !hasTerminal(cmd) {
				failSafe = recipeWaitFailSafe
			}
			runCtx := ctx
			var term *boxUseTerminal
			defer func() {
				if term != nil {
					_ = term.close(runCtx)
				}
			}()
			needsScreen := recipe.NeedsScreen(r, fields["agent"], fields["adapter"])
			if needsScreen || armListener {
				builtin := ""
				if it.Source == recipe.SourceBuiltin {
					builtin = it.Name
				}
				// Before the first step: attach to exactly the launch read, or
				// end the run having sent nothing. Never a start.
				if res, ok := recipeSessionPrecheck(target, box, fields["agent"], runtime, builtin); !ok {
					return printRecipeResult(cmd, it, res, r.Outputs, asJSON)
				}
			}
			if needsScreen {
				oneInput := recipe.OneInputStatus(it.Name, it.Source, fields["adapter"])
				t, err := startBoxUseTerminal(ctx, target, box, runtime.Launch, failSafe, oneInput)
				if err != nil {
					res := recipeAttachResult(ctx, err)
					var refusal *controller.ExitError
					if ctx.Err() == nil && (!errors.As(err, &refusal) || refusal.Remedy == "") {
						res.Remedy = "Inspect the current session with yoloctl box session " + box + " --space " + target.Space + "."
					}
					return printRecipeResult(cmd, it, res, r.Outputs, asJSON)
				}
				term = t
			}
			boxContext := recipe.Box{Fields: fields, Exec: func(ctx context.Context, argv []string) (recipe.ExecResult, error) {
				if failSafe > 0 {
					var cancel context.CancelFunc
					ctx, cancel = context.WithTimeout(ctx, failSafe)
					defer cancel()
				}
				return recipeExec(ctx, target, box, argv)
			}, Conversation: func(ctx context.Context) (recipe.ConversationEvidence, error) {
				return readRecipeConversation(ctx, target, box, runtime)
			}, NewSession: func(ctx context.Context, foreground string) (recipe.NewSessionEvidence, error) {
				if armListener {
					return readRecipeListener(ctx, target, box, runtime, foreground, resolved["client"])
				}
				return readRecipeNewSession(ctx, target, box, runtime, foreground)
			}}
			if term != nil {
				boxContext.Terminal = term
			}
			if runtime.Listener != nil {
				boxContext.CheckListenerTarget = func(ctx context.Context) error {
					return recheckRecipeListenerHolder(ctx, target, box, runtime, true)
				}
			}
			if newSession {
				boxContext.RestartNewSession = func(ctx context.Context, proof recipe.NewSessionRestartProof) (recipe.Terminal, error) {
					if term == nil {
						return nil, fmt.Errorf("the old attachment ended before a restart was requested. Inspect it with yoloctl box session %s --space %s", box, target.Space)
					}
					old := term
					term = nil
					if err := old.close(ctx); err != nil {
						return nil, fmt.Errorf("could not detach the old holder. No restart was requested. Inspect it with yoloctl box session %s --space %s: %w", box, target.Space, err)
					}
					next, err := restartRecipeBox(ctx, target, box, runtime, proof)
					if err != nil {
						return nil, &recipe.NewSessionRestartError{Err: err}
					}
					term, err = startBoxUseTerminal(runCtx, target, box, next.Launch, failSafe, false)
					if err != nil {
						return nil, &recipe.NewSessionRestartError{
							Err:       fmt.Errorf("the restart completed but the replacement attachment failed: %w. Inspect the new holder with yoloctl box session %s --space %s", err, box, target.Space),
							Restarted: true,
						}
					}
					runtime = next
					return term, nil
				}
			}
			run := &recipe.Run{Recipe: r, Name: it.Name, Source: it.Source, Inputs: resolved, Box: boxContext,
				Notice: func(message string) { _, _ = fmt.Fprintln(cmd.ErrOrStderr(), message) }, ScreenWaitFailSafe: failSafe}
			return printRecipeResult(cmd, it, run.Execute(ctx), r.Outputs, asJSON)
		},
	}
	cmd.Flags().StringVar(&file, "file", "", "Run a recipe file by path instead of a catalog name (an operator box may write one)")
	cmd.Flags().StringVar(&space, "space", "", "Space hosting the box")
	cmd.Flags().StringArrayVar(&inputs, "input", nil, "A recipe input as NAME=VALUE (repeatable)")
	cmd.Flags().StringVar(&stdinInput, "stdin", "", "Read the input NAME from standard input")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Print one JSON object instead of key=value lines")
	cmd.Flags().DurationVar(&timeout, "timeout", 0, "Deadline for the whole run (default: none; unattended waits get a two-minute fail-safe)")
	return cmd
}

// recipeSessionPrecheck decides, from the inventory alone, whether a run
// that needs the box's session can attach: only to a launch or Pi holder
// the inventory proves running. The built-in new-session recipe needs
// declaration identity before any terminal input, including a status-panel
// read. A confirmed stopped session gets ordinary attach as its remedy.
func recipeSessionPrecheck(target controllerTarget, box, agent string, rt recipeRuntime, builtin string) (recipe.Result, bool) {
	if builtin == "new-session" && rt.StartRefusal != "" {
		return recipe.Result{Outcome: recipe.OutcomeUnconfirmed, Reason: rt.StartRefusal}, false
	}
	if builtin == "arm-chat-listener" && rt.StartRefusal == "" {
		switch {
		case agentprofile.BuiltinRecipeAdapter(agentprofile.AdapterOf(agent)) == agentprofile.RecipeUnsupported,
			(rt.Launch.Holder != "" || rt.Session == boxstate.SessionRunning || rt.RunningPiHolder) &&
				(rt.BoxID == "" || rt.Launch.Holder == ""):
			return recipe.UnsupportedArmListener(), false
		}
	}
	if rt.BoxID == "" {
		switch {
		case builtin == "new-session" && rt.Session == boxstate.SessionRunning && agent != "none":
			return recipe.MissingScreenDeclaration(box, target.Space, builtin), false
		case rt.RunningPiHolder && rt.Launch.Holder == "":
			return recipe.MissingScreenDeclaration(box, target.Space, builtin), false
		}
	}
	if rt.Launch.Holder != "" {
		return recipe.Result{}, true
	}
	remedy := "yoloctl box attach " + box
	if target.Space != "" {
		remedy += " --space " + target.Space
	}
	inspect := "Inspect it with yoloctl box session " + box + " --space " + target.Space + "."
	if rt.StartRefusal != "" {
		return recipe.Result{Outcome: recipe.OutcomeUnconfirmed, Reason: rt.StartRefusal}, false
	}
	if builtin == "new-session" && agent != "none" {
		if rt.Session == boxstate.SessionLost {
			return recipe.Result{Outcome: recipe.OutcomeUnconfirmed, Reason: fmt.Sprintf("The session holder is gone. Run yoloctl box restart %s --space %s to recover. Restart interrupts running work and empties folders mounted as temporary storage (tmpfs).", box, target.Space)}, false
		}
		outcome := recipe.OutcomeUnconfirmed
		if rt.Session == boxstate.SessionNone || rt.Session == boxstate.SessionExited {
			outcome = recipe.OutcomeNoRunningSession
		}
		return recipe.Result{Outcome: outcome, Reason: fmt.Sprintf("The new-session recipe needs a verified running agent session. Check yoloctl box session %s --space %s. If no session is running, request a new conversation with yoloctl box start %s --space %s --agent-session=new and follow the installed listener instructions.", box, target.Space, box, target.Space)}, false
	}
	switch {
	case rt.Session == boxstate.SessionRunning:
		return recipe.Result{Outcome: recipe.OutcomeUnconfirmed,
			Reason: "This running session has no managed launch identity. Use the agent's native action in the current terminal."}, false
	case agent == "none" && rt.Session != boxstate.SessionUnknown:
		return recipe.Result{Outcome: recipe.OutcomeUnsupported, Reason: "this recipe needs a running session, and box " + box + " has none"}, false
	case rt.Session == boxstate.SessionUnknown:
		return recipe.Result{Outcome: recipe.OutcomeUnconfirmed, Reason: "Session state is unknown. Nothing was sent.", Remedy: inspect}, false
	}
	return recipe.Result{Outcome: recipe.OutcomeNoRunningSession, Reason: "Box " + box + " has no running session.", Remedy: "To start one, run " + remedy + "."}, false
}

// recipeAttachResult is a refused or failed attach: no_running_session only
// when the session changed after the run read it; every other refusal (a
// missing box, the operator check, an effect checkpoint, the caller's stop)
// keeps its own reason.
func recipeAttachResult(ctx context.Context, err error) recipe.Result {
	switch {
	case errors.Is(err, errRecipeSessionChanged):
		return recipe.Result{Outcome: recipe.OutcomeNoRunningSession, Reason: err.Error()}
	case ctx.Err() != nil:
		return recipe.Result{Outcome: recipe.OutcomeUnconfirmed, Reason: "the caller stopped the run before it attached; nothing was sent"}
	}
	return recipe.Result{Outcome: recipe.OutcomeUnconfirmed, Reason: "could not attach to the session: " + err.Error() + "; nothing was sent"}
}

// recipeWaitFailSafe ends one unattended wait with no caller deadline.
const recipeWaitFailSafe = 2 * time.Minute

func parseRecipeInputs(cmd *cobra.Command, pairs []string, stdinName string) (map[string]string, error) {
	out := map[string]string{}
	for _, p := range pairs {
		k, v, ok := strings.Cut(p, "=")
		if !ok || k == "" {
			return nil, fmt.Errorf("--input %q: want NAME=VALUE", p)
		}
		if _, dup := out[k]; dup {
			return nil, fmt.Errorf("--input %s given twice", k)
		}
		out[k] = v
	}
	if stdinName != "" {
		if _, dup := out[stdinName]; dup {
			return nil, fmt.Errorf("input %s given both by --input and --stdin", stdinName)
		}
		raw, err := io.ReadAll(cmd.InOrStdin())
		if err != nil {
			return nil, fmt.Errorf("read --stdin %s: %w", stdinName, err)
		}
		out[stdinName] = strings.TrimSuffix(string(raw), "\n")
	}
	return out, nil
}

// recipeBoxFields reads the box's metadata from the controller's ordinary
// read-only inventory; nothing is started.
// recipeRuntime is the box's runtime state and, when it could not be read,
// the resolver's explanation.
type recipeRuntime struct {
	State        boxstate.RuntimeState
	Detail       string
	Privileged   bool
	StartRefusal string
	ChatWake     string
	// Session is the session state the inventory read; Launch is the
	// running launch it proves (zero when it proves none).
	Session  boxstate.SessionState
	Holder   string // observed marker, including when its launch record cannot be verified
	Launch   recipeLaunch
	BoxID    string
	Listener *triggerListenerTarget
	// RunningPiHolder records the running holder independently of the declaration ID.
	RunningPiHolder bool
}

func readRecipeBox(ctx context.Context, target controllerTarget, box string, conversation bool) (controllerBoxView, error) {
	var out bytes.Buffer
	var errOut bytes.Buffer
	req := controller.Request{ID: rand.Text(), Method: "box.inventory", Space: target.Space, Args: []string{box}, Dash: -1}
	if conversation {
		req.Flags = map[string][]string{"recipe-conversation": {"true"}}
	}
	if err := target.Call(ctx, req, controller.ClientIO{In: strings.NewReader(""), Out: &out, Err: &errOut}); err != nil {
		if line := capturedLastLine(errOut.Bytes()); line != "" {
			return controllerBoxView{}, fmt.Errorf("read box %s: %s", box, line)
		}
		return controllerBoxView{}, fmt.Errorf("read box %s: %w", box, err)
	}
	var views []controllerBoxView
	if err := json.Unmarshal(out.Bytes(), &views); err != nil {
		return controllerBoxView{}, fmt.Errorf("read box %s: %w", box, err)
	}
	for _, v := range views {
		if v.State.Name == box && v.State.Declaration == boxstate.DeclarationDeclared && v.Config != nil {
			return v, nil
		}
	}
	return controllerBoxView{}, missingBox(target.Space, box)
}

func recipeBoxFields(ctx context.Context, target controllerTarget, box string, newSession bool) (map[string]string, recipeRuntime, error) {
	v, err := readRecipeBox(ctx, target, box, newSession)
	if err != nil {
		return nil, recipeRuntime{}, err
	}
	agent := v.Config.Agent
	if agent == "" {
		agent = "none"
	}
	// Screens and built-in branches follow the profile's adapter; a copied
	// profile keeps its own name in box.agent.
	adapter := agentprofile.AdapterOf(agent)
	if adapter == "" {
		adapter = "none"
	}
	fields := map[string]string{
		"name": box, "space": target.Space, "agent": agent, "adapter": adapter, "account": v.Config.Account,
		"state": string(v.State.Runtime), "session": string(v.State.Session.State),
		"workdir": v.Config.Workdir.ContainerPath(), "agent_version": recipe.Unavailable,
	}
	if c := v.State.Conversation; c != nil && c.Observed != nil && c.Observed.Version != nil {
		fields["agent_version"] = c.Observed.Version.Value
	}
	// The resolver's own words: each reason's message, else its code.
	var details []string
	if v.State.RuntimeText != "" {
		details = append(details, v.State.RuntimeText)
	}
	for _, r := range v.State.Reasons {
		if r.Message != "" {
			details = append(details, r.Message)
		} else {
			details = append(details, string(r.Code))
		}
	}
	rt := recipeRuntime{State: v.State.Runtime, Detail: strings.Join(details, "; "), Session: v.State.Session.State,
		Holder: v.State.Session.Holder, Launch: recipeBoxLaunch(v), BoxID: v.Config.ID, RunningPiHolder: runningPiHolder(v.State, v.Config),
		Privileged: v.Config.Privileged, StartRefusal: boxstate.ProgramSetDamageMessage(v.State.Reasons),
		ChatWake: chatWakeForRole(v.Config.Role)}
	if newSession {
		rt.Launch = newSessionRecipeLaunch(v)
		if rt.Launch.Selector != "" && v.RecipeForeground == nil {
			switch agentprofile.BuiltinRecipeAdapter(adapter) {
			case agentprofile.RecipeObservedHook, agentprofile.RecipeNativeWait, agentprofile.RecipeRoutedRoot:
				// Without this holder's private witness an older tracked
				// conversation cannot identify the original foreground.
				rt.Launch = recipeLaunch{}
			}
		}
	}
	if rt.StartRefusal == "" {
		for _, reason := range v.State.Reasons {
			if reason.Code == boxstate.ReasonLauncherRecreate {
				// This inventory reason alone covers both an old launcher
				// and a pre-native runtime. The inspection can tell which.
				rt.StartRefusal = fmt.Sprintf("Inspect %s with yoloctl box inspect %s --space %s.", box, box, target.Space)
				break
			}
		}
	}
	return fields, rt, nil
}

func applyRecipeWakeDefault(item recipe.Item, agent, wake string, given, resolved map[string]string) {
	if _, explicit := given["wake"]; !explicit && item.Source == recipe.SourceBuiltin && item.Name == "arm-chat-listener" &&
		resolved["client"] == defaultChatClient && agentprofile.BuiltinRecipeAdapter(agentprofile.AdapterOf(agent)) != agentprofile.RecipeUnsupported {
		resolved["wake"] = wake
	}
}

func verifiedRecipeLaunch(v controllerBoxView) chatui.LaunchIdentity {
	return verifiedLaunchWithNote(v, recipeLaunchNote(v))
}

// recipeLaunchNote permits the first-prompt note when reading or attaching
// to the fresh OpenCode holder. The proof still checks its generation and marker.
func recipeLaunchNote(v controllerBoxView) string {
	if c := v.State.Conversation; v.Config != nil && agentprofile.BuiltinRecipeAdapter(agentprofile.AdapterOf(v.Config.Agent)) == agentprofile.RecipeRoutedRoot && c.AwaitingOpenCodePrompt() {
		return c.Note
	}
	return ""
}

func recipeBoxLaunch(v controllerBoxView) recipeLaunch {
	if v.Config != nil {
		if generation, holder := provenLaunchWithNote(v.State, recipeLaunchNote(v)); holder != "" {
			return recipeLaunch{Generation: generation, Holder: holder}
		}
	}
	return existingPiRecipeLaunch(v.State, v.Config)
}

func readRecipeConversation(ctx context.Context, target controllerTarget, box string, expected recipeRuntime) (recipe.ConversationEvidence, error) {
	v, err := readRecipeBox(ctx, target, box, true)
	if err != nil {
		return recipe.ConversationEvidence{}, err
	}
	if v.Config.ID != expected.BoxID || expected.Launch.Holder == "" || recipeBoxLaunch(v) != expected.Launch {
		return recipe.ConversationEvidence{}, errors.New("the box or holder changed during the recipe")
	}
	adapter := agentprofile.BuiltinRecipeAdapter(agentprofile.AdapterOf(v.Config.Agent))
	if adapter == agentprofile.RecipeHolderExtension {
		if v.PiRecipe == nil {
			return recipe.ConversationEvidence{}, errors.New("the running Pi holder has no conversation report; check its current session in box attach")
		}
		return recipe.ConversationEvidence{ID: v.PiRecipe.Session, CompactedAt: v.PiRecipe.CompactedAt, ReadAt: v.RecipeReadAt}, nil
	}
	c := v.State.Conversation
	if c == nil || c.Observed == nil || c.Observed.Generation != expected.Launch.Generation ||
		c.Observed.Live != "current" || c.Observed.Health != string(observe.HealthOK) {
		return recipe.ConversationEvidence{}, errors.New("the agent's foreground conversation is unavailable")
	}
	evidence := recipe.ConversationEvidence{ReadAt: v.RecipeReadAt}
	if adapter == agentprofile.RecipeRoutedRoot {
		route := openCodeRecipeForeground(v.State, expected.Launch, v.RecipeForeground)
		evidence.ID, evidence.Directory = route.Foreground.ID, route.Foreground.Directory
		evidence.State = route.ForegroundState
	} else if c.Current != nil && c.Current.Generation == expected.Launch.Generation {
		evidence.ID = c.Current.ID
	}
	if evidence.ID == "" {
		return recipe.ConversationEvidence{}, errors.New("the agent did not verify its foreground conversation")
	}
	if adapter == agentprofile.RecipeNativeWait {
		evidence.State = "unknown"
		if c.Observed.State != nil {
			evidence.State = c.Observed.State.Kind
		}
	}
	if compact := c.Observed.Compaction; compact != nil && compact.Session == evidence.ID {
		evidence.CompactedAt = compact.At
		if adapter == agentprofile.RecipeRoutedRoot && compact.Manual {
			evidence.ManualCompactStartedAt = compact.StartedAt
		}
	}
	return evidence, nil
}

// hasTerminal reports a person who can press Ctrl+C: a terminal on standard
// input or standard error (standard input may be --stdin's pipe).
func hasTerminal(cmd *cobra.Command) bool {
	if isInteractive(cmd.InOrStdin()) {
		return true
	}
	f, ok := cmd.ErrOrStderr().(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}

// capturedLastLine is the last non-empty line of yoloctl's own captured messages.
func capturedLastLine(b []byte) string {
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	return strings.TrimPrefix(strings.TrimSpace(lines[len(lines)-1]), "Error: ")
}

// recipeExec runs one command through the ordinary box.exec request and
// reports, from proof only, whether it ran and exited:
//
//   - an exit, 0 included, only when the worker's typed record says the box's
//     SSH server returned the command's own status (ExecExitStatusKey) and it
//     matches the status the call ended with;
//   - never started only when this request's finished receipt says the
//     effect gate never let it start (waiting);
//   - cut off when the deadline, Ctrl+C or the fail-safe ended the wait;
//   - unknown otherwise (a lost result, a failure after permission but
//     before the command was sent, a receipt still pending or unreadable).
//
// Nothing is retried.
func recipeExec(ctx context.Context, target controllerTarget, box string, argv []string) (recipe.ExecResult, error) {
	cwd, err := os.Getwd()
	if err != nil {
		cwd = "/"
	}
	var stdout, stderr bytes.Buffer
	exits := &execExitRecords{}
	req := controller.Request{ID: rand.Text(), Method: "box.exec", Space: target.Space, Args: append([]string{box}, argv...), Dash: 1, Flags: map[string][]string{}, Cwd: cwd, Log: controller.LogDebug}
	err = target.Call(ctx, req, controller.ClientIO{In: strings.NewReader(""), Out: &stdout, Err: &stderr, Log: exits, LogError: func(error) {}})
	result := recipe.ExecResult{Stdout: stdout.Bytes(), Stderr: stderr.Bytes()}
	var exit *controller.ExitError
	switch code, proved := exits.status(); {
	case proved && err == nil && code == 0:
		return result, nil
	case proved && errors.As(err, &exit) && exit.State == "" && exit.Status == code:
		result.Exit = code
		return result, nil
	case ctx.Err() != nil:
		return recipe.ExecResult{}, fmt.Errorf("%w: %v. On the host, inspect yoloctl space operation %s %s", recipe.ErrExecCutOff, ctx.Err(), target.Space, req.ID)
	case errors.As(err, &exit) && exit.State != "":
		return recipe.ExecResult{}, fmt.Errorf("%w (%s). On the host, inspect yoloctl space operation %s %s", recipe.ErrExecUnknown, exit.State, target.Space, req.ID)
	}
	// The transport's own error, never the command's captured output.
	cause := "no exit status was received"
	if err != nil {
		cause = err.Error()
	}
	receipt, qerr := recipeExecReceipt(ctx, target, req.ID)
	switch {
	case qerr == nil && receipt.State != "pending" && receipt.EffectPhase == controller.EffectWaiting:
		// Proven never started: what was captured is yoloctl's own refusal.
		reason := capturedLastLine(stderr.Bytes())
		if reason == "" {
			reason = cause
		}
		return recipe.ExecResult{}, fmt.Errorf("%w: %s", recipe.ErrNotStarted, reason)
	case ctx.Err() != nil:
		return recipe.ExecResult{}, fmt.Errorf("%w: %v. On the host, inspect yoloctl space operation %s %s", recipe.ErrExecCutOff, ctx.Err(), target.Space, req.ID)
	case qerr != nil:
		return recipe.ExecResult{}, fmt.Errorf("%w: %s; its receipt could not be read: %v. On the host, inspect yoloctl space operation %s %s", recipe.ErrExecUnknown, cause, qerr, target.Space, req.ID)
	}
	return recipe.ExecResult{}, fmt.Errorf("%w: %s. On the host, inspect yoloctl space operation %s %s", recipe.ErrExecUnknown, cause, target.Space, req.ID)
}

// execExitRecords keeps the worker's typed exit record of one request; the
// request's other records stay private to the run.
type execExitRecords struct {
	mu     sync.Mutex
	code   int
	proved bool
}

func (e *execExitRecords) Handle(_ context.Context, r slog.Record) error {
	r.Attrs(func(a slog.Attr) bool {
		if a.Key != ExecExitStatusKey || a.Value.Kind() != slog.KindInt64 {
			return true
		}
		e.mu.Lock()
		e.code, e.proved = int(a.Value.Int64()), true
		e.mu.Unlock()
		return false
	})
	return nil
}

func (e *execExitRecords) status() (int, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.code, e.proved
}

type recipeReceipt struct {
	Method      string `json:"method"`
	State       string `json:"state"`
	EffectPhase string `json:"effect_phase"`
}

// recipeExecReceipt reads this request's receipt under the caller's deadline.
func recipeExecReceipt(ctx context.Context, target controllerTarget, id string) (recipeReceipt, error) {
	payload, _ := json.Marshal(struct {
		ID string `json:"id"`
	}{id})
	var out, errOut bytes.Buffer
	req := controller.Request{ID: rand.Text(), Method: "control.status", Space: target.Space, Dash: -1, Payload: payload}
	if err := target.Call(ctx, req, controller.ClientIO{Out: &out, Err: &errOut}); err != nil {
		return recipeReceipt{}, err
	}
	var view recipeReceipt
	if err := json.Unmarshal(out.Bytes(), &view); err != nil {
		return recipeReceipt{}, err
	}
	if view.Method != "box.exec" {
		return recipeReceipt{}, fmt.Errorf("receipt %s is not this command's", id)
	}
	return view, nil
}

func printRecipeResult(cmd *cobra.Command, it recipe.Item, res recipe.Result, outputs []string, asJSON bool) error {
	if client := currentTriggerClient(cmd.Context()); client != nil {
		client.setRecipeResult(res)
	}

	source := string(it.Source)
	if it.Source == recipe.SourceFile {
		source = it.Path
	}
	w := cmd.OutOrStdout()
	if asJSON {
		out := struct {
			Recipe string `json:"recipe"`
			Source string `json:"source"`
			recipe.Result
		}{it.Name, source, res}
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		if err := enc.Encode(out); err != nil {
			return err
		}
	} else {
		_, _ = fmt.Fprintf(w, "outcome=%s\n", res.Outcome)
		for _, kv := range [][2]string{{"reason", res.Reason}, {"step", res.Step}, {"remedy", res.Remedy}} {
			if kv[1] != "" {
				_, _ = fmt.Fprintf(w, "%s=%s\n", kv[0], oneLineValue(kv[1]))
			}
		}
		names := append([]string(nil), outputs...)
		if len(names) == 0 {
			for k := range res.Outputs {
				names = append(names, k)
			}
			sort.Strings(names)
		}
		for _, k := range names {
			if v, ok := res.Outputs[k]; ok {
				_, _ = fmt.Fprintf(w, "%s=%s\n", k, oneLineValue(v))
			}
		}
		if len(res.Sent) > 0 {
			_, _ = fmt.Fprintf(w, "sent=%s\n", oneLineValue(strings.Join(res.Sent, ", ")))
		}
		for _, c := range res.Commands {
			status := c.Note
			if c.Exit != nil {
				status = fmt.Sprintf("exit %d", *c.Exit)
			}
			_, _ = fmt.Fprintf(w, "ran=%s (%s)\n", c.Line, status)
		}
		_, _ = fmt.Fprintf(w, "recipe=%s (%s)\n", it.Name, source)
	}
	if res.Outcome == recipe.OutcomeOK {
		return nil
	}
	return &cliRenderedError{asUserError(fmt.Errorf("recipe %s: %s", it.Name, res.Outcome))}
}

// oneLineValue keeps one key=value per line.
func oneLineValue(v string) string {
	return strings.NewReplacer("\r", `\r`, "\n", `\n`).Replace(v)
}
