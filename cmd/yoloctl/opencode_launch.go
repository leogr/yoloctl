package main

import (
	"encoding/json"
	"maps"
	"slices"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/features"
)

func openCodeLaunchProfile(p *agentprofile.Profile, cfg *agentbox.Config, observed bool) *agentprofile.Profile {
	if !observed || p.Session.RecordIDFormat() != agentprofile.SessionIDFormatOpenCode ||
		p.PushFeature() != features.OpenCodeObserveFeature {
		return p
	}
	out := *p
	out.LaunchEnv = maps.Clone(p.LaunchEnv)
	if out.LaunchEnv == nil {
		out.LaunchEnv = make(map[string]string)
	}

	const tui = "OPENCODE_TUI_CONFIG"
	if _, set := cfg.Env[tui]; !set {
		if _, set := out.LaunchEnv[tui]; !set {
			out.LaunchEnv[tui] = features.OpenCodeTUIConfig
		}
	}
	const config = "OPENCODE_CONFIG_CONTENT"
	if merged, ok := openCodeConfigPlugin(out.LaunchEnv[config], features.OpenCodeResumeServer); ok {
		out.LaunchEnv[config] = merged
	}
	return &out
}

func openCodeConfigPlugin(content, plugin string) (string, bool) {
	config := make(map[string]json.RawMessage)
	if content != "" && (json.Unmarshal([]byte(content), &config) != nil || config == nil) {
		return "", false
	}
	var plugins []json.RawMessage
	if raw, ok := config["plugin"]; ok && json.Unmarshal(raw, &plugins) != nil {
		return "", false
	}
	entry, _ := json.Marshal(plugin)
	if !slices.ContainsFunc(plugins, func(raw json.RawMessage) bool {
		var uri string
		if json.Unmarshal(raw, &uri) != nil {
			var tuple []json.RawMessage
			if json.Unmarshal(raw, &tuple) == nil && len(tuple) > 0 {
				_ = json.Unmarshal(tuple[0], &uri)
			}
		}
		return uri == plugin
	}) {
		plugins = append(plugins, entry)
	}
	config["plugin"], _ = json.Marshal(plugins)
	raw, err := json.Marshal(config)
	return string(raw), err == nil
}
