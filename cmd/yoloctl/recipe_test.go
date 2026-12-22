package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/recipe"
)

// `recipe check` prints what a recipe can send per agent, its commands and
// guards; a built-in cannot be edited and is customised by copying.
func TestRecipeCatalogAndCheck(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	out, _, err := execCmd(t, newRecipeCmd(), "", "check", "quota")
	if err != nil {
		t.Fatalf("check quota: %v", err)
	}
	for _, want := range []string{
		"quota: valid · built-in · screens claude=claude codex=codex",
		`claude: programmed maximum: 3 keys (escape, text "/usage", enter)`,
		`codex: programmed maximum: 2 keys (text "/status", enter)`,
		"other agents: nothing",
		"answers questions: no",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("check quota missing %q:\n%s", want, out)
		}
	}
	out, _, err = execCmd(t, newRecipeCmd(), "", "check", "workdir-changes")
	if err != nil || !strings.Contains(out, "git -C ${box.workdir} status --porcelain=v2 --branch") {
		t.Errorf("check prints the command lines: %v\n%s", err, out)
	}
	if _, _, err := execCmd(t, newRecipeCmd(), "", "edit", "quota"); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Errorf("edit a built-in: %v", err)
	}
	if _, _, err := execCmd(t, newRecipeCmd(), "", "copy", "quota", "my-quota"); err != nil {
		t.Fatalf("copy: %v", err)
	}
	if _, _, err := execCmd(t, newRecipeCmd(), "", "copy", "screens/claude", "my-claude"); err == nil {
		t.Error("a screen set copied to a recipe name")
	}
	if _, _, err := execCmd(t, newRecipeCmd(), "", "copy", "screens/claude", "screens/my-claude"); err != nil {
		t.Fatalf("copy screen set: %v", err)
	}
	out, _, err = execCmd(t, newRecipeCmd(), "", "ls")
	if err != nil || !strings.Contains(out, "my-quota\t(custom)") || !strings.Contains(out, "screens/my-claude\t(custom)") {
		t.Errorf("ls: %v\n%s", err, out)
	}
	if _, _, err := execCmd(t, newRecipeCmd(), "", "check", "my-quota"); err != nil {
		t.Errorf("check the copy: %v", err)
	}
}

// An invalid file is reported with its line before anything runs, and
// --frames replays recorded screens.
func TestRecipeCheckFileAndFrames(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	bad := filepath.Join(t.TempDir(), "bad.yaml")
	if err := os.WriteFile(bad, []byte("version: 1\nscreens: {claude: claude}\nsteps:\n  - wait: {for: [usage_pannel]}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, _, err := execCmd(t, newRecipeCmd(), "", "check", "--file", bad)
	if err != nil {
		t.Fatalf("a recipe refused for one agent is still a valid file: %v", err)
	}
	if !strings.Contains(out, `claude: refused: line 4: screen "usage_pannel" is not defined for claude`) {
		t.Errorf("refusal missing:\n%s", out)
	}
	if err := os.WriteFile(bad, []byte("version: 1\nsteps:\n  - wiat: {for: [x]}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := execCmd(t, newRecipeCmd(), "", "check", "--file", bad); err == nil {
		t.Error("an unknown step field passed")
	}
	frames := filepath.Join("..", "..", "internal", "recipe", "testdata", "codex-status.jsonl")
	out, _, err = execCmd(t, newRecipeCmd(), "", "check", "quota", "--frames", frames)
	if err != nil || !strings.Contains(out, "rev 104 · codex: prompt_while_working (free) · also working") {
		t.Errorf("frames: %v\n%s", err, out)
	}
}

// --json with --frames is one JSON document with the frames in it.
func TestRecipeCheckJSONWithFrames(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	frames := filepath.Join("..", "..", "internal", "recipe", "testdata", "codex-status.jsonl")
	out, _, err := execCmd(t, newRecipeCmd(), "", "check", "quota", "--frames", frames, "--json")
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(strings.NewReader(out))
	var got recipeCheck
	if err := dec.Decode(&got); err != nil {
		t.Fatal(err)
	}
	if dec.More() {
		t.Fatalf("extra output after the JSON document:\n%s", out)
	}
	found := false
	for _, f := range got.Frames {
		if f.Revision == 104 && f.Agent == "codex" && f.Screen == "prompt_while_working" {
			found = true
		}
	}
	if !found {
		t.Errorf("frames %+v", got.Frames)
	}
}

func TestNewSessionRecipeNameAndRestartCheck(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	out, _, err := execCmd(t, newRecipeCmd(), "", "check", "new-session")
	if err != nil || !strings.Contains(out, "new-session: valid · built-in") ||
		!strings.Contains(out, "box restart") || !strings.Contains(out, "--agent-session=new") {
		t.Fatalf("check new-session: %v\n%s", err, out)
	}
	out, _, err = execCmd(t, newRecipeCmd(), "", "ls")
	if err != nil || !strings.Contains(out, "new-session\t(built-in)") ||
		strings.Contains("\n"+out, "\nclear\t(built-in)") {
		t.Fatalf("recipe ls: %v\n%s", err, out)
	}
}

// Both a built-in profile and a copy can use the Claude screens. A
// refusal for one must not hide a possible command or answer from the other.
func TestRecipeProfilePreview(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	const cmd = "{exec: {run: [pwd]}}"
	const keys = cmd + ", {key: {name: escape, on: question}}"
	const bad = "{exec: {run: [hidden]}}, {wait: {for: [unknown_screen]}}"
	const guard = "guards: [{if: {any_kind: person}, stop: {outcome: needs_human}}]\n"
	for _, tc := range []struct {
		name, then, otherwise, guards string
		command, key, answers         bool
	}{
		{"original", keys, bad, "", true, true, true},
		{"copy", bad, keys, "", true, true, true},
		{"guard", bad, keys, guard, true, true, false},
		{"guard during wait", keys, bad, strings.Replace(guard, "person}", "person, while: wait}", 1), true, true, true},
		{"command", bad, cmd, "", true, false, false},
		{"all refused", bad, keys + ", " + bad, "", false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := fmt.Sprintf(`version: 1
screens: {claude: claude}
%ssteps:
  - if: {box: {agent: claude}}
    then: [%s]
    else: [%s]
  - stop: {outcome: ok}
`, tc.guards, tc.then, tc.otherwise)
			c, previews := recipePreviews(t, src)
			for _, out := range previews {
				if !strings.Contains(out, "claude: refused:") || !strings.Contains(out, "unknown_screen") ||
					strings.Contains(out, "hidden") || strings.Contains(out, "\n    pwd\n") != tc.command ||
					strings.Contains(out, "escape") != tc.key || strings.Contains(out, "answers questions: yes") != tc.answers {
					t.Errorf("wrong preview:\n%s", out)
				}
			}
			if !c.Valid || c.AnswersQuestions != tc.answers || len(c.Agents) == 0 || c.Agents[0].Agent != "claude" || len(c.Agents[0].Refused) == 0 {
				t.Errorf("JSON: %+v", c)
				return
			}
			a := c.Agents[0]
			wantKeys := 0
			if tc.key {
				wantKeys = 1
			}
			var wantCommands []string
			if tc.command {
				wantCommands = []string{"pwd"}
			}
			if a.MaxCommands != len(wantCommands) || !slices.Equal(a.Commands, wantCommands) || a.MaxKeys != wantKeys || a.Keys["escape"] != wantKeys {
				t.Errorf("bounds: %+v", a)
			}
		})
	}
}

// A run keeps its profile between conditions. The first else cannot
// reach the second then when both conditions test that same name.
func TestRecipeFixedProfilePreview(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, tc := range []struct {
		name, steps string
		missing     []string
	}{
		{"no refusal", `
  - if: {box: {agent: claude}}
    then: [{stop: {outcome: ok}}]
  - if: {box: {agent: claude}}
    then: [{exec: {run: [pwd]}}, {key: {name: escape, on: question}}]
  - stop: {outcome: ok}
`, nil},
		{"all refused", `
  - if: {box: {agent: claude}}
    then: [{wait: {for: [original_missing]}}, {stop: {outcome: ok}}]
  - if: {box: {agent: claude}}
    then: [{exec: {run: [pwd]}}, {wait: {for: [unreachable]}}]
    else: [{wait: {for: [copy_missing]}}]
`, []string{"original_missing", "copy_missing"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := "version: 1\nscreens: {claude: claude}\nsteps:" + tc.steps
			c, previews := recipePreviews(t, src)
			if !c.Valid || len(c.Agents) == 0 || c.Agents[0].Agent != "claude" {
				t.Fatalf("JSON: %+v", c)
			}
			a := c.Agents[0]
			if c.AnswersQuestions || a.MaxKeys != 0 || a.MaxCommands != 0 || len(a.Commands) != 0 || len(a.Keys) != 0 || len(a.Refused) != len(tc.missing) {
				t.Errorf("impossible action or refusal in JSON: %+v", c)
			}
			for _, out := range previews {
				if strings.Count(out, "\n  claude: ") != 1 || strings.Contains(out, "unreachable") || strings.Contains(out, "\n    pwd\n") || strings.Contains(out, "escape") || !strings.Contains(out, "answers questions: no") {
					t.Errorf("wrong preview:\n%s", out)
				}
				for _, name := range tc.missing {
					if !strings.Contains(out, name) || !strings.Contains(strings.Join(a.Refused, " "), name) {
						t.Errorf("missing refusal %q in %v or preview:\n%s", name, a.Refused, out)
					}
				}
			}
		})
	}
}

func recipePreviews(t *testing.T, src string) (recipeCheck, []string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "example.yaml")
	if err := os.WriteFile(path, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	check := func(args ...string) string {
		t.Helper()
		out, _, err := execCmd(t, newRecipeCmd(), "", append([]string{"check", "--file", path}, args...)...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	var show strings.Builder
	if err := writeRecipeShow(&show, recipe.Item{Name: "example", Source: recipe.SourceCustom, Raw: []byte(src)}); err != nil {
		t.Fatal(err)
	}
	var c recipeCheck
	if err := json.Unmarshal([]byte(check("--json")), &c); err != nil {
		t.Fatal(err)
	}
	return c, []string{check(), strings.TrimSuffix(show.String(), src)}
}

func TestRecipeUntilProfilePreview(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, profile := range []string{"my-claude", "claude"} {
		t.Run(profile, func(t *testing.T) {
			c, previews := recipePreviews(t, fmt.Sprintf(`version: 1
screens: {claude: claude}
steps:
  - if: {box: {agent: claude}}
    then: [{stop: {outcome: ok}}]
  - repeat:
      max: 1
      until: {box: {agent: %s}}
      steps: [{wait: {for: [other_prompt]}}, {stop: {outcome: ok}}]
  - exec: {run: [pwd]}
  - stop: {outcome: ok}
`, profile))
			if !c.Valid || len(c.Agents) == 0 || c.Agents[0].Agent != "claude" {
				t.Fatalf("check: %+v", c)
			}
			var commands []string
			if profile == "my-claude" {
				commands = []string{"pwd"}
			}
			a := c.Agents[0]
			if a.MaxCommands != len(commands) || !slices.Equal(a.Commands, commands) || len(a.Refused) != 1 || !strings.Contains(a.Refused[0], "other_prompt") {
				t.Errorf("JSON: %+v", a)
			}
			for _, out := range previews {
				if !strings.Contains(out, "other_prompt") || strings.Contains(out, "\n    pwd\n") != (len(commands) > 0) {
					t.Errorf("wrong preview:\n%s", out)
				}
			}
		})
	}
}
