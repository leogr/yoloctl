package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/leogr/yoloctl/assets"
	"github.com/leogr/yoloctl/internal/boxskills"
	"github.com/leogr/yoloctl/internal/safepath"
	"golang.org/x/sys/unix"
)

// publishBoxSkills updates files inside the existing mount sources. Replacing
// a source directory would leave running boxes looking at the old directory.
func publishBoxSkills(root string) error {
	if err := ensureBoxSkillDirectory(root); err != nil {
		return err
	}
	team, err := fs.Sub(assets.BoxTeamSkill, "team/"+boxskills.TeamName)
	if err != nil {
		return err
	}
	for _, set := range []struct{ team, operator bool }{
		{}, {team: true}, {operator: true}, {team: true, operator: true},
	} {
		folder := filepath.Join(root, boxskills.Set(set.team, set.operator))
		if err := ensureBoxSkillDirectory(folder); err != nil {
			return err
		}
		if set.team {
			dest := filepath.Join(folder, boxskills.TeamName)
			if err := fs.WalkDir(team, ".", func(rel string, d fs.DirEntry, walkErr error) error {
				if walkErr != nil {
					return walkErr
				}
				if d.IsDir() {
					return ensureBoxSkillDirectory(filepath.Join(dest, rel))
				}
				body, err := fs.ReadFile(team, rel)
				if err != nil {
					return err
				}
				return safepath.WriteFile(dest, rel, body, 0o644)
			}); err != nil {
				return err
			}
		}
		if set.operator {
			dest := filepath.Join(folder, boxskills.OperatorName)
			if err := ensureBoxSkillDirectory(dest); err != nil {
				return err
			}
			if err := safepath.WriteFile(dest, "SKILL.md", []byte(assets.BoxOperatorSkill), 0o644); err != nil {
				return err
			}
			if err := retireBoxOperatorSkill(folder); err != nil {
				return err
			}
		}
	}
	dest := filepath.Join(root, boxskills.PromptSet)
	if err := ensureBoxSkillDirectory(dest); err != nil {
		return err
	}
	return retireSharedBoxPrompt(dest)
}

func retireSharedBoxPrompt(dir string) error {
	legacy := filepath.Join(dir, boxskills.PromptLeaf)
	var st unix.Stat_t
	if err := unix.Lstat(legacy, &st); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return &os.PathError{Op: "lstat", Path: legacy, Err: err}
	}
	if st.Mode&unix.S_IFMT == unix.S_IFDIR {
		// AGENTS.md is also a valid box name. Keep that box's directory.
		return checkBoxSkillDirectory(legacy)
	}
	if err := checkBoxPromptFile(legacy, st); err != nil {
		return err
	}
	return safepath.RemoveFile(dir, boxskills.PromptLeaf)
}

func ensureBoxSkillDirectory(path string) error {
	if err := os.Mkdir(path, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	if err := checkBoxSkillDirectory(path); err != nil {
		return err
	}
	// The controller's umask 077 would leave a new directory, or one an earlier
	// build created, unreadable by the box user. Set the mode explicitly.
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(fd) }()
	return unix.Fchmod(fd, 0o755)
}

func checkBoxSkillDirectory(path string) error {
	var st unix.Stat_t
	if err := unix.Lstat(path, &st); err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Uid != uint32(os.Geteuid()) || st.Mode&0o022 != 0 {
		return fmt.Errorf("unsafe box skills directory: %s", path)
	}
	return nil
}

// Remove the previous publication without replacing the mounted skill set.
func retireBoxOperatorSkill(folder string) error {
	old := filepath.Join(folder, "yolo-box-operator")
	if err := checkBoxSkillDirectory(old); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	page := filepath.Join(old, "SKILL.md")
	if err := unix.Unlink(page); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return &os.PathError{Op: "unlink", Path: page, Err: err}
	}
	return os.Remove(old)
}
