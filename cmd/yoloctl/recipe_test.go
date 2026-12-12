package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
		!strings.Contains(out, "box restart") || !strings.Contains(out, "--new-session") {
		t.Fatalf("check new-session: %v\n%s", err, out)
	}
	out, _, err = execCmd(t, newRecipeCmd(), "", "ls")
	if err != nil || !strings.Contains(out, "new-session\t(built-in)") ||
		strings.Contains("\n"+out, "\nclear\t(built-in)") {
		t.Fatalf("recipe ls: %v\n%s", err, out)
	}
}
