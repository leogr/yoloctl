package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/leogr/yoloctl/assets"
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/boxrole"
	"github.com/leogr/yoloctl/internal/boxskills"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"golang.org/x/sys/unix"
)

var (
	prepareSessionPromptFn = prepareSessionPrompt
	prepareTeamLaunchFn    = agentbox.PrepareTeamLaunch
	refreshCodexTeamFn     = agentbox.RefreshCodexTeam
)

// Matches the temporary name allocated by safepath.WriteFile.
var promptWriteTemp = regexp.MustCompile(`^\.yoloctl-[0-9a-f]{32}\.tmp$`)

func prepareSessionPrompt(ctx context.Context, client *container.Client, cfg *agentbox.Config) (agentbox.TeamLaunch, error) {
	if !spaceenv.Native() || !cfg.HasAgent() {
		return agentbox.TeamLaunch{}, nil
	}
	if agentprofile.BuiltinTeamAdapter(cfg.Agent) == agentprofile.TeamNone {
		return agentbox.TeamLaunch{}, prepareAgentPrompt(ctx, client, boxskills.Root, cfg)
	}

	details, err := client.CheckExpectedRun(ctx, cfg.Name, "the session start")
	if err != nil {
		return agentbox.TeamLaunch{}, err
	}
	if details == nil {
		details, err = client.Inspect(ctx, cfg.Name)
		if err != nil {
			return agentbox.TeamLaunch{}, fmt.Errorf("read box %s before its session: %w", cfg.Name, err)
		}
	}
	return prepareInspectedTeamLaunch(ctx, client, cfg, details)
}

func prepareInspectedTeamLaunch(ctx context.Context, client *container.Client, cfg *agentbox.Config, details *container.Details) (agentbox.TeamLaunch, error) {
	team, err := prepareTeamLaunchFn(cfg, details)
	if err != nil {
		return agentbox.TeamLaunch{}, teamLaunchError(cfg.Space, err)
	}
	if team.Version == "" {
		legacy := *cfg
		if details.MountsObserved && !slices.ContainsFunc(details.Mounts, func(m container.DetailMount) bool {
			return m.Destination == boxskills.Skills && m.ReadOnly &&
				(m.Source == filepath.Join(boxskills.Root, "team") || m.Source == filepath.Join(boxskills.Root, "both"))
		}) {
			legacy.NoTeamSkill = true
		}
		return team, prepareAgentPrompt(ctx, client, boxskills.Root, &legacy)
	}
	warnSessionRole(cfg)
	if agentprofile.BuiltinTeamAdapter(cfg.Agent) == agentprofile.TeamCodex {
		if err := refreshCodexTeamFn(cfg, details); err != nil {
			return agentbox.TeamLaunch{}, teamLaunchError(cfg.Space, err)
		}
	}
	return team, nil
}

func teamLaunchError(space string, err error) error {
	var damaged *agentbox.TeamTextDamage
	if errors.As(err, &damaged) {
		if remedy := damagedProgramSetFn(space); remedy != nil {
			return remedy
		}
	}
	return err
}

func warnSessionRole(cfg *agentbox.Config) {
	if warning := agentbox.RoleReadWarning(cfg); warning != "" {
		cliWarn(logging.Session, "%s", warning)
	}
	if cfg.DefaultRole != nil {
		cliWarn(logging.Session, "box %s has a frozen role from %s that yoloctl no longer uses; choose one with yoloctl box set %s --space %s --role NAME-OR-PATH",
			cfg.Name, cfg.DefaultRole.Source, cfg.Name, cfg.Space)
	}
}

func prepareAgentPrompt(ctx context.Context, client *container.Client, root string, cfg *agentbox.Config) error {
	warnSessionRole(cfg)
	if err := retireSessionRolePrompt(ctx, client, root, cfg); err != nil {
		return fmt.Errorf("retire the old role prompt for box %s: %w", cfg.Name, err)
	}
	if err := publishBoxPrompt(root, cfg); err != nil {
		return fmt.Errorf("publish startup instructions for box %s at %s: %w", cfg.Name,
			filepath.Join(root, boxskills.PromptSet, cfg.Name, boxskills.PromptLeaf), err)
	}
	return nil
}

func retireSessionRolePrompt(ctx context.Context, client *container.Client, root string, cfg *agentbox.Config) error {
	// Assignment or clearing can remove the snapshot while a retained box
	// still has the old bind. The legacy directory only selects inspection.
	if cfg.DefaultRole == nil {
		if _, err := os.Lstat(filepath.Join(root, "roles", cfg.Name)); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
	}
	details, err := client.CheckExpectedRun(ctx, cfg.Name, "retiring the old role prompt")
	if err != nil {
		return err
	}
	if details == nil {
		details, err = client.Inspect(ctx, cfg.Name)
		if err != nil {
			return fmt.Errorf("inspect the mounted role: %w", err)
		}
	}
	return agentbox.RetireLegacyRolePrompt(root, cfg, details)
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
	folder := boxrole.Folder(cfg.Role)
	builtinRole := folder == boxrole.BuiltinRoot || strings.HasPrefix(folder, boxrole.BuiltinRoot+"/")
	if folder != "" && (!cfg.NoTeamSkill || !builtinRole) {
		roleFile := path.Join(folder, boxrole.FileName)
		body = fmt.Appendf(body, "\nYour role: read %s completely and follow it, at the same moments. It gives you instructions; what you can access still comes from this box's grants.\n", roleCodeSpan(roleFile))
	}
	return safepath.WriteFile(dir, boxskills.PromptLeaf, body, 0o644)
}

// Use a delimiter longer than any run of backticks in a literal role path.
func roleCodeSpan(roleFile string) string {
	fence := "`"
	for strings.Contains(roleFile, fence) {
		fence += "`"
	}
	if len(fence) != 1 {
		roleFile = " " + roleFile + " "
	}
	return fence + roleFile + fence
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
