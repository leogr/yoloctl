package main

import (
	"errors"
	"fmt"
	"strconv"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/spf13/cobra"
)

const (
	sessionFlag        = "agent-session"
	sessionDefaultFlag = "agent-session-default"
)

var (
	errAgentlessSessionLaunch  = errors.New("This box has no agent. Remove --agent-session.")         //nolint:staticcheck // approved sentence
	errAgentlessSessionDefault = errors.New("This box has no agent. Remove --agent-session-default.") //nolint:staticcheck // approved sentence
)

// Validate each occurrence here, before the host collapses scalar flags into
// one RPC value. An explicit empty default is a reset and counts as a value.
type sessionFlagValue struct {
	name    string
	dest    *string
	seen    bool
	reject  string
	setOnly bool
}

func (v *sessionFlagValue) String() string {
	if v.dest == nil {
		return ""
	}
	return *v.dest
}
func (*sessionFlagValue) Type() string { return "string" }

//nolint:staticcheck // ST1005: the approved launch diagnostics are complete sentences.
func (v *sessionFlagValue) Set(value string) error {
	if v.reject != "" {
		if v.name == "new-session" {
			if enabled, err := strconv.ParseBool(value); err == nil && !enabled {
				if v.setOnly {
					return errors.New("--new-session was removed. Omit it from box set.")
				}
				return errors.New("--new-session was removed. Omit it to use the saved setting.")
			}
		}
		return errors.New(v.reject)
	}
	saved := v.name == sessionDefaultFlag
	if value != "" || !saved {
		if replacement := agentbox.ReplacementSessionDefault(value); replacement != "" {
			return fmt.Errorf("Replace %s=%s with %s=%s.", "--"+v.name, value, "--"+v.name, replacement)
		}
		if agentbox.ValidateSessionDefault(value) != nil {
			if saved {
				return fmt.Errorf("Invalid --agent-session-default value %q. Use --agent-session-default=keep, --agent-session-default=new or --agent-session-default=unmanaged.", value)
			}
			return fmt.Errorf("Invalid --agent-session value %q. Use --agent-session=keep, --agent-session=new or --agent-session=unmanaged.", value)
		}
	}
	if v.seen && *v.dest != value {
		if saved {
			return errors.New("Choose one --agent-session-default value to save.")
		}
		return errors.New("Choose one --agent-session value for this launch.")
	}
	*v.dest, v.seen = value, true
	return nil
}

// Only the commands that can launch have a one-shot setting. Keep retired
// and misplaced flags out of both help and completion.
func registerSessionFlags(cmd *cobra.Command, saved *string, launch bool) {
	add := func(name string, dest *string, help, problem string) {
		cmd.Flags().Var(&sessionFlagValue{name: name, dest: dest, reject: problem, setOnly: !launch}, name, help)
		if problem != "" {
			_ = cmd.Flags().MarkHidden(name)
			return
		}
		_ = cmd.RegisterFlagCompletionFunc(name, cobra.FixedCompletions([]string{agentbox.AgentSessionKeep, agentbox.AgentSessionNew, agentbox.AgentSessionUnmanaged}, cobra.ShellCompDirectiveNoFileComp))
	}
	oldLaunch, oldDefault := "--new-session was removed. Use --agent-session=new for one launch.", "--agent-session-resume was removed. Use --agent-session-default=keep for last, --agent-session-default=new for never or --agent-session-default=unmanaged for manual. Use --agent-session-default= to clear the setting."
	if launch {
		add(sessionFlag, new(string), "Override the saved setting for this launch only. Use --agent-session=keep, --agent-session=new or --agent-session=unmanaged. Joining a live session leaves it unchanged.", "")
	} else {
		add(sessionFlag, nil, "", "box set saves a default. Use --agent-session-default=VALUE for future launches or yoloctl box restart BOX --agent-session=VALUE for one launch. Restart interrupts work and clears tmpfs contents.")
		oldLaunch = "box set saves a default. Use --agent-session-default=new for future launches or yoloctl box restart BOX --agent-session=new for one launch. Restart interrupts work and clears tmpfs contents."
	}
	if saved != nil {
		add(sessionDefaultFlag, saved, "Choose the default for agent launches. --agent-session-default=keep resumes the box’s conversation when available or requests a new one. --agent-session-default=new requests a new conversation each time. --agent-session-default=unmanaged leaves the conversation, model and effort to the agent. A box without a saved setting uses --agent-session-default=keep. Use --agent-session-default= to clear the saved or inherited setting.", "")
	} else {
		add(sessionDefaultFlag, nil, "", "Use --agent-session for one launch. To save a default, use yoloctl box set BOX --agent-session-default=VALUE.")
		oldDefault = "--agent-session-resume was removed. Use yoloctl box set BOX --agent-session-default=keep for last, --agent-session-default=new for never or --agent-session-default=unmanaged for manual."
	}
	add("new-session", nil, "", oldLaunch)
	cmd.Flags().Lookup("new-session").NoOptDefVal = "true"
	add("agent-session-resume", nil, "", oldDefault)
}

func launchOptions(cmd *cobra.Command) sessionStartOptions {
	if f := cmd.Flags().Lookup(sessionFlag); f != nil && f.Changed {
		return sessionStartOptions{Override: f.Value.String()}
	}
	return sessionStartOptions{}
}
func validateCreateSession(opts agentboxCreateOptions, launch sessionStartOptions) error {
	cfg := &agentbox.Config{Name: opts.Name, Space: opts.Space, Agent: opts.Agent, Model: opts.Model}
	if opts.AgentSessionDefault != "" {
		cfg.AgentSession = &agentbox.AgentSession{Default: opts.AgentSessionDefault}
	}
	if err := validateSessionSettings(cfg, true, true); err != nil {
		return err
	}
	if !opts.ManifestOnly && launch.Override != "" {
		_, _, err := trackingForLaunch(cfg, launch)
		return err
	}
	return nil
}
