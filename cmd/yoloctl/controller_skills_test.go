package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"

	"github.com/leogr/yoloctl/assets"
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
		"both": {boxskills.OperatorName, boxskills.TeamName}, "prompt": {"AGENTS.md"},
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
