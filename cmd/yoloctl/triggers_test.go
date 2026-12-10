package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/recipe"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/strictyaml"
	"github.com/leogr/yoloctl/internal/trigger"
)

func TestTriggerActionUsesParsedFlags(t *testing.T) {
	cfg := &agentbox.Config{Name: "source", Space: "work"}
	grant := canonicalTempDir(t)
	grants := &spaceconfig.Config{Mounts: []spaceconfig.Mount{{Source: grant, Writable: true}}}
	const inputRecipe = "version: 1\ninputs: {target: {required: true}, option: {default: safe}}\nsteps: [{stop: {outcome: ok}}]\n"
	lookup := func(_, name string) (recipe.Snapshot, error) {
		if name == "missing" {
			return recipe.Snapshot{}, errors.New("no recipe or screen set")
		}
		return recipe.Snapshot{Recipe: recipe.Item{Name: name, Raw: []byte(inputRecipe)}}, nil
	}
	for _, tc := range []struct{ raw, problem string }{
		{"[box, ls, --space=work]", ""},
		{"[box, exec, peer, --, printf, 'two words', --stdin, --workdir=~/not-a-flag]", ""},
		{"[box, recreate, peer]", ""},
		{"[chat, status, --space, work]", ""},
		{"[box, use, peer, screen]", ""},
		{"[box, use, peer, screen, --timeout=0s]", "timeout must"},
		{"[recipe, check, sample]", ""},
		{"[recipe, check, missing]", "no recipe"},
		{"[recipe, check]", "recipe check NAME"},
		{"[recipe, run, sample, peer, --input, 'target=two words']", ""},
		{"[recipe, run, sample, source, --input, target=x]", "RUNNING_PEER"},
		{"[recipe, run, sample, peer]", "required input"},
		{"[recipe, run, sample, peer, --input=wrong=x]", "is not declared"},
		{"[recipe, run, missing, peer]", "no recipe"},
		{"[recipe, run, --file, 'a b', peer]", "caller file"},
		{"[recipe, check, sample, --frames, screens.jsonl]", "caller file"},
		{"[recipe, run, sample, peer, --stdin=target]", "caller stdin"},
		{"[box, use, peer, text, --stdin]", "finite"},
		{"[box, edit, peer]", "box set"},
		{"[attach, peer]", "interactive"},
		{"[box, show, peer, --space, other]", "another space"},
		{"[box, ls, --all-spaces]", "all spaces"},
		{"[box, create, peer, --workdir=../outside]", "absolute canonical host source"},
		{"[box, copy, source, peer, --mount=~/outside:/data]", "absolute canonical host source"},
		{"[box, copy, source, peer, --mount=]", ""},
		{fmt.Sprintf("[box, copy, source, peer, %q]", "--mount="+grant+":/data:ro"), ""},
		{fmt.Sprintf("[box, copy, source, peer, %q]", "--mount="+grant+":relative"), "target"},
		{fmt.Sprintf("[box, copy, source, peer, %q]", "--mount="+grant+":/data:rw"), "invalid mode"},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			var err error
			cfg.Triggers, err = trigger.Parse("[{name: action, on: box.stopped, run: {command: " + tc.raw + "}}]")
			if err != nil {
				t.Fatal(err)
			}
			err = validateTriggerActions(cfg, lookup, grants)
			if tc.problem == "" && err != nil || tc.problem != "" && (err == nil || !strings.Contains(err.Error(), tc.problem)) {
				t.Fatalf("want %q, got %v", tc.problem, err)
			}
		})
	}
	cfg.Triggers, _ = trigger.Parse("[{name: action, on: box.started, run: {recipe: sample, inputs: {target: {from: box.name}}}}]")
	if err := validateTriggerActions(cfg, lookup, nil); err != nil {
		t.Fatal(err)
	}
}

func TestTriggerOnlySetKeepsRuntimeAndDeclarationIdentity(t *testing.T) {
	path := seedSetBox(t)
	calls := stubSetReconcile(t)
	list, err := trigger.Parse("[{name: check, on: box.started, run: {recipe: workdir-changes}}]")
	if err != nil {
		t.Fatal(err)
	}
	if err := runSet(t.Context(), io.Discard, "default", "coder", setOptions{Triggers: &list}); err != nil {
		t.Fatal(err)
	}
	saved, err := agentbox.Open(path)
	if err != nil || saved.ID == "" || !equalTriggers(saved.Triggers, list) {
		t.Fatalf("saved trigger and identity missing: %+v, %v", saved, err)
	}
	id := saved.ID
	var empty trigger.List
	if err := runSet(t.Context(), io.Discard, "default", "coder", setOptions{Triggers: &empty}); err != nil {
		t.Fatal(err)
	}
	saved, err = agentbox.Open(path)
	if err != nil || saved.ID != id || len(saved.Triggers) != 0 || len(*calls) != 0 {
		t.Fatalf("cleared trigger changed identity or reconciled: %+v, %v, %v", saved, err, *calls)
	}
}

func TestRebindTriggersPreservesTargetArgv(t *testing.T) {
	list, err := trigger.Parse("[{name: check, on: box.started, run: {command: [box, exec, --space=old, peer, --, echo, --space=old]}}]")
	if err != nil {
		t.Fatal(err)
	}
	rebound, err := rebindTriggers(list, "old", "new", nil)
	if err != nil {
		t.Fatal(err)
	}
	cmd, err := parseTriggerCommand(rebound[0].Run.Command)
	if err != nil {
		t.Fatal(err)
	}
	space, _ := cmd.Flags().GetString("space")
	args := cmd.Flags().Args()
	if space != "new" || args[2] != "--space=old" || cmd.ArgsLenAtDash() != 1 {
		t.Fatalf("rebound argv changed target parameters: %v", rebound)
	}
}

func TestTriggerNamedCatalogDistinguishesMissingItemAndMount(t *testing.T) {
	const name = "fixture"
	missing := filepath.Join(t.TempDir(), "absent")
	_, err := recipe.NamedSnapshot(missing, name, 64<<10)
	if !errors.Is(err, recipe.ErrCatalogUnavailable) {
		t.Fatalf("missing mount: %v", err)
	}
	_, err = recipe.NamedSnapshot(t.TempDir(), name, 64<<10)
	if err == nil || errors.Is(err, recipe.ErrCatalogUnavailable) || !strings.Contains(err.Error(), name) {
		t.Fatalf("reachable catalog without item: %v", err)
	}
	if _, err := recipe.NamedSnapshot(missing, "workdir-changes", 64<<10); err != nil {
		t.Fatalf("built-in needs no mount: %v", err)
	}
}

func TestTriggerImportNamesMissingRecipeAndScreen(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", "")
	t.Setenv("XDG_CONFIG_HOME", canonicalTempDir(t))
	cfg := &agentbox.Config{Name: "source", Space: "imported", Agent: "none", Account: "none",
		SchemaVersion: agentbox.SchemaVersion, Image: "img:1", Workdir: agentbox.NewEphemeralWorkdir("source")}
	var err error
	cfg.Triggers, err = trigger.Parse("[{name: inspect, on: box.started, run: {recipe: named-fixture}}]")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := strictyaml.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	probe := catalogProbe{Resolve: true, Boxes: map[string][]byte{cfg.Name: raw}}
	check := func(want string) {
		t.Helper()
		result := inspectImportCatalog(t.Context(), probe)
		problem := result.Boxes[cfg.Name].Problem
		if want != "" && (!strings.Contains(problem, want) || !strings.Contains(problem, "destination recipe catalog")) {
			t.Fatalf("want actionable remedy for %s, got %q", want, problem)
		}
		if want == "" && (problem != "" || len(result.Resolved[cfg.Name]) == 0) {
			t.Fatalf("recipe and screens should resolve: %+v", result.Boxes[cfg.Name])
		}
	}
	check("named-fixture")
	dir, err := recipe.Dir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "screens"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "named-fixture.yaml"),
		[]byte("version: 1\nscreens: {claude: sample}\nsteps: [{stop: {outcome: ok}}]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	check("screens/sample")
	if err := os.WriteFile(filepath.Join(dir, "screens", "sample.yaml"),
		[]byte("version: 1\nscreens: {ready: {line: 'ready', kind: free}}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	check("")
}
