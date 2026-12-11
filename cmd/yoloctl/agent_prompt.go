package main

import (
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

func warnMissingAgentPrompt(p *agentprofile.Profile) {
	cliWarn(logging.Session, "agent profile %q has no default prompt route; the agent will not be told to load yoloctl skills", p.Name)
}
