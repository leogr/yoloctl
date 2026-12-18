package main

import (
	"encoding/json"
	"maps"
	"net/url"
	"path"
	"slices"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/features"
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
	live := *cfg
	if team.Version != "" {
		live.Role = team.Role
	}
	launch := agentLaunchProfile(p, &live, observed, resumeID, plugins...)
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
