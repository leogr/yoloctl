package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/recipe"
	"github.com/spf13/cobra"
)

// newRecipeRunCmd runs a recipe against one running box from the caller's
// side: it reads the box's metadata (box.inventory) and runs commands through
// the ordinary box.exec request, with the caller's own authority (host, or an
// operator box). It never starts, stops or changes a box. Screen steps come in
// a later slice; a recipe that needs them reports unsupported.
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

A recipe may run commands in the box (box exec) with your authority, exactly
as yoloctl box exec would; recipe check lists every command it can run. It
never starts, stops or changes a box: a box that is not running gets the
command to start it. A command's output is never printed, only the outputs
the recipe declares. The exit status is 0 only for outcome=ok.

A command ends by its own exit, at --timeout (for the whole run) or at Ctrl+C;
without a terminal and without --timeout each command has the two-minute
fail-safe. A command cut off this way may still be running in the box: the run
says so (outcome=unconfirmed) and never runs it again.`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			var it recipe.Item
			var err error
			switch {
			case file != "" && len(args) == 1:
				it, err = recipe.FromFile(file)
			case file == "" && len(args) == 2:
				it, err = recipe.Lookup(args[0])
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
			r, err := recipe.ParseRecipe(it.Raw)
			if err != nil {
				return printRecipeResult(cmd, it, recipe.Result{Outcome: recipe.OutcomeInvalid, Reason: err.Error()}, nil, asJSON)
			}
			given, err := parseRecipeInputs(cmd, inputs, stdinInput)
			if err != nil {
				return asUserError(err)
			}
			resolved, err := r.ResolveInputs(given)
			if err != nil {
				return asUserError(err)
			}
			target, err := controllerTargetForCommand(cmd.Context(), cmd)
			if err != nil {
				return err
			}
			fields, running, err := recipeBoxFields(cmd.Context(), target, box)
			if err != nil {
				return err
			}
			if !running {
				res := recipe.Result{Outcome: recipe.OutcomeNoRunningSession, Reason: "box " + box + " is not running", Remedy: "yoloctl box start " + box}
				if target.Space != "" {
					res.Remedy += " --space " + target.Space
				}
				return printRecipeResult(cmd, it, res, r.Outputs, asJSON)
			}
			ctx := cmd.Context()
			if timeout > 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, timeout)
				defer cancel()
			}
			// Nobody can press Ctrl+C without a terminal: with no deadline of
			// its own, each command gets the two-minute fail-safe.
			failSafe := timeout == 0 && !isInteractive(cmd.InOrStdin())
			run := &recipe.Run{Recipe: r, Name: it.Name, Inputs: resolved, Box: recipe.Box{Fields: fields, Exec: func(ctx context.Context, argv []string) (recipe.ExecResult, error) {
				if failSafe {
					var cancel context.CancelFunc
					ctx, cancel = context.WithTimeout(ctx, recipeCommandFailSafe)
					defer cancel()
				}
				return recipeExec(ctx, target, box, argv)
			}}}
			return printRecipeResult(cmd, it, run.Execute(ctx), r.Outputs, asJSON)
		},
	}
	cmd.Flags().StringVar(&file, "file", "", "Run a recipe file by path instead of a catalog name (an operator box may write one)")
	cmd.Flags().StringVar(&space, "space", "", "Space hosting the box")
	cmd.Flags().StringArrayVar(&inputs, "input", nil, "A recipe input as NAME=VALUE (repeatable)")
	cmd.Flags().StringVar(&stdinInput, "stdin", "", "Read the input NAME from standard input")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Print one JSON object instead of key=value lines")
	cmd.Flags().DurationVar(&timeout, "timeout", 0, "Deadline for the whole run (default: none; without a terminal each command gets a two-minute fail-safe)")
	return cmd
}

// recipeCommandFailSafe ends one command's wait when no caller can (no
// terminal, no --timeout): the team's single-wait fail-safe.
const recipeCommandFailSafe = 2 * time.Minute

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
func recipeBoxFields(ctx context.Context, target controllerTarget, box string) (map[string]string, bool, error) {
	var out bytes.Buffer
	var errOut bytes.Buffer
	req := controller.Request{ID: rand.Text(), Method: "box.inventory", Space: target.Space, Dash: -1}
	if err := target.Call(ctx, req, controller.ClientIO{In: strings.NewReader(""), Out: &out, Err: &errOut}); err != nil {
		return nil, false, fmt.Errorf("read box %s: %w", box, err)
	}
	var views []controllerBoxView
	if err := json.Unmarshal(out.Bytes(), &views); err != nil {
		return nil, false, fmt.Errorf("read box %s: %w", box, err)
	}
	for _, v := range views {
		if v.State.Name != box {
			continue
		}
		if v.State.Declaration != boxstate.DeclarationDeclared || v.Config == nil {
			return nil, false, missingBox(target.Space, box)
		}
		agent := v.Config.Agent
		if agent == "" {
			agent = "none"
		}
		fields := map[string]string{
			"name":    box,
			"space":   target.Space,
			"agent":   agent,
			"account": v.Config.Account,
			"state":   string(v.State.Runtime),
			"session": string(v.State.Session.State),
			"workdir": v.Config.Workdir.ContainerPath(),
		}
		fields["agent_version"] = recipe.Unavailable
		if c := v.State.Conversation; c != nil && c.Observed != nil && c.Observed.Version != nil {
			fields["agent_version"] = c.Observed.Version.Value
		}
		return fields, v.State.Runtime == boxstate.RuntimeRunning, nil
	}
	return nil, false, missingBox(target.Space, box)
}

// recipeExec runs one command through the ordinary box.exec request and
// reports, from proof only, whether it ran and exited: status 0 is an exit; a
// lost result is unknown; any other status counts as the command's exit only
// when this request's receipt says its effects started, and as never started
// only when it says they did not.
func recipeExec(ctx context.Context, target controllerTarget, box string, argv []string) (recipe.ExecResult, error) {
	cwd, err := os.Getwd()
	if err != nil {
		cwd = "/"
	}
	var stdout, stderr bytes.Buffer
	req := controller.Request{ID: rand.Text(), Method: "box.exec", Space: target.Space, Args: append([]string{box}, argv...), Dash: 1, Flags: map[string][]string{}, Cwd: cwd}
	err = target.Call(ctx, req, controller.ClientIO{In: strings.NewReader(""), Out: &stdout, Err: &stderr})
	if err == nil {
		return recipe.ExecResult{Exit: 0, Stdout: stdout.Bytes(), Stderr: stderr.Bytes()}, nil
	}
	var exit *controller.ExitError
	if errors.As(err, &exit) && exit.State != "" {
		return recipe.ExecResult{}, fmt.Errorf("%w: %s", recipe.ErrExecUnknown, exit.State)
	}
	// The receipt is read even after the caller's deadline: the result must
	// say whether the command started, with one fail-safe for the read.
	qctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recipeCommandFailSafe)
	defer cancel()
	phase, qerr := recipeExecPhase(qctx, target, req.ID)
	switch {
	case qerr == nil && phase == controller.EffectWaiting:
		return recipe.ExecResult{}, fmt.Errorf("%w: %v", recipe.ErrNotStarted, err)
	case qerr == nil && phase == controller.EffectStarted && exit != nil:
		return recipe.ExecResult{Exit: exit.Status, Stdout: stdout.Bytes(), Stderr: stderr.Bytes()}, nil
	case qerr != nil:
		return recipe.ExecResult{}, fmt.Errorf("%w: %v; its receipt could not be read: %v", recipe.ErrExecUnknown, err, qerr)
	}
	return recipe.ExecResult{}, fmt.Errorf("%w: %v", recipe.ErrExecUnknown, err)
}

// recipeExecPhase reads this request's receipt: whether the controller let
// its effects (the command) start.
func recipeExecPhase(ctx context.Context, target controllerTarget, id string) (string, error) {
	payload, _ := json.Marshal(struct {
		ID string `json:"id"`
	}{id})
	var out, errOut bytes.Buffer
	req := controller.Request{ID: rand.Text(), Method: "control.status", Space: target.Space, Dash: -1, Payload: payload}
	if err := target.Call(ctx, req, controller.ClientIO{Out: &out, Err: &errOut}); err != nil {
		return "", err
	}
	var view struct {
		EffectPhase string `json:"effect_phase"`
		Method      string `json:"method"`
	}
	if err := json.Unmarshal(out.Bytes(), &view); err != nil {
		return "", err
	}
	if view.Method != "box.exec" {
		return "", fmt.Errorf("receipt %s is not this command's", id)
	}
	return view.EffectPhase, nil
}

func printRecipeResult(cmd *cobra.Command, it recipe.Item, res recipe.Result, outputs []string, asJSON bool) error {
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
