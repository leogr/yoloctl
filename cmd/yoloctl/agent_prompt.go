package main

import (
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/logging"
)

func agentPromptProfile(c *agentbox.Config, p *agentprofile.Profile) (*agentprofile.Profile, error) {
	if c.NoDefaultPrompt {
		return p, nil
	}
	if p.DefaultPrompt == nil {
		warnMissingAgentPrompt(p)
		return p, nil
	}
	if c.DefaultRole != nil {
		return p.WithRolePrompt()
	}
	return p.WithDefaultPrompt()
}

func warnMissingAgentPrompt(p *agentprofile.Profile) {
	cliWarn(logging.Session, "agent profile %q has no default prompt route; the agent will not be told to load yoloctl skills", p.Name)
}
