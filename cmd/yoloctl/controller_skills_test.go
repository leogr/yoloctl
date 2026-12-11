package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"

	"github.com/leogr/yoloctl/assets"
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxrole"
	"github.com/leogr/yoloctl/internal/boxskills"
)

func TestPublishBoxSkillsKeepsMountedDirectories(t *testing.T) {
	root := filepath.Join(t.TempDir(), "box-skills")
	for _, set := range []string{"operator", "both"} {
		old := filepath.Join(root, set, "yolo-box-operator")
		if err := os.MkdirAll(old, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(old, "SKILL.md"), []byte("old operator skill"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := publishBoxSkills(root); err != nil {
		t.Fatal(err)
	}
	for folder, want := range map[string][]string{
		"none": {}, "team": {boxskills.TeamName}, "operator": {boxskills.OperatorName},
		"both": {boxskills.OperatorName, boxskills.TeamName}, "prompt": {},
	} {
		entries, err := os.ReadDir(filepath.Join(root, folder))
		if err != nil {
			t.Fatal(err)
		}
		got := make([]string, 0, len(entries))
		for _, entry := range entries {
			got = append(got, entry.Name())
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s contains %v, want %v", folder, got, want)
		}
	}
	for _, set := range []string{"operator", "both"} {
		page := filepath.Join(root, set, "yolo-space-operator", "SKILL.md")
		got, err := os.ReadFile(page)
		if err != nil || !strings.Contains(string(got), "\nname: yolo-space-operator\n") || string(got) != assets.BoxOperatorSkill {
			t.Fatalf("%s lacks the embedded renamed operator skill: %v", set, err)
		}
	}
	folder := filepath.Join(root, "both")
	before, err := os.Stat(folder)
	if err != nil {
		t.Fatal(err)
	}
	page := filepath.Join(folder, boxskills.TeamName, "references", "team.md")
	if err := os.WriteFile(page, []byte("old page"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := publishBoxSkills(root); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(folder)
	if err != nil || !os.SameFile(before, after) {
		t.Fatalf("mount source replaced: %v", err)
	}
	want, err := assets.BoxTeamSkill.ReadFile("team/yolo-team/references/team.md")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(page); err != nil || string(got) != string(want) {
		t.Fatalf("page was not replaced from the embedded text: %v", err)
	}
}

func TestPublishBoxSkillsRefusesLinkedSet(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "team")); err != nil {
		t.Fatal(err)
	}
	if err := publishBoxSkills(root); err == nil {
		t.Fatal("published skills through a symlink")
	}
	if files, err := os.ReadDir(outside); err != nil || len(files) != 0 {
		t.Fatalf("outside directory changed: %v, %v", files, err)
	}
}

// The controller runs with umask 077; the box user must still traverse every
// published folder, including one an earlier build left at 0700.
func TestPublishBoxSkillsLeavesFoldersReadableUnderControllerUmask(t *testing.T) {
	root := filepath.Join(t.TempDir(), "box-skills")
	if err := os.MkdirAll(filepath.Join(root, "prompt"), 0o700); err != nil {
		t.Fatal(err)
	}
	old := syscall.Umask(0o077)
	defer syscall.Umask(old)
	if err := publishBoxSkills(root); err != nil {
		t.Fatal(err)
	}
	if err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Mode().Perm() != 0o755 {
			t.Errorf("%s has mode %v, want 0755", path, info.Mode().Perm())
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestPerBoxPromptPublication(t *testing.T) {
	root := t.TempDir()
	parent := filepath.Join(root, boxskills.PromptSet)
	legacy := filepath.Join(parent, boxskills.PromptLeaf)
	if err := os.Mkdir(parent, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacy, []byte("legacy"), 0o644); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(parent)
	if err != nil {
		t.Fatal(err)
	}
	previous := syscall.Umask(0o077)
	defer syscall.Umask(previous)
	if err := publishBoxSkills(root); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(legacy); !os.IsNotExist(err) {
		t.Fatalf("shared prompt survived startup: %v", err)
	}
	common, err := assets.BoxTeamSkill.ReadFile("team/default-prompt/AGENTS.md")
	if err != nil {
		t.Fatal(err)
	}
	withRole := &agentbox.Config{Name: "AGENTS.md", Agent: "codex", Account: "shared", DefaultRole: &boxrole.Snapshot{}}
	plain := &agentbox.Config{Name: "other", Agent: withRole.Agent, Account: withRole.Account}
	publish := func(cfg *agentbox.Config) {
		t.Helper()
		if err := publishBoxPrompt(root, cfg); err != nil {
			t.Fatal(err)
		}
	}
	check := func(cfg *agentbox.Config, want string) {
		t.Helper()
		dir := filepath.Join(parent, cfg.Name)
		leaf := filepath.Join(dir, boxskills.PromptLeaf)
		for path, mode := range map[string]os.FileMode{dir: 0o755, leaf: 0o644} {
			info, err := os.Stat(path)
			if err != nil || info.Mode().Perm() != mode {
				t.Fatalf("%s: expected mode %o, got %v (%v)", path, mode, info, err)
			}
		}
		text, err := os.ReadFile(leaf)
		if err != nil || string(text) != want {
			t.Fatalf("%s: got %q, %v", leaf, text, err)
		}
	}
	roleLine := "\nYour role: read `/usr/local/share/yoloctl/role/role.md` completely and follow it, at the same moments. It gives you instructions; what you can access still comes from this box's grants.\n"
	publish(withRole)
	publish(plain)
	if err := publishBoxSkills(root); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(parent)
	if err != nil || !os.SameFile(before, after) {
		t.Fatalf("prompt mount source replaced: %v", err)
	}
	check(withRole, string(common)+roleLine)
	check(plain, string(common))
	withRole.NoDefaultPrompt = true
	publish(withRole)
	publish(withRole)
	if _, err := os.Lstat(legacy); !os.IsNotExist(err) {
		t.Fatalf("opt-out kept a prompt: %v", err)
	}
	check(plain, string(common))
	if err := removeBoxPrompt(root, plain.Name); err != nil {
		t.Fatal(err)
	}
	plain.DefaultRole = withRole.DefaultRole
	publish(plain)
	check(plain, string(common)+roleLine)
}

func TestRetireBoxPromptAfterInterruptedWrite(t *testing.T) {
	root := t.TempDir()
	parent := filepath.Join(root, boxskills.PromptSet)
	if err := os.Mkdir(parent, 0o755); err != nil {
		t.Fatal(err)
	}
	neighbor := &agentbox.Config{Name: "other", Agent: "codex"}
	if err := publishBoxPrompt(root, neighbor); err != nil {
		t.Fatal(err)
	}
	neighborFile := filepath.Join(parent, neighbor.Name, boxskills.PromptLeaf)
	want, err := os.ReadFile(neighborFile)
	if err != nil {
		t.Fatal(err)
	}

	for _, retire := range []struct {
		name string
		run  func(*agentbox.Config) error
	}{
		{"opt-out", func(c *agentbox.Config) error {
			c.NoDefaultPrompt = true
			return publishBoxPrompt(root, c)
		}},
		{"destroy", func(c *agentbox.Config) error { return removeBoxPrompt(root, c.Name) }},
	} {
		for _, state := range []struct {
			name      string
			published bool
		}{{"first-write", false}, {"replacement", true}} {
			t.Run(retire.name+"/"+state.name, func(t *testing.T) {
				cfg := &agentbox.Config{Name: "coder", Agent: "codex"}
				dir := filepath.Join(parent, cfg.Name)
				if state.published {
					if err := publishBoxPrompt(root, cfg); err != nil {
						t.Fatal(err)
					}
				} else if err := os.Mkdir(dir, 0o755); err != nil {
					t.Fatal(err)
				}
				temp := filepath.Join(dir, ".yoloctl-0123456789abcdef0123456789abcdef.tmp")
				if err := os.WriteFile(temp, []byte("partial"), 0o600); err != nil {
					t.Fatal(err)
				}
				for range 2 {
					if err := retire.run(cfg); err != nil {
						t.Fatal(err)
					}
				}
				if _, err := os.Lstat(dir); !os.IsNotExist(err) {
					t.Fatalf("retirement left a prompt directory: %v", err)
				}
				if data, err := os.ReadFile(neighborFile); err != nil || string(data) != string(want) {
					t.Fatalf("neighbor prompt changed: %q, %v", data, err)
				}
			})
		}
	}
}
