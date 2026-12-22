package main

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/recipe"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/trigger"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

const standingTriggerGrant = "Saved triggers can run same-space operator commands even if their author stops or loses operator access. Edit or remove the entry to withdraw its grant for new requests."

func warnSavedTriggers(cfg *agentbox.Config) {
	if len(cfg.Triggers) > 0 {
		cliWarn(logging.Box, "%s", standingTriggerGrant)
	}
}

func writeTriggerView(w io.Writer, triggers trigger.List) {
	if len(triggers) == 0 {
		return
	}
	raw, err := yaml.Marshal(triggers)
	if err != nil {
		return
	}
	_, _ = fmt.Fprintln(w, "  Lifecycle triggers:")
	for line := range strings.SplitSeq(strings.TrimSuffix(string(raw), "\n"), "\n") {
		_, _ = fmt.Fprintf(w, "    %s\n", line)
	}
	_, _ = fmt.Fprintln(w, "  "+standingTriggerGrant)
}

func onlyTriggerChanges(before, after *agentbox.Config) bool {
	if before == nil || equalTriggers(before.Triggers, after.Triggers) {
		return false
	}
	previous, next := *before, *after
	previous.Triggers, next.Triggers = nil, nil
	return reflect.DeepEqual(withCanonicalPath(&previous), withCanonicalPath(&next))
}

func equalTriggers(a, b trigger.List) bool {
	return slices.EqualFunc(a, b, func(a, b trigger.Entry) bool { return reflect.DeepEqual(a, b) })
}

type triggerCatalog func(string, string) (recipe.Snapshot, error)

func triggerRecipeCatalog(space, name string) (recipe.Snapshot, error) {
	if native := spaceenv.Current(); native != nil {
		parent := filepath.Join(native.CatalogDir, recipe.Catalog)
		snap, err := recipe.NamedSnapshot(parent, name, controller.MaxDocument)
		if errors.Is(err, recipe.ErrCatalogUnavailable) {
			return recipe.Snapshot{}, fmt.Errorf("recipe catalog is unavailable: %w; on the host, run yoloctl space stop %s, then yoloctl space start %s --update-controller", err, space, space)
		}
		return snap, err
	}
	dir, err := recipe.Dir()
	if err != nil {
		return recipe.Snapshot{}, err
	}
	return recipe.NamedSnapshot(dir, name, controller.MaxDocument)
}

func validateTriggerActions(cfg *agentbox.Config, catalog triggerCatalog, grants *spaceconfig.Config) error {
	if err := cfg.Triggers.Validate(); err != nil {
		return err
	}
	for _, entry := range cfg.Triggers {
		if _, err := planTriggerAction(cfg, entry, catalog, grants); err != nil {
			return fmt.Errorf("trigger %q: %w", entry.Name, err)
		}
	}
	return nil
}

// triggerActionPlan resolves a saved action without executing CLI handlers.
// Structured recipe bindings supply the actual values at dispatch.
type triggerActionPlan struct {
	recipe recipe.Snapshot
}

func planTriggerAction(cfg *agentbox.Config, entry trigger.Entry, catalog triggerCatalog, grants *spaceconfig.Config) (triggerActionPlan, error) {
	empty := triggerActionPlan{}
	if entry.Run.Recipe != "" {
		given := make(map[string]string, len(entry.Run.Inputs))
		for name, binding := range entry.Run.Inputs {
			given[name] = ""
			if binding.Literal != nil {
				given[name] = *binding.Literal
				if strings.ContainsRune(*binding.Literal, 0) {
					return empty, fmt.Errorf("recipe input %q cannot contain NUL", name)
				}
			}
		}
		return planTriggerRecipe(cfg.Space, entry.Run.Recipe, given, catalog)
	}

	cmd, err := parseTriggerCommand(entry.Run.Command)
	if err != nil {
		return empty, err
	}
	args := cmd.Flags().Args()
	if err := cmd.ValidateArgs(args); err != nil {
		return empty, err
	}
	if err := cmd.ValidateFlagGroups(); err != nil {
		return empty, err
	}
	method := commandMethod(cmd)
	flags := controllerCommandFlags(cmd)
	for _, flag := range []string{"file", "frames"} {
		if values := flags[flag]; len(values) > 0 && values[0] != "" {
			return empty, fmt.Errorf("--%s needs a caller file; use recipe run NAME BOX or run the command manually", flag)
		}
	}
	switch method {
	case "box.edit":
		return empty, errors.New("a trigger has no editor; use box set")
	case "box.attach", "box.exec-attach", "chat", "follow":
		return empty, errors.New("a trigger has no interactive view; use a finite box use action or open the view manually")
	case "box.use":
		stdin, _ := cmd.Flags().GetBool("stdin")
		if stdin || args[1] == "batch" {
			return empty, errors.New("box use in a trigger needs a finite screen, history, text, key or wait action with literal arguments")
		}
		if err := validateAgentboxName(args[0]); err != nil {
			return empty, err
		}
		if _, err := boxUseTimeout(cmd); err != nil {
			return empty, err
		}
		if _, err := prepareBoxUseBatch(cmd, args, strings.NewReader("")); err != nil {
			return empty, err
		}
		method = "box.attach"
	case "recipe.check":
		if len(args) != 1 {
			return empty, errors.New("use recipe check NAME")
		}
	case "recipe.run":
		input, _ := cmd.Flags().GetString("stdin")
		if input != "" {
			return empty, errors.New("a trigger has no caller stdin; give recipe inputs as literal --input NAME=VALUE")
		}
		if len(args) != 2 {
			return empty, errors.New("use recipe run NAME BOX")
		}
		if err := validateAgentboxName(args[1]); err != nil {
			return empty, err
		}
		if args[1] == cfg.Name && entry.On == trigger.BoxStopped {
			return empty, errors.New("choose an event with a running source or use recipe run NAME RUNNING_PEER")
		}
		deadline, _ := cmd.Flags().GetDuration("timeout")
		if deadline < 0 {
			return empty, errors.New("--timeout must not be negative")
		}
	}
	registryMethod := method
	if method == "recipe.run" || method == "recipe.check" {
		registryMethod = "box.inventory"
	}
	req := controller.Request{ID: "trigger-validation", Method: registryMethod, Space: cfg.Space, Args: args, Dash: cmd.ArgsLenAtDash(), Flags: flags}
	if err := controller.Authorize(controller.Principal{Box: cfg.Name, Incarnation: "trigger-validation"}, req, cfg.Space, controllerOperations); err != nil {
		return empty, fmt.Errorf("%w; use a same-space operator command or run it manually", err)
	}
	if method == "recipe.check" {
		snap, _, err := checkedTriggerRecipe(cfg.Space, args[0], catalog)
		return triggerActionPlan{recipe: snap}, err
	}
	if method == "recipe.run" {
		inputs, _ := cmd.Flags().GetStringArray("input")
		given, err := parseRecipeInputs(cmd, inputs, "")
		if err != nil {
			return empty, err
		}
		return planTriggerRecipe(cfg.Space, args[0], given, catalog)
	}
	if strings.HasPrefix(method, "box.") && strings.Contains(cmd.Use, " BOX") && len(args) > 0 {
		if err := validateAgentboxName(args[0]); err != nil {
			return empty, err
		}
		if method == "box.copy" {
			if err := validateAgentboxName(args[1]); err != nil {
				return empty, err
			}
		}
	}
	return empty, validateTriggerPaths(cfg.Space, flags, grants, method == "box.copy")
}

// triggerRecipeName is the recipe an action runs or checks, "" for none.
func triggerRecipeName(run trigger.Action) string {
	if run.Recipe != "" || len(run.Command) == 0 {
		return run.Recipe
	}
	cmd, err := parseTriggerCommand(run.Command)
	if err != nil {
		return ""
	}
	if method := commandMethod(cmd); method != "recipe.run" && method != "recipe.check" {
		return ""
	}
	return cmd.Flags().Arg(0)
}

func parseTriggerCommand(argv []string) (*cobra.Command, error) {
	root := newClientRootCmd()
	cmd, words, err := root.Find(argv)
	if err != nil {
		return nil, fmt.Errorf("use an ordinary same-space operator command: %w", err)
	}
	if !cmd.Runnable() {
		return nil, errors.New("choose a complete same-space operator command")
	}
	if err := cmd.ParseFlags(words); err != nil {
		return nil, err
	}
	return cmd, nil
}

// rebindTriggers carries explicit same-space flags to the new declaration's
// space. Target argv after -- retains its ordinary meaning.
func rebindTriggers(triggers trigger.List, source, destination string, remap func(string) string) (trigger.List, error) {
	if source == destination && remap == nil {
		return triggers, nil
	}
	out := slices.Clone(triggers)
	for i, entry := range out {
		if len(entry.Run.Command) == 0 {
			continue
		}
		cmd, err := parseTriggerCommand(entry.Run.Command)
		if err != nil {
			return nil, err
		}
		flags := controllerCommandFlags(cmd)
		changed := false
		for _, name := range []string{"space", "from-space"} {
			if source != destination && slices.Equal(flags[name], []string{source}) {
				flags[name] = []string{destination}
				changed = true
			}
		}
		if remap != nil {
			for i, path := range flags["workdir"] {
				if path == "" {
					continue
				}
				mapped := remap(path)
				flags["workdir"][i] = mapped
				changed = changed || mapped != path
			}
			for i, mount := range flags["mount"] {
				if strings.HasPrefix(mount, tmpfsMountPrefix) {
					continue // no host path to move
				}
				if path, rest, ok := strings.Cut(mount, ":"); ok {
					mapped := remap(path)
					flags["mount"][i] = mapped + ":" + rest
					changed = changed || mapped != path
				}
			}
		}
		if !changed {
			continue
		}
		req := controller.Request{ID: "trigger-validation", Method: commandMethod(cmd), Space: destination, Args: cmd.Flags().Args(), Dash: cmd.ArgsLenAtDash(), Flags: flags}
		argv, err := controllerCommandArgs(cmd.Root(), req)
		if err != nil {
			return nil, err
		}
		out[i].Run.Command = argv
	}
	return out, nil
}

func planTriggerRecipe(space, name string, inputs map[string]string, catalog triggerCatalog) (triggerActionPlan, error) {
	snap, r, err := checkedTriggerRecipe(space, name, catalog)
	if err != nil {
		return triggerActionPlan{}, err
	}
	if _, err := r.ResolveInputs(inputs); err != nil {
		return triggerActionPlan{}, fmt.Errorf("recipe %q: %w", name, err)
	}
	return triggerActionPlan{recipe: snap}, nil
}

func checkedTriggerRecipe(space, name string, catalog triggerCatalog) (recipe.Snapshot, *recipe.Recipe, error) {
	snap, err := catalog(space, name)
	if err != nil {
		return recipe.Snapshot{}, nil, err
	}
	r, err := snap.Parse()
	if err != nil {
		return recipe.Snapshot{}, nil, fmt.Errorf("recipe %q: %w", name, err)
	}
	if check := recipe.Check(r); !check.Valid() {
		return recipe.Snapshot{}, nil, fmt.Errorf("fix recipe %q: %s", name, strings.Join(check.Errors, "; "))
	}
	return snap, r, nil
}

// A trigger has no caller checkout, home or box mount aliases. Preserve the
// ordinary canonical host grants and leave omitted paths to space defaults.
func validateTriggerPaths(space string, flags map[string][]string, grants *spaceconfig.Config, copyMounts bool) error {
	var srcs []string
	for _, source := range flags["workdir"] {
		if source != "" {
			srcs = append(srcs, source)
		}
	}
	mounts := flags["mount"]
	if copyMounts {
		mounts = dropEmptySpecs(mounts)
	}
	for _, mount := range mounts {
		if strings.HasPrefix(mount, tmpfsMountPrefix) {
			continue // parsed in full below; it has no host source to grant
		}
		source, _, ok := strings.Cut(mount, ":")
		if !ok || source == "" {
			return errors.New("mount requires an absolute granted host source:target[:ro]")
		}
		srcs = append(srcs, source)
	}
	for _, source := range srcs {
		if !filepath.IsAbs(source) || source != filepath.Clean(source) {
			return fmt.Errorf("use an absolute canonical host source granted to space %s or omit the path", space)
		}
	}
	if _, err := parseMountFlags(mounts); err != nil {
		return err
	}
	if len(srcs) == 0 {
		return nil
	}
	if grants == nil {
		var err error
		grants, err = spaceconfig.Load(space)
		if err != nil {
			return err
		}
	}
	for _, source := range srcs {
		canonical, _, err := agentbox.CanonicalizeWorkdir(source)
		if err != nil {
			return err
		}
		if canonical != source {
			return fmt.Errorf("use an absolute canonical host source granted to space %s or omit the path", space)
		}
		if _, granted := grants.GrantFor(source); !granted {
			return fmt.Errorf("use an absolute canonical host source granted to space %s or omit the path", space)
		}
	}
	return nil
}
