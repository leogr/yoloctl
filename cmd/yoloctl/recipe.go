package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/recipe"
	"github.com/spf13/cobra"
)

// newRecipeCmd is the `recipe` catalog: ls / show / copy / edit / destroy over
// built-in and custom recipes and screen sets (screens/NAME), plus check. A
// recipe is a small program over one box (internal/recipe).
func newRecipeCmd() *cobra.Command {
	cmd := newCatalogCmd(recipeKind())
	cmd.Long = `Recipes are small programs over one box: key/value inputs (yours and the box's
metadata), steps that read a fresh screen or run a command in the box, tests,
repeats bounded by a number in the file, and key/value outputs. They are found
like features: built-ins, your own files under the yoloctl config directory
(recipes/NAME.yaml, screen sets in recipes/screens/NAME.yaml), or a file by
path. A custom item may not reuse a built-in name: copy it to a new name.`
	cmd.AddCommand(newRecipeCheckCmd(), newRecipeRunCmd())
	return cmd
}

func recipeKind() catalogKind {
	return catalogKind{
		name:         "recipe",
		short:        "Manage recipes (small programs over a box: built-in + custom)",
		builtinNames: func() ([]string, error) { return recipe.BuiltinNames(), nil },
		customNames:  recipe.CustomNames,
		isBuiltin:    recipe.IsBuiltin,
		exists:       recipe.Exists,
		validateName: recipe.ValidateName,
		writeShow: func(w io.Writer, name string) error {
			it, err := recipe.Lookup(name)
			if err != nil {
				return err
			}
			return writeRecipeShow(w, it)
		},
		writeShowJSON: func(w io.Writer, name string) error {
			it, err := recipe.Lookup(name)
			if err != nil {
				return err
			}
			out := struct {
				Name    string       `json:"name"`
				Source  string       `json:"source"`
				Path    string       `json:"path,omitempty"`
				Content string       `json:"content"`
				Check   *recipeCheck `json:"check,omitempty"`
			}{Name: it.Name, Source: string(it.Source), Path: it.Path, Content: string(it.Raw)}
			if !strings.HasPrefix(name, recipe.ScreensPrefix) {
				c := checkItem(it)
				out.Check = &c
			}
			enc := json.NewEncoder(w)
			enc.SetIndent("", "  ")
			return enc.Encode(out)
		},
		copy: func(src, newName string) error {
			if strings.HasPrefix(src, recipe.ScreensPrefix) != strings.HasPrefix(newName, recipe.ScreensPrefix) {
				return asUserError(errors.New("a screen set copies to screens/NAME, a recipe to NAME"))
			}
			it, err := recipe.Lookup(src)
			if err != nil {
				return err
			}
			p, err := recipe.CustomPath(newName)
			if err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
				return err
			}
			f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
			if err != nil {
				return err
			}
			if _, err := f.Write(it.Raw); err != nil {
				_ = f.Close()
				return err
			}
			return f.Close()
		},
		customPath: recipe.CustomPath,
		validateAfterEdit: func(name string) error {
			it, err := recipe.Lookup(name)
			if err != nil {
				return err
			}
			if strings.HasPrefix(name, recipe.ScreensPrefix) {
				s, err := recipe.ParseScreenSet(it.Raw)
				if err != nil {
					return err
				}
				return s.Validate()
			}
			c := checkItem(it)
			if !c.Valid {
				return errors.New(strings.Join(c.Errors, "; "))
			}
			return nil
		},
		deleteCustom: func(name string) error {
			p, err := recipe.CustomPath(name)
			if err != nil {
				return err
			}
			return os.Remove(p)
		},
		referrers: recipeReferrers,
	}
}

// recipeReferrers lists the custom recipes that use a custom screen set.
func recipeReferrers(_ *cobra.Command, name string, _ bool) ([]string, error) {
	set, ok := strings.CutPrefix(name, recipe.ScreensPrefix)
	if !ok {
		return nil, nil
	}
	names, err := recipe.CustomNames()
	if err != nil {
		return nil, err
	}
	var out []string
	for _, n := range names {
		if strings.HasPrefix(n, recipe.ScreensPrefix) {
			continue
		}
		it, err := recipe.Lookup(n)
		if err != nil {
			return nil, err
		}
		r, err := recipe.ParseRecipe(it.Raw)
		if err != nil {
			return []string{"recipe " + n + " (unreadable)"}, nil
		}
		for _, s := range r.Screens {
			if s == set {
				out = append(out, "recipe "+n)
				break
			}
		}
	}
	return out, nil
}

// recipeCheck is what `recipe check` reports.
type recipeCheck struct {
	Name             string            `json:"name"`
	Source           string            `json:"source"`
	Valid            bool              `json:"valid"`
	Errors           []string          `json:"errors,omitempty"`
	Screens          map[string]string `json:"screens,omitempty"`
	Agents           []recipeAgent     `json:"agents,omitempty"`
	Guards           []string          `json:"guards,omitempty"`
	AnswersQuestions bool              `json:"answers_questions"`
	Frames           []recipeFrame     `json:"frames,omitempty"`
}

// recipeFrame is one replayed frame for one agent.
type recipeFrame struct {
	Revision uint64   `json:"revision"`
	Agent    string   `json:"agent"`
	Screen   string   `json:"screen,omitempty"`
	Kind     string   `json:"kind,omitempty"`
	Matches  []string `json:"matches,omitempty"`
}

type recipeAgent struct {
	partial     bool
	Agent       string   `json:"agent"`
	Refused     []string `json:"refused,omitempty"`
	Sends       string   `json:"sends"`
	MaxKeys     int      `json:"max_keys"`     // most keys, texts and Enters in one run
	MaxCommands int      `json:"max_commands"` // most commands in one run
	// MaxBeyondRange: a maximum exceeded the reporting range; the max fields
	// then hold that range, never a smaller number.
	MaxBeyondRange       bool           `json:"max_beyond_range,omitempty"`
	Keys                 map[string]int `json:"keys,omitempty"` // every key any path can send, with its most per run
	Texts                map[string]int `json:"texts,omitempty"`
	Enters               int            `json:"enters,omitempty"`
	Commands             []string       `json:"commands,omitempty"`
	MissingKinds         []string       `json:"missing_kinds,omitempty"`
	IncidentalPanelClose string         `json:"incidental_panel_close,omitempty"`
	ConditionalInput     string         `json:"conditional_input,omitempty"`
}

func checkItem(it recipe.Item) recipeCheck {
	return checkParsedItem(it, recipe.ParseRecipe)
}

func checkParsedItem(it recipe.Item, parse func([]byte) (*recipe.Recipe, error)) recipeCheck {

	out := recipeCheck{Name: it.Name, Source: string(it.Source)}
	if it.Path != "" && it.Source == recipe.SourceFile {
		out.Source = it.Path
	}
	r, err := parse(it.Raw)
	if err != nil {
		out.Errors = []string{err.Error()}
		return out
	}
	rep := recipe.Check(r)
	out.Valid = rep.Valid()
	out.Errors = rep.Errors
	out.Screens = r.Screens
	out.Guards = rep.Guards
	out.AnswersQuestions = rep.AnswersQuestions
	for _, a := range rep.Agents {
		ra := recipeAgent{partial: a.Partial, Agent: a.Agent, Refused: a.Refused, Sends: a.Bound.Describe(), MaxKeys: a.Bound.KeyCount(), MaxCommands: a.Bound.CommandCount(), MaxBeyondRange: a.Bound.Beyond(), Keys: a.Bound.Keys, Texts: a.Bound.Texts, Enters: a.Bound.Enters, MissingKinds: a.MissingKinds}
		if it.Source == recipe.SourceBuiltin && (len(a.Refused) == 0 || a.Partial) {
			screens, found, err := r.ScreensFor(a.Agent)
			if err == nil && found {
				for _, name := range screens.Names() {
					screen, _ := screens.Get(name)
					if screen.CloseKey == "escape" {
						ra.IncidentalPanelClose = "One Escape per recognized informational panel appearance."
						ra.Sends = strings.Replace(ra.Sends, "at most ", "programmed maximum: ", 1)
						break
					}
				}
			}
			if it.Name == "new-session" && agentprofile.BuiltinRecipeAdapter(a.Agent) == agentprofile.RecipeHolderExtension {
				ra.ConditionalInput = "With --input interrupt=yes, one Escape if the original Pi conversation is working."
				ra.Sends = strings.Replace(ra.Sends, "at most ", "programmed maximum: ", 1)
			}
		}
		for c := range a.Bound.Commands {
			ra.Commands = append(ra.Commands, c)
		}
		sort.Strings(ra.Commands)
		if ra.Agent == "" {
			ra.Agent = "other"
		}
		out.Agents = append(out.Agents, ra)
	}
	return out
}

func writeRecipeCheck(w io.Writer, c recipeCheck) {
	status := "valid"
	if !c.Valid {
		status = "invalid"
	}
	head := fmt.Sprintf("%s: %s · %s", c.Name, status, c.Source)
	if len(c.Screens) > 0 {
		var sets []string
		for _, a := range sortedMapKeys(c.Screens) {
			sets = append(sets, a+"="+c.Screens[a])
		}
		head += " · screens " + strings.Join(sets, " ")
	}
	_, _ = fmt.Fprintln(w, head)
	for _, e := range c.Errors {
		_, _ = fmt.Fprintf(w, "  error: %s\n", e)
	}
	if !c.Valid {
		return
	}
	for _, a := range c.Agents {
		label := a.Agent
		if label == "other" {
			label = "other agents"
		}
		if len(a.Refused) > 0 {
			_, _ = fmt.Fprintf(w, "  %s: refused: %s\n", label, strings.Join(a.Refused, "; "))
			if !a.partial {
				continue
			}
		}
		_, _ = fmt.Fprintf(w, "  %s: %s\n", label, a.Sends)
		if a.IncidentalPanelClose != "" {
			_, _ = fmt.Fprintln(w, "    "+a.IncidentalPanelClose)
		}
		if a.ConditionalInput != "" {
			_, _ = fmt.Fprintln(w, "    "+a.ConditionalInput)
		}
		for _, cmd := range a.Commands {
			_, _ = fmt.Fprintf(w, "    %s\n", cmd)
		}
		if len(a.MissingKinds) > 0 && len(a.MissingKinds) < 4 {
			_, _ = fmt.Fprintf(w, "    its screen set has no %s screen\n", strings.Join(a.MissingKinds, ", no "))
		}
	}
	if len(c.Guards) > 0 {
		_, _ = fmt.Fprintf(w, "  guards: %s\n", strings.Join(c.Guards, "; "))
	}
	answers := "no"
	if c.AnswersQuestions {
		answers = "yes"
	}
	_, _ = fmt.Fprintf(w, "  answers questions: %s\n", answers)
}

func writeRecipeShow(w io.Writer, it recipe.Item) error {
	_, _ = fmt.Fprintf(w, "Name:   %s\nSource: %s\n", it.Name, it.Source)
	if it.Path != "" {
		_, _ = fmt.Fprintf(w, "Path:   %s\n", it.Path)
	}
	if !strings.HasPrefix(it.Name, recipe.ScreensPrefix) {
		_, _ = fmt.Fprintln(w)
		writeRecipeCheck(w, checkItem(it))
	}
	_, _ = fmt.Fprintln(w)
	_, err := w.Write(it.Raw)
	return err
}

func sortedMapKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func newRecipeCheckCmd() *cobra.Command {
	var file, framesPath string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "check [NAME]",
		Short: "Check a recipe: what it can send per agent, every command it can run, its guards",
		Long: `Checks a recipe without running it. For each agent it names, check prints the
most keys a run can send and every command line it can run, or why the recipe
is refused for that agent; then its guards, and whether it answers questions
(sends keys with no guard on a person's screen).

--frames FILE replays recorded box use replies (JSON lines, as written by
yoloctl box use … batch) and prints, per frame, the screen each agent's set
sees and every screen that matches.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if (file == "") == (len(args) == 0) {
				return asUserError(errors.New("name a recipe or pass --file PATH"))
			}
			var it recipe.Item
			parse := recipe.ParseRecipe
			var err error
			if file != "" {
				it, err = recipe.FromFile(file)
			} else {
				it, parse, err = namedCommandRecipe(cmd.Context(), args[0])
			}
			if err != nil {
				return asUserError(err)
			}
			if strings.HasPrefix(it.Name, recipe.ScreensPrefix) {
				return asUserError(errors.New("check takes a recipe; a screen set is checked with the recipes that use it"))
			}
			c := checkParsedItem(it, parse)
			if c.Valid && framesPath != "" {
				if c.Frames, err = replayRecipeFrames(it, framesPath); err != nil {
					return err
				}
			}
			if asJSON {
				// One JSON document, frames included: nothing else on stdout.
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent("", "  ")
				if err := enc.Encode(c); err != nil {
					return err
				}
			} else {
				writeRecipeCheck(cmd.OutOrStdout(), c)
				if framesPath != "" && c.Valid {
					writeRecipeFrames(cmd.OutOrStdout(), framesPath, c.Frames)
				}
			}
			if !c.Valid {
				return asUserError(fmt.Errorf("recipe %s is invalid", c.Name))
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&file, "file", "", "Check a recipe file by path instead of a catalog name")
	cmd.Flags().StringVar(&framesPath, "frames", "", "Replay recorded box use replies (JSON lines) and print the screens each frame matches")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Emit JSON instead of the human-readable report")
	return cmd
}

func replayRecipeFrames(it recipe.Item, path string) ([]recipeFrame, error) {
	r, err := recipe.ParseRecipe(it.Raw)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, asUserError(err)
	}
	defer func() { _ = f.Close() }()
	frames, err := recipe.ReadFrames(f)
	if err != nil {
		return nil, asUserError(fmt.Errorf("%s: %w", path, err))
	}
	agents := map[string]bool{}
	for a := range r.Screens {
		agents[a] = true
	}
	for a := range r.ExtraScreens {
		agents[a] = true
	}
	names := make([]string, 0, len(agents))
	for a := range agents {
		names = append(names, a)
	}
	sort.Strings(names)
	out := []recipeFrame{}
	for _, fr := range frames {
		for _, a := range names {
			scr, _, err := r.ScreensFor(a)
			if err != nil {
				return nil, err
			}
			shown, all, err := scr.Showing(fr, nil)
			if err != nil {
				return nil, err
			}
			rf := recipeFrame{Revision: fr.Revision, Agent: a, Screen: shown, Matches: all}
			if sc, ok := scr.Get(shown); ok {
				rf.Kind = sc.Kind
			}
			out = append(out, rf)
		}
	}
	return out, nil
}

func writeRecipeFrames(w io.Writer, path string, frames []recipeFrame) {
	revs := map[uint64]bool{}
	for _, f := range frames {
		revs[f.Revision] = true
	}
	_, _ = fmt.Fprintf(w, "\n%d frames from %s (input patterns as placeholders)\n", len(revs), path)
	for _, f := range frames {
		line := "no screen"
		if f.Screen != "" {
			line = f.Screen
			if f.Kind != "" {
				line += " (" + f.Kind + ")"
			}
			if len(f.Matches) > 1 {
				line += " · also " + strings.Join(f.Matches[1:], ", ")
			}
		}
		_, _ = fmt.Fprintf(w, "  rev %d · %s: %s\n", f.Revision, f.Agent, line)
	}
}
