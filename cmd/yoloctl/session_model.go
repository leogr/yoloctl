package main

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/agentsession/observe"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/modelcatalog"
	"github.com/leogr/yoloctl/internal/session"
)

// launchModel is assembled after selecting the conversation. Personal
// operands are outside this prefix and cannot change the managed request.
type launchModel struct {
	argv      []string
	selection *session.ModelSelection
	profile   *agentprofile.Profile
	request   modelcatalog.Resolution
}

func resolveLaunchModel(ctx context.Context, cfg *agentbox.Config, profile *agentprofile.Profile, kind string, argv []string, table *modelcatalog.Catalog) launchModel {
	result := launchModel{argv: argv, profile: profile}
	if cfg.Model == "" && cfg.Effort == "" {
		return result
	}
	selection := new(session.ModelSelection)
	result.selection = selection
	adapter := agentprofile.ModelAdapterFor(profile.Adapter)
	if profile.Adapter == "" {
		selection.Reason = "the custom agent profile controls model and effort"
		return result
	}
	if adapter == agentprofile.ModelOpenCode {
		// Existing v1 transport, pending replacement by v2.
		opts := readOpenCodeModelOptions(argv[1:])
		switch {
		case opts.command:
			selection.Reason = "yoloctl skipped the box model and effort for this OpenCode command"
		case opts.override != "":
			selection.Reason = opts.override + " in the native agent arguments overrides the requested model and effort"
		case kind == agentsession.KindResume:
			selection.Reason = "resuming with the conversation's native selection"
		case opts.session:
			selection.Reason = "yoloctl skipped the box model and effort because a native session option was supplied"
		default:
			result.argv, result.selection, result.profile = openCodeModelArguments(argv, cfg, profile, opts)
		}
		return result
	}
	if kind == agentsession.KindResume {
		selection.Reason = "The saved request is for a new conversation. yoloctl asked the agent to resume the previous conversation."
		return result
	}
	var r modelcatalog.Resolution
	switch adapter {
	case agentprofile.ModelCodex:
		// The actual publication supplies the request.
		result.selection = nil
		return result
	case agentprofile.ModelAgy:
		catalog, version := agyLaunchCatalog(ctx)
		r = catalog.Resolve(version, cfg.Model, cfg.Effort)
	case agentprofile.ModelPi:
		r = table.Resolve("pi-ai", cfg.Model, cfg.Effort, "off", "minimal", "low", "medium", "high", "xhigh", "max")
		selection.Source = "pi argv"
	case agentprofile.ModelClaude:
		var levels []string
		if s := profile.Session; s != nil && s.ResumeCarry != nil && s.ResumeCarry.Effort != nil {
			levels = s.ResumeCarry.Effort.Values
		}
		r = table.Resolve("", cfg.Model, cfg.Effort, levels...)
		selection.Source = "claude argv"
	default:
		selection.Reason = "structured model selection is unavailable for this adapter; using native defaults"
		return result
	}
	result.request = r
	if r.Source != "" {
		selection.Source = r.Source
	}
	selection.Version = r.Version
	selection.Model, selection.Effort = r.Model, r.Effort
	selection.Reason = modelNotice(cfg, r)
	if adapter == agentprofile.ModelPi {
		result.argv = piModelArguments(argv, selection)
	} else {
		result.argv = modelFlagArguments(argv, selection)
	}
	return result
}

// Only announce fields contributed to this launch. Do not copy opaque
// or unsafe input into a diagnostic or an observation record.
func modelNotice(cfg *agentbox.Config, r modelcatalog.Resolution) string {
	var notices []string
	if r.Model != "" && r.Key == "" && observe.ValidModel(r.Model) {
		notices = append(notices, fmt.Sprintf("Model %s is not mapped. yoloctl passed it unchanged.", r.Model))
	}
	if r.Effort != "" && r.Level == "" && observe.ValidModel(r.Effort) {
		notices = append(notices, fmt.Sprintf("Effort %s is not mapped. yoloctl passed it unchanged.", r.Effort))
	}
	if cfg.Effort != "" && r.Effort == "" && r.Model != "" && agentprofile.ModelAdapterFor(agentprofile.AdapterOf(cfg.Agent)) == agentprofile.ModelAgy {
		notices = append(notices, "The agy model includes an effort. yoloctl left out the separate effort setting.")
	}
	return strings.Join(notices, " ")
}

func (m launchModel) notice(cfg *agentbox.Config) {
	if m.request.Source == "Codex" && m.request.Key != "" && m.request.Model != cfg.Model {
		cliNotice(logging.Session, "yoloctl expanded %s to %s using the catalog installed with Codex %s.", cfg.Model, m.request.Model, m.request.Version)
	}
	if m.selection != nil && m.selection.Reason != "" {
		cliNotice(logging.Session, "%s", m.selection.Reason)
	}
}

func modelFlagArguments(argv []string, selection *session.ModelSelection) []string {
	var flags []string
	if selection.Model != "" {
		flags = append(flags, "--model", selection.Model)
	}
	if selection.Effort != "" {
		flags = append(flags, "--effort", selection.Effort)
	}
	// Inserting at the command keeps positional prompt operands and the
	// delimiter in their original order.
	return slices.Insert(argv, 1, flags...)
}

func piModelArguments(argv []string, selection *session.ModelSelection) []string {
	var flags []string
	if provider, id, ok := strings.Cut(selection.Model, "/"); ok && provider != "" && id != "" {
		selection.Provider, selection.Model = provider, id
		flags = append(flags, "--provider", provider, "--model", id)
	}
	if selection.Effort != "" {
		flags = append(flags, "--thinking", selection.Effort)
	}
	return slices.Insert(argv, 1, flags...)
}

type openCodeModelOptions struct {
	command, session, ambiguousAgent bool
	override, agent                  string
}

// Scan the assembled native argv, skipping operands of OpenCode's options.
// A transport option alone is still eligible for fresh TUI defaults.
func readOpenCodeModelOptions(args []string) openCodeModelOptions {
	var opts openCodeModelOptions
	sessions := &agentprofile.SessionSpec{IDFormat: agentprofile.SessionIDFormatOpenCode, ReservedArgs: []string{"-s", "--s", "--session", "-c", "--c", "--continue", "--fork"}}
	agentSeen := false
	var lastPositional string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			break
		}
		name, value, inline := arg, "", false
		if strings.HasPrefix(arg, "-") {
			name, value, inline = strings.Cut(arg, "=")
		} else {
			lastPositional = arg
		}
		if opts.override == "" {
			switch name {
			case "-m", "--m", "--model", "--variant":
				opts.override = name
			default:
				opts.override = agentsession.OpenCodeShortSelector(name, []string{"-m"})
			}
		}
		if agentsession.ReservedArg(sessions, []string{arg}) != "" {
			opts.session = true
		}
		if agentsession.OpenCodeShortSelector(name, []string{"-h", "-v"}) != "" {
			opts.command = true
		}
		// A trailing value flag in a short group consumes the next word,
		// just like the same flag written on its own.
		if len(name) > 2 && name[0] == '-' && strings.Trim(name[1:], "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz") == "" {
			switch name[len(name)-1] {
			case 'm', 's':
				name = "-" + name[len(name)-1:]
			}
		}
		switch name {
		case "acp", "mcp", "attach", "run", "generate", "debug", "console", "providers", "auth", "agent", "upgrade", "uninstall", "serve", "web", "models", "stats", "export", "import", "github", "pr", "session", "plugin", "plug", "db", "completion", "--help", "--h", "-h", "--version", "--v", "-v":
			opts.command = true
		case "--mini":
			if !inline || value != "false" {
				opts.command = true
			}
		case "--agent":
			if !inline && i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				i++
				value = args[i]
			}
			opts.ambiguousAgent = agentSeen || value == ""
			agentSeen = true
			opts.agent = value
		case "--model", "--m", "-m", "--variant", "--session", "--s", "-s", "--prompt", "--hostname", "--port", "--mdns-domain", "--log-level", "--replay-limit", "--cors":
			if !inline && i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				i++
			}
		}
	}
	// yargs also recognizes help as the final positional argument.
	opts.command = opts.command || lastPositional == "help"
	return opts
}

// savedModelNotice describes only the saved default. Changing the pair
// does not consult the live holder or publish any launch settings.
func savedModelNotice(cfg *agentbox.Config) string {
	if cfg.Model == "" && cfg.Effort == "" {
		return fmt.Sprintf("Cleared the model and effort request for new conversations in box %s.", cfg.Name)
	}
	if cfg.SessionDefault() == agentbox.AgentSessionUnmanaged {
		return fmt.Sprintf("Saved the model and effort settings for box %s. With --agent-session-default=unmanaged, yoloctl leaves them out unless you override the default.", cfg.Name)
	}
	p, err := lookupBoxAgentProfile(cfg.Agent)
	if err == nil && p.Session != nil && agentprofile.ModelAdapterFor(p.Adapter) != agentprofile.ModelNative {
		if cfg.SessionDefault() == agentbox.AgentSessionNew {
			return fmt.Sprintf("Saved the model and effort settings for box %s. With --agent-session-default=new, yoloctl requests them on every launch unless you override the default.", cfg.Name)
		}
		if p.Session.Resumes() {
			return fmt.Sprintf("Saved the model and effort settings for box %s. With --agent-session-default=keep, yoloctl requests them for the next new conversation. When it resumes a conversation, it asks the agent to restore that conversation’s settings.", cfg.Name)
		}
	}
	return fmt.Sprintf("Saved the model and effort settings for box %s.", cfg.Name)
}
