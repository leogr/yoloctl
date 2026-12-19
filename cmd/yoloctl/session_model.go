package main

import (
	"context"
	"slices"
	"strings"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/modelcatalog"
	"github.com/leogr/yoloctl/internal/session"
)

// selectManagedModel applies a box's request only to a new conversation.
// argv is already assembled for the actual target, before launch environment
// wrapping. Native configuration and raw options take precedence as a pair.
func selectManagedModel(ctx context.Context, cfg *agentbox.Config, profile *agentprofile.Profile, kind string, argv []string) ([]string, *session.ModelSelection) {
	if cfg.Model == "" && cfg.Effort == "" {
		return argv, nil
	}
	selection := new(session.ModelSelection)
	if profile.Adapter == "" {
		selection.Reason = "the custom agent profile controls model and effort"
		return argv, selection
	}
	adapter := agentprofile.ModelAdapterFor(profile.Adapter)
	var option string
	var manualSession bool
	if adapter == agentprofile.ModelPi {
		pi := piModelOptions(argv[1:])
		if pi.command {
			selection.Reason = "yoloctl skipped the box model and effort for this Pi command"
			return argv, selection
		}
		option, manualSession = pi.override, pi.session && !pi.inMemory
	} else {
		option = rawModelOption(profile.Adapter, argv[1:])
	}
	if option != "" {
		selection.Reason = option + " in the native agent arguments overrides the requested model and effort"
		cliWarn(logging.Session, "%s", selection.Reason)
		return argv, selection
	}
	if kind == agentsession.KindResume || kind == "" && nativeResume(profile.Adapter, cfg.AgentExtraArgs) {
		selection.Reason = "resuming with the conversation's native selection"
		return argv, selection
	}
	if manualSession {
		selection.Reason = "yoloctl skipped the box model and effort because a native session option was supplied"
		return argv, selection
	}
	if adapter == agentprofile.ModelPi {
		return piModelArguments(argv, cfg)
	}
	if adapter == agentprofile.ModelCodex {
		// Codex reads its fresh-thread settings from system requirements.
		// The separate projection receipt and agent reports describe them.
		return argv, nil
	}
	if adapter == agentprofile.ModelAgy {
		catalog, version := agyLaunchCatalog(ctx)
		selection.Source, selection.Version = "agy shipped catalog", version
		if len(catalog) != 0 {
			selection.Source = "agy account catalog"
		}
		model, available := catalog.ResolveAgyModel(cfg.Model)
		if !available {
			selection.Reason = agyMissingFamilyReason(cfg.Model)
			return argv, selection
		}
		selection.Model, selection.Effort = model, cfg.Effort
		if selection.Effort != "" && modelcatalog.AgyModelHasEffort(selection.Model) {
			selection.Effort = ""
			selection.Reason = "the selected agy model already includes its effort"
		}
		return modelFlagArguments(argv, selection), selection
	}
	if adapter != agentprofile.ModelClaude {
		selection.Reason = "structured model selection is unavailable for this adapter; using native defaults"
		return argv, selection
	}
	selection.Model, selection.Effort = cfg.Model, cfg.Effort
	selection.Source = "claude argv"
	return modelFlagArguments(argv, selection), selection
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

func rawModelOption(adapter string, args []string) string {
	switch agentprofile.ModelAdapterFor(adapter) {
	case agentprofile.ModelClaude:
		return firstNativeOption(args, "--model", "--effort")
	case agentprofile.ModelCodex:
		return modelcatalog.CodexModelOption(args)
	case agentprofile.ModelAgy:
		return firstNativeOption(args, "-m", "--model", "--effort")
	case agentprofile.ModelOpenCode:
		return firstNativeOption(args, "-m", "--m", "--model", "--variant")
	default:
		return ""
	}
}

func nativeResume(adapter string, args []string) bool {
	switch agentprofile.ModelAdapterFor(adapter) {
	case agentprofile.ModelClaude:
		return firstNativeOption(args, "-c", "--continue", "-r", "--resume", "--fork-session") != ""
	case agentprofile.ModelAgy:
		return firstNativeOption(args, "-c", "--continue", "--conversation") != ""
	case agentprofile.ModelOpenCode:
		return firstNativeOption(args, "-c", "--continue", "-s", "--session", "--fork") != ""
	case agentprofile.ModelCodex:
		for _, arg := range args {
			switch arg {
			case "--":
				return false
			case "resume", "fork":
				return true
			}
		}
		return false
	default:
		return false
	}
}

func firstNativeOption(args []string, options ...string) string {
	for _, arg := range args {
		if arg == "--" {
			break
		}
		name, _, _ := nativeOption(arg)
		if slices.Contains(options, name) {
			return name
		}
	}
	return ""
}

// nativeOption recognizes attached values on short flags as well as long
// --name=value. Positional words are returned intact.
func nativeOption(arg string) (name, value string, inline bool) {
	name, value, inline = strings.Cut(arg, "=")
	if len(name) > 2 && name[0] == '-' && name[1] != '-' {
		return name[:2], strings.TrimPrefix(arg[2:], "="), true
	}
	return name, value, inline
}

func piModelArguments(argv []string, cfg *agentbox.Config) ([]string, *session.ModelSelection) {
	selection := &session.ModelSelection{Source: "pi argv", Model: cfg.Model, Effort: cfg.Effort}
	var flags []string
	if provider, model, ok := strings.Cut(cfg.Model, "/"); ok && provider != "" && model != "" {
		selection.Provider, selection.Model = provider, model
		flags = append(flags, "--provider", provider)
	}
	if selection.Model != "" {
		flags = append(flags, "--model", selection.Model)
	}
	if selection.Effort != "" {
		flags = append(flags, "--thinking", selection.Effort)
	}
	return slices.Insert(argv, 1, flags...), selection
}

type piOptions struct {
	command, session, inMemory bool
	override                   string
}

// Pi removes --agent-dir pairs before dispatching commands, even when the
// pair follows another option. Keep the actual launch arguments intact.
func piModelOptions(raw []string) piOptions {
	args := make([]string, 0, len(raw))
	for i := 0; i < len(raw); i++ {
		if raw[i] == "--" {
			args = append(args, raw[i:]...)
			break
		}
		if raw[i] == "--agent-dir" {
			i++
			continue
		}
		args = append(args, raw[i])
	}
	if len(args) > 0 {
		switch args[0] {
		case "auth", "mcp", "config", "install", "remove", "uninstall", "update", "list":
			return piOptions{command: true}
		}
	}

	// Pi 1.10 cli/args.ts consumes a separate operand even if it looks
	// like a flag for the options listed below. Optional operands and
	// unknown extension flags cannot consume a following option.
	var opts piOptions
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--":
			return opts
		case "--help", "-h", "--version", "-v", "--list-models":
			return piOptions{command: true}
		case "--export":
			// Pi exports only if the last supplied file is nonempty.
			if i+1 < len(args) {
				i++
				opts.command = args[i] != ""
			}
		case "--provider", "--model", "--models", "--thinking":
			if i+1 < len(args) && opts.override == "" {
				opts.override = args[i]
			}
			i++
		case "--session", "--session-id", "--fork":
			if i+1 < len(args) {
				opts.session = true
			}
			i++
		case "--continue", "-c", "--resume", "-r":
			opts.session = true
		case "--no-session":
			opts.inMemory = true
		case "--api-key", "--system-prompt", "--append-system-prompt", "--name", "-n", "--session-dir",
			"--tools", "-t", "--exclude-tools", "-xt", "--extension", "-e", "--skill", "--prompt-template", "--theme":
			i++
		}
	}
	return opts
}
