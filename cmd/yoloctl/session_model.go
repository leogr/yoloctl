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

// OpenCode sets an effort only as part of a model, and its model names and
// efforts can't contain a # sign.
const (
	openCodeEffortAlone   = "To request an effort in OpenCode, save it with a model in the form provider/model."
	openCodeEffortSkipped = "yoloctl supplied the model and skipped the effort. Choose a level from OpenCode’s model list without a # sign."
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
	if kind == agentsession.KindResume {
		selection.Reason = "The saved request is for a new conversation. yoloctl asked the agent to resume the previous conversation."
		return result
	}
	var r modelcatalog.Resolution
	var skipped string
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
	case agentprofile.ModelOpenCode:
		if cfg.Model == "" {
			selection.Reason = openCodeEffortAlone
			return result
		}
		effort := cfg.Effort
		if strings.Contains(effort, "#") {
			effort, skipped = "", openCodeEffortSkipped
		}
		r = table.Resolve("OpenCode", cfg.Model, effort)
		launch, ok := openCodeModelProfile(profile, r.Model, r.Effort)
		if !ok {
			selection.Reason = "the custom agent profile controls model and effort"
			return result
		}
		result.profile = launch
		selection.Source = "opencode config"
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
	if adapter == agentprofile.ModelOpenCode {
		result.request = openCodeComparable(r)
	}
	if r.Source != "" {
		selection.Source = r.Source
	}
	selection.Version = r.Version
	selection.Model, selection.Effort = r.Model, r.Effort
	selection.Reason = strings.TrimSpace(modelNotice(cfg, r) + " " + skipped)
	switch adapter {
	case agentprofile.ModelOpenCode:
		// The request is in the profile's configuration. The full screen
		// has no model option.
	case agentprofile.ModelPi:
		result.argv = piModelArguments(argv, selection)
	default:
		result.argv = modelFlagArguments(argv, selection)
	}
	return result
}

// openCodeComparable keeps a request that names a model's own variant, such as
// thinking, without a level to compare: OpenCode lists every variant beside the
// effort levels, and only a level says anything about the reported effort.
func openCodeComparable(r modelcatalog.Resolution) modelcatalog.Resolution {
	if !observe.ValidEffort(r.Level) {
		r.Level = ""
	}
	return r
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

// savedModelNotice describes only the saved default. Changing the pair
// does not consult the live holder or publish any launch settings.
func savedModelNotice(cfg *agentbox.Config) string {
	if cfg.Model == "" && cfg.Effort == "" {
		return fmt.Sprintf("Cleared the model and effort request for new conversations in box %s.", cfg.Name)
	}
	saved := fmt.Sprintf("Saved the model and effort settings for box %s.", cfg.Name)
	p, err := lookupBoxAgentProfile(cfg.Agent)
	if err == nil && agentprofile.ModelAdapterFor(p.Adapter) == agentprofile.ModelOpenCode {
		switch {
		case cfg.Model == "":
			return saved + " " + openCodeEffortAlone
		case strings.Contains(cfg.Effort, "#"):
			return saved + " OpenCode cannot use this effort. Choose a level from OpenCode’s model list without a # sign."
		}
	}
	if cfg.SessionDefault() == agentbox.AgentSessionUnmanaged {
		return saved + " With --agent-session-default=unmanaged, yoloctl leaves them out unless you override the default."
	}
	if err == nil && p.Session != nil && agentprofile.ModelAdapterFor(p.Adapter) != agentprofile.ModelNative {
		if cfg.SessionDefault() == agentbox.AgentSessionNew {
			return saved + " With --agent-session-default=new, yoloctl requests them on every launch unless you override the default."
		}
		if p.Session.Resumes() {
			return saved + " With --agent-session-default=keep, yoloctl requests them for the next new conversation. When it resumes a conversation, it asks the agent to restore that conversation’s settings."
		}
	}
	return saved
}
