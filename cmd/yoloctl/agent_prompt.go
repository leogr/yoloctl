package main

import (
	"path"
	"slices"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/boxskills"
	"github.com/leogr/yoloctl/internal/logging"
)

func agentPromptProfile(c *agentbox.Config, p *agentprofile.Profile) (*agentprofile.Profile, []string, error) {
	unset := []string{boxskills.PromptEnv}
	spec := p.DefaultPrompt
	if c.NoDefaultPrompt {
		if spec != nil && spec.Env != "" && spec.Env != boxskills.PromptEnv {
			unset = append(unset, spec.Env)
		}
		return p, unset, nil
	}
	if spec == nil {
		warnMissingAgentPrompt(p)
		return p, unset, nil
	}
	if spec.Env == boxskills.PromptEnv {
		unset = nil
	}
	profile, err := p.WithDefaultPrompt(c.Name)
	return profile, unset, err
}

const teamSelectorEnv = "YOLOCTL_TEAM_SELECTOR"

// sessionPromptProfile composes the stable route before conversation and model
// arguments are assembled. Both launch paths consume the same publication.
func sessionPromptProfile(c *agentbox.Config, p *agentprofile.Profile, team agentbox.TeamLaunch) (*agentprofile.Profile, []string, error) {
	if team.Version == "" {
		return agentPromptProfile(c, p)
	}
	unset := []string{boxskills.PromptEnv}
	if team.File == "" {
		return p, unset, nil
	}
	switch agentprofile.BuiltinTeamAdapter(p.Adapter) {
	case agentprofile.TeamOpenCode, agentprofile.TeamAgy:
		profile, err := p.WithDefaultPrompt(c.Name)
		return profile, unset, err
	case agentprofile.TeamClaude:
		out := *p
		out.DefaultArgs = slices.Concat(p.DefaultArgs, []string{"--append-system-prompt-file", team.File, "--system-prompt-snapshot", "off"})
		return &out, unset, nil
	case agentprofile.TeamPi:
		out := *p
		out.DefaultArgs = slices.Concat(p.DefaultArgs, []string{"-e", path.Join(path.Dir(team.File), "pi.mjs")})
		return &out, unset, nil
	default:
		// Codex reads its stable text from the verified requirements file.
		return p, unset, nil
	}
}

func warnMissingAgentPrompt(p *agentprofile.Profile) {
	cliWarn(logging.Session, "agent profile %q has no default prompt route; the agent will not be told to load yoloctl skills", p.Name)
}
