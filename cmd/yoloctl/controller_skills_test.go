package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/leogr/yoloctl/internal/boxskills"
)

func TestPublishBoxSkillsKeepsMountedDirectories(t *testing.T) {
	root := t.TempDir()
	for _, legacy := range []string{"none", "both", "operator", "team", "prompt"} {
		if err := os.Mkdir(filepath.Join(root, legacy), 0755); err != nil {
			t.Fatal(err)
		}
	}
	sets := map[string][]string{
		"box":               {boxskills.BoxName},
		"box-team":          {boxskills.BoxName, boxskills.TeamName},
		"box-operator":      {boxskills.BoxName, boxskills.OperatorName},
		"box-team-operator": {boxskills.BoxName, boxskills.OperatorName, boxskills.TeamName},
		"operator":          {boxskills.OperatorName},
	}
	prior := map[string]os.FileInfo{}
	for range 2 {
		if err := publishBoxSkills(root); err != nil {
			t.Fatal(err)
		}
		for name, want := range sets {
			dir := filepath.Join(root, "sets", name)
			info, err := os.Stat(dir)
			if err != nil || info.Mode().Perm() != 0755 || prior[name] != nil && !os.SameFile(info, prior[name]) {
				t.Fatalf("set %s: %v %v", name, info, err)
			}
			prior[name] = info
			entries, err := os.ReadDir(dir)
			if err != nil || len(entries) != len(want) {
				t.Fatalf("set %s entries: %v %v", name, entries, err)
			}
			for _, page := range want {
				if data, err := os.ReadFile(filepath.Join(dir, page, "SKILL.md")); err != nil || len(data) == 0 {
					t.Fatalf("%s/%s: %v", name, page, err)
				}
			}
			if slices.Contains(want, boxskills.TeamName) {
				for _, page := range []string{"chat", "team", "setup", "workflow", "stage", "coordinator"} {
					if _, err := os.Stat(filepath.Join(dir, boxskills.TeamName, "references", page+".md")); err != nil {
						t.Fatal(err)
					}
				}
			}
		}
		for _, legacy := range []string{"none", "both", "operator", "team", "prompt"} {
			if entries, err := os.ReadDir(filepath.Join(root, legacy)); err != nil || len(entries) != 0 {
				t.Fatalf("legacy %s changed: %v %v", legacy, entries, err)
			}
		}
	}
}

func TestPublishBoxSkillsRefusesLinkedSet(t *testing.T) {
	root := t.TempDir()
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "sets")); err != nil {
		t.Fatal(err)
	}
	if err := publishBoxSkills(root); err == nil {
		t.Fatal("followed linked set")
	}
}
