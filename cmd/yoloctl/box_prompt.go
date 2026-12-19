package main

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/spaceenv"
)

var (
	prepareSessionPromptFn = prepareSessionPrompt
	preparePromptLaunchFn  = agentbox.PreparePromptLaunch
	refreshCodexTeamFn     = agentbox.RefreshCodexTeam
)

func prepareSessionPrompt(ctx context.Context, client *container.Client, cfg *agentbox.Config, errw io.Writer) (agentbox.PromptLaunch, error) {
	if !spaceenv.Native() || !cfg.HasAgent() {
		return agentbox.PromptLaunch{}, nil
	}
	details, err := inspectSessionRun(ctx, client, cfg.Name, "the session start")
	if err != nil {
		return agentbox.PromptLaunch{}, fmt.Errorf("read box %s before its session: %w", cfg.Name, err)
	}
	return prepareInspectedPromptLaunch(cfg, details, errw)
}

func prepareInspectedPromptLaunch(cfg *agentbox.Config, details *container.Details, errw io.Writer) (agentbox.PromptLaunch, error) {
	team, err := preparePromptLaunchFn(cfg, details)
	if err != nil {
		return agentbox.PromptLaunch{}, teamLaunchError(cfg.Space, err)
	}
	if team.Version == "" {
		return team, nil
	}
	if team.PendingRole {
		cliWarn(logging.Session, "box %s has a saved role that is not installed. Run yoloctl box set %s --role %s --space %s", cfg.Name, cfg.Name, agentbox.RoleArgument(cfg.Role), cfg.Space)
	}
	if agentprofile.BuiltinTeamAdapter(agentprofile.AdapterOf(cfg.Agent)) == agentprofile.TeamCodex {
		if err := refreshCodexTeamFn(cfg, details, errw); err != nil {
			return agentbox.PromptLaunch{}, teamLaunchError(cfg.Space, err)
		}
	}
	return team, nil
}

func teamLaunchError(space string, err error) error {
	var damaged *agentbox.PromptTextDamage
	if errors.As(err, &damaged) {
		if remedy := damagedProgramSetFn(space); remedy != nil {
			return remedy
		}
	}
	return err
}
