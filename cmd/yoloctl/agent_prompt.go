package main

import (
	"path"
	"slices"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/boxskills"
	"github.com/leogr/yoloctl/internal/logging"
)

func hasPromptRoute(p *agentprofile.Profile) bool {
	return p.DefaultPrompt != nil || agentprofile.BuiltinTeamAdapter(p.Adapter).SuppliesPrompt()
}

const teamSelectorEnv = "YOLOCTL_TEAM_SELECTOR"

// sessionPromptProfile composes the stable route before conversation and model
// arguments are assembled. Both launch paths consume the same publication.
func sessionPromptProfile(c *agentbox.Config, p *agentprofile.Profile, team agentbox.PromptLaunch) (*agentprofile.Profile, []string, error) {
	unset := []string{boxskills.PromptEnv}
	if team.File == "" {
		return p, unset, nil
	}
	if p.DefaultPrompt != nil {
		if p.DefaultPrompt.Env == boxskills.PromptEnv {
			unset = nil
		}
		profile, err := p.WithDefaultPrompt(c.Name)
		return profile, unset, err
	}
	switch agentprofile.BuiltinTeamAdapter(p.Adapter) {
	case agentprofile.TeamPi:
		out := *p
		out.DefaultArgs = slices.Concat(p.DefaultArgs, []string{"-e", path.Join(path.Dir(team.File), "pi.mjs")})
		return &out, unset, nil
	case agentprofile.TeamCodex:
		// Codex reads its verified requirements file.
	default:
		warnMissingAgentPrompt(p)
	}
	return p, unset, nil
}

func warnMissingAgentPrompt(p *agentprofile.Profile) {
	cliWarn(logging.Session, "agent profile %q has no default prompt route; the agent will not be told to load yoloctl skills", p.Name)
}

// An explicit role change can still be waiting for publication. Use the
// installed role for every launch decision, including an installed clear.
// Legacy installations have no role record.
func promptLaunchConfig(cfg *agentbox.Config, team agentbox.PromptLaunch) *agentbox.Config {
	if team.Version == "" || cfg.Role == team.Role {
		return cfg
	}
	live := *cfg
	live.Role = team.Role
	return &live
}
