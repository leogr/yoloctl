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
)

// openCodeResumeEnv names, for the chat delivery plugin, the root this
// launch resumes: the exact ID passed to opencode --session, or empty on a
// fresh launch. The plugin restores a saved listener only for that root.
const openCodeResumeEnv = "YOLOCTL_OPENCODE_RESUME_ID"

// openCodeConfigEnv carries the profile's inline OpenCode configuration.
const openCodeConfigEnv = "OPENCODE_CONFIG_CONTENT"

func openCodeObserved(p *agentprofile.Profile, observed bool) bool {
	return observed && p.Session.RecordIDFormat() == agentprofile.SessionIDFormatOpenCode &&
		p.PushFeature() == features.OpenCodeObserveFeature
}

func agentLaunchArgv(p *agentprofile.Profile, cfg *agentbox.Config, observed bool, resumeID string, argv []string, team agentbox.PromptLaunch, unset ...string) []string {
	var plugins []string
	if team.Selector != "" && agentprofile.BuiltinTeamAdapter(p.Adapter) == agentprofile.TeamOpenCode {
		plugin := url.URL{Scheme: "file", Path: path.Join(path.Dir(team.File), agentbox.OpenCodeReminderFolder)}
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
	return applyRequiredEnv(launch, argv, unset...)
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

	if resume {
		plugins = append(plugins, features.OpenCodeResumeServer)
	}
	if delivery {
		plugins = append(plugins, features.OpenCodeDeliveryServer)
		out.RequiredEnv[openCodeResumeEnv] = resumeID
	}
	if merged, ok := openCodeConfigPlugins(out.RequiredEnv[openCodeConfigEnv], plugins...); ok {
		out.RequiredEnv[openCodeConfigEnv] = merged
	}
	return &out
}

// openCodeConfigPlugins puts yoloctl's plugin folders before the profile's
// own entries, so that an entry of the profile that switches a plugin off
// still wins. OpenCode reads a version 1 list ("plugin") before "plugins";
// a profile that has one gets the folders there.
func openCodeConfigPlugins(content string, folders ...string) (string, bool) {
	config, ok := openCodeConfig(content)
	if !ok {
		return "", false
	}
	lists := make(map[string][]json.RawMessage)
	first := "plugins"
	for _, name := range []string{"plugins", "plugin"} {
		raw, ok := config[name]
		if !ok {
			continue
		}
		var list []json.RawMessage
		if json.Unmarshal(raw, &list) != nil {
			return "", false
		}
		lists[name], first = list, name
	}
	own := slices.Concat(lists["plugin"], lists["plugins"])
	var plugins []json.RawMessage
	for _, folder := range folders {
		if slices.ContainsFunc(own, func(raw json.RawMessage) bool { return openCodePluginPackage(raw) == folder }) {
			continue
		}
		entry, _ := json.Marshal(folder)
		plugins = append(plugins, entry)
	}
	if len(plugins) == 0 {
		return content, true
	}
	config[first], _ = json.Marshal(append(plugins, lists[first]...))
	raw, err := json.Marshal(config)
	return string(raw), err == nil
}

// openCodePluginPackage names what an entry loads: the string itself, or the
// package of an entry with options. Version 1 wrote that one as a pair.
func openCodePluginPackage(raw json.RawMessage) string {
	var name string
	if json.Unmarshal(raw, &name) == nil {
		return name
	}
	var entry struct {
		Package string `json:"package"`
	}
	if json.Unmarshal(raw, &entry) == nil {
		return entry.Package
	}
	var pair []json.RawMessage
	if json.Unmarshal(raw, &pair) == nil && len(pair) > 0 {
		_ = json.Unmarshal(pair[0], &name)
	}
	return name
}

func openCodeConfig(content string) (map[string]json.RawMessage, bool) {
	config := make(map[string]json.RawMessage)
	if content == "" {
		return config, true
	}
	return config, json.Unmarshal([]byte(content), &config) == nil && config != nil
}

// openCodeModelProfile gives OpenCode the request as its default model, in a
// copy of the profile's inline configuration. key is provider/model, and only
// its first slash separates the two. A profile with its own default keeps it.
func openCodeModelProfile(profile *agentprofile.Profile, key, variant string) (*agentprofile.Profile, bool) {
	config, ok := openCodeConfig(profile.RequiredEnv[openCodeConfigEnv])
	if _, own := config["model"]; !ok || own {
		return profile, false
	}
	provider, id, _ := strings.Cut(key, "/")
	model := map[string]json.RawMessage{
		"providerID": literalOpenCodeConfigString(provider),
		"model":      literalOpenCodeConfigString(id),
	}
	if variant != "" {
		model["variant"] = literalOpenCodeConfigString(variant)
	}
	config["model"], _ = json.Marshal(model)
	raw, _ := json.Marshal(config)
	launch := *profile
	launch.RequiredEnv = maps.Clone(profile.RequiredEnv)
	if launch.RequiredEnv == nil {
		launch.RequiredEnv = make(map[string]string)
	}
	launch.RequiredEnv[openCodeConfigEnv] = string(raw)
	return &launch, true
}

// Both OpenCode's config substitution and the launch environment process
// braces before JSON decoding. Keep generated strings literal.
func literalOpenCodeConfigString(value string) json.RawMessage {
	raw, _ := json.Marshal(value)
	return bytes.ReplaceAll(raw, []byte("{"), []byte(`\u007b`))
}
