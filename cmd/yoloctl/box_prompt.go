package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"

	"github.com/leogr/yoloctl/assets"
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxrole"
	"github.com/leogr/yoloctl/internal/boxskills"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"golang.org/x/sys/unix"
)

var prepareSessionPromptFn = prepareSessionPrompt

// Matches the temporary name allocated by safepath.WriteFile.
var promptWriteTemp = regexp.MustCompile(`^\.yoloctl-[0-9a-f]{32}\.tmp$`)

func prepareSessionPrompt(ctx context.Context, client *container.Client, cfg *agentbox.Config) error {
	if !spaceenv.Native() || !cfg.HasAgent() {
		return nil
	}
	if cfg.DefaultRole != nil {
		details, err := client.CheckExpectedRun(ctx, cfg.Name, "retiring the old role prompt")
		if err != nil {
			return err
		}
		if details == nil {
			details, err = client.Inspect(ctx, cfg.Name)
			if err != nil {
				return fmt.Errorf("inspect the mounted role for box %s: %w", cfg.Name, err)
			}
		}
		if err := agentbox.RetireLegacyRolePrompt(boxskills.Root, cfg, details); err != nil {
			return fmt.Errorf("retire the old role prompt for box %s: %w", cfg.Name, err)
		}
	}
	if err := publishBoxPrompt(boxskills.Root, cfg); err != nil {
		return fmt.Errorf("publish startup instructions for box %s at %s: %w", cfg.Name,
			filepath.Join(boxskills.Root, boxskills.PromptSet, cfg.Name, boxskills.PromptLeaf), err)
	}
	return nil
}

func publishBoxPrompt(root string, cfg *agentbox.Config) error {
	if cfg.NoDefaultPrompt {
		return removeBoxPrompt(root, cfg.Name)
	}
	parent := filepath.Join(root, boxskills.PromptSet)
	if err := checkBoxSkillDirectory(parent); err != nil {
		return err
	}
	dir := filepath.Join(parent, cfg.Name)
	if err := ensureBoxSkillDirectory(dir); err != nil {
		return err
	}
	if _, err := existingBoxPromptFile(filepath.Join(dir, boxskills.PromptLeaf)); err != nil {
		return err
	}
	body, err := assets.BoxTeamSkill.ReadFile("team/default-prompt/AGENTS.md")
	if err != nil {
		return err
	}
	if cfg.DefaultRole != nil {
		body = fmt.Appendf(body, "\nYour role: read `%s/%s` completely and follow it, at the same moments. It gives you instructions; what you can access still comes from this box's grants.\n",
			boxskills.Role, boxrole.FileName)
	}
	return safepath.WriteFile(dir, boxskills.PromptLeaf, body, 0o644)
}

// removeBoxPrompt retires this box's publication and any interrupted writes.
// The parent stays bound.
func removeBoxPrompt(root, box string) error {
	parent := filepath.Join(root, boxskills.PromptSet)
	dir := filepath.Join(parent, box)
	for _, path := range []string{parent, dir} {
		if err := checkBoxSkillDirectory(path); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, file := range files {
		name := file.Name()
		if name != boxskills.PromptLeaf && !promptWriteTemp.MatchString(name) {
			continue
		}
		present, err := existingBoxPromptFile(filepath.Join(dir, name))
		if err != nil {
			return err
		}
		if !present {
			continue
		}
		if err := safepath.RemoveFile(dir, name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	if err := os.Remove(dir); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func existingBoxPromptFile(path string) (bool, error) {
	var st unix.Stat_t
	if err := unix.Lstat(path, &st); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, &os.PathError{Op: "lstat", Path: path, Err: err}
	}
	return true, checkBoxPromptFile(path, st)
}

func checkBoxPromptFile(path string, st unix.Stat_t) error {
	if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Uid != uint32(os.Geteuid()) {
		return fmt.Errorf("unsafe box skills file: %s", path)
	}
	return nil
}
