package main

import (
	"bytes"
	"encoding/json"
	"maps"
	"net/url"
	"path"
	"slices"
	"strings"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/features"
	"github.com/leogr/yoloctl/internal/session"
)

// openCodeResumeEnv names, for the chat delivery plugin, the root this
// launch resumes: the exact ID passed to opencode --session, or empty on a
// fresh launch. The plugin restores a saved listener only for that root.
const openCodeResumeEnv = "YOLOCTL_OPENCODE_RESUME_ID"

func openCodeObserved(p *agentprofile.Profile, observed bool) bool {
	return observed && p.Session.RecordIDFormat() == agentprofile.SessionIDFormatOpenCode &&
		p.PushFeature() == features.OpenCodeObserveFeature
}

func agentLaunchArgv(p *agentprofile.Profile, cfg *agentbox.Config, observed bool, resumeID string, argv []string, team agentbox.PromptLaunch, unset ...string) []string {
	var plugins []string
	if team.Selector != "" && agentprofile.BuiltinTeamAdapter(p.Adapter) == agentprofile.TeamOpenCode {
		plugin := url.URL{Scheme: "file", Path: path.Join(path.Dir(team.File), "opencode.mjs")}
		plugins = append(plugins, plugin.String())
	}
	launch := agentLaunchProfile(p, promptLaunchConfig(cfg, team), observed, resumeID, plugins...)
	if team.Selector == "" {
		unset = append(unset, teamSelectorEnv)
	} else {
		withSelector := *launch
		withSelector.RequiredEnv = maps.Clone(launch.RequiredEnv)
		if withSelector.RequiredEnv == nil {
			withSelector.RequiredEnv = make(map[string]string)
		}
		withSelector.RequiredEnv[teamSelectorEnv] = team.Selector
		launch = &withSelector
	}
	argv = applyRequiredEnv(launch, argv, unset...)
	if !openCodeObserved(p, observed) {
		return argv
	}
	// The child already has its applied workload environment. An empty value
	// is intentional. The required prefix in argv still runs last.
	return append([]string{"/bin/sh", "-c", `export OPENCODE_TUI_CONFIG="${OPENCODE_TUI_CONFIG-$1}"; shift; exec "$@"`, "sh", features.OpenCodeTUIConfig}, argv...)
}

func agentLaunchProfile(p *agentprofile.Profile, cfg *agentbox.Config, observed bool, resumeID string, plugins ...string) *agentprofile.Profile {
	resume := openCodeObserved(p, observed)
	chat := cfg.FixedChatInstalled() || slices.Contains(agentbox.FeaturesForProfile(cfg, p), features.ChatFeature)
	delivery := chat && p.Session.RecordIDFormat() == agentprofile.SessionIDFormatOpenCode
	var wake string
	if chat {
		switch agentprofile.BuiltinRecipeAdapter(p.Adapter) {
		case agentprofile.RecipeObservedHook, agentprofile.RecipeRoutedRoot, agentprofile.RecipeHolderExtension:
			wake = chatWakeForRole(cfg.Role)
		}
	}
	if !resume && !delivery && wake == "" && len(plugins) == 0 {
		return p
	}
	out := *p
	out.RequiredEnv = maps.Clone(p.RequiredEnv)
	if out.RequiredEnv == nil {
		out.RequiredEnv = make(map[string]string)
	}
	if wake != "" {
		out.RequiredEnv[aircDeliveryWakeEnv] = wake
	}
	if !resume && !delivery && len(plugins) == 0 {
		return &out
	}

	const config = "OPENCODE_CONFIG_CONTENT"
	if resume {
		plugins = append(plugins, features.OpenCodeResumeServer)
	}
	if delivery {
		plugins = append(plugins, features.OpenCodeDeliveryServer)
		out.RequiredEnv[openCodeResumeEnv] = resumeID
	}
	if merged, ok := openCodeConfigPlugin(out.RequiredEnv[config], plugins...); ok {
		out.RequiredEnv[config] = merged
	}
	return &out
}

func openCodeConfigPlugin(content string, requested ...string) (string, bool) {
	config := make(map[string]json.RawMessage)
	if content != "" && (json.Unmarshal([]byte(content), &config) != nil || config == nil) {
		return "", false
	}
	var plugins []json.RawMessage
	if raw, ok := config["plugin"]; ok && json.Unmarshal(raw, &plugins) != nil {
		return "", false
	}
	for _, plugin := range requested {
		if slices.ContainsFunc(plugins, func(raw json.RawMessage) bool { return openCodePluginURI(raw) == plugin }) {
			continue
		}
		entry, _ := json.Marshal(plugin)
		plugins = append(plugins, entry)
	}
	config["plugin"], _ = json.Marshal(plugins)
	raw, err := json.Marshal(config)
	return string(raw), err == nil
}

func openCodePluginURI(raw json.RawMessage) string {
	var uri string
	if json.Unmarshal(raw, &uri) != nil {
		var tuple []json.RawMessage
		if json.Unmarshal(raw, &tuple) == nil && len(tuple) > 0 {
			_ = json.Unmarshal(tuple[0], &uri)
		}
	}
	return uri
}

// OpenCode receives every model literally. The effort default is a pair on
// just one launch agent, in a copy of the profile's inline configuration.
func openCodeModelArguments(argv []string, cfg *agentbox.Config, profile *agentprofile.Profile, opts openCodeModelOptions) ([]string, *session.ModelSelection, *agentprofile.Profile) {
	selection := new(session.ModelSelection)
	const key = "OPENCODE_CONFIG_CONTENT"
	content := profile.RequiredEnv[key]
	config := make(map[string]json.RawMessage)
	if content != "" && (json.Unmarshal([]byte(content), &config) != nil || config == nil) {
		selection.Reason = "the custom agent profile controls model and effort"
		return argv, selection, profile
	}
	target := opts.agent
	if target == "" && !opts.ambiguousAgent {
		if raw, ok := config["default_agent"]; ok && (json.Unmarshal(raw, &target) != nil || bytes.Equal(raw, []byte("null"))) {
			selection.Reason = "the custom agent profile controls model and effort"
			return argv, selection, profile
		}
		if target == "" {
			target = "build"
		}
	}
	agents := make(map[string]json.RawMessage)
	agent := make(map[string]json.RawMessage)
	_, profileModel := config["model"]
	var targetConfig struct {
		Disable  bool   `json:"disable"`
		Disabled bool   `json:"disabled"`
		Hidden   bool   `json:"hidden"`
		Mode     string `json:"mode"`
	}
	var pluralTarget bool
	// OpenCode lowers plural agents only when the singular entry is absent.
	// Deprecated mode entries merge on top of the selected agent as primaries.
	for _, field := range []string{"agent", "agents", "mode"} {
		raw, exists := config[field]
		if !exists {
			continue
		}
		var entries map[string]json.RawMessage
		if json.Unmarshal(raw, &entries) != nil || entries == nil {
			selection.Reason = "the custom agent profile controls model and effort"
			return argv, selection, profile
		}
		if field == "agent" {
			agents = entries
		}
		raw, exists = entries[target]
		if !exists || opts.ambiguousAgent {
			continue
		}
		if _, singular := agents[target]; field == "agents" && singular {
			continue
		}
		var entry map[string]json.RawMessage
		if json.Unmarshal(raw, &entry) != nil || entry == nil || json.Unmarshal(raw, &targetConfig) != nil {
			selection.Reason = "the custom agent profile controls model and effort"
			return argv, selection, profile
		}
		_, agentModel := entry["model"]
		_, agentVariant := entry["variant"]
		profileModel = profileModel || agentModel || agentVariant
		switch field {
		case "agent":
			agent = entry
		case "agents":
			pluralTarget = len(entry) != 0
			targetConfig.Disable = targetConfig.Disabled
		case "mode":
			targetConfig.Mode = "primary"
		}
	}
	provider, model, qualified := strings.Cut(cfg.Model, "/")
	fullModel := qualified && provider != "" && model != ""
	eligible := !opts.ambiguousAgent && (target == "build" || target == "plan") &&
		!targetConfig.Disable && !targetConfig.Hidden && targetConfig.Mode != "subagent"
	// Generating a singular pair would suppress the entire plural entry,
	// including its prompt and other settings. Keep the profile in control.
	if profileModel || pluralTarget && cfg.Effort != "" && fullModel && eligible {
		selection.Reason = "the custom agent profile controls model and effort"
		return argv, selection, profile
	}
	if cfg.Model != "" {
		argv = slices.Insert(argv, 1, "--model", cfg.Model)
		selection.Model, selection.Source = cfg.Model, "opencode argv"
	}
	if cfg.Effort == "" {
		return argv, selection, profile
	}
	if !fullModel {
		selection.Reason = "yoloctl skipped the box effort. To request effort, use the full OpenCode model key in the form provider/model."
		return argv, selection, profile
	}
	if !eligible {
		selection.Reason = "yoloctl passed only the model. To request effort, select one enabled OpenCode agent, build or plan."
		return argv, selection, profile
	}
	// Both OpenCode's config substitution and the launch environment process
	// braces before JSON decoding. Keep generated strings literal.
	agent["model"] = literalOpenCodeConfigString(cfg.Model)
	agent["variant"] = literalOpenCodeConfigString(cfg.Effort)
	agents[target], _ = json.Marshal(agent)
	config["agent"], _ = json.Marshal(agents)
	raw, _ := json.Marshal(config)
	launch := *profile
	launch.RequiredEnv = maps.Clone(profile.RequiredEnv)
	if launch.RequiredEnv == nil {
		launch.RequiredEnv = make(map[string]string)
	}
	launch.RequiredEnv[key] = string(raw)
	selection.Effort = cfg.Effort
	selection.Source = "opencode argv and agent." + target + " config"
	return argv, selection, &launch
}

func literalOpenCodeConfigString(value string) json.RawMessage {
	raw, _ := json.Marshal(value)
	return bytes.ReplaceAll(raw, []byte("{"), []byte(`\u007b`))
}
