package main

import (
	"encoding/json"
	"maps"
	"slices"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/features"
)

// openCodeResumeEnv names, for the chat delivery plugin, the root this
// launch resumes: the exact ID passed to opencode --session, or empty on a
// fresh launch. The plugin restores a saved listener only for that root.
const openCodeResumeEnv = "YOLOCTL_OPENCODE_RESUME_ID"

func openCodeLaunchProfile(p *agentprofile.Profile, cfg *agentbox.Config, observed bool, resumeID string) *agentprofile.Profile {
	if p.Session.RecordIDFormat() != agentprofile.SessionIDFormatOpenCode {
		return p
	}
	resume := observed && p.PushFeature() == features.OpenCodeObserveFeature
	delivery := slices.Contains(cfg.Features, "yolo.chat.skill") || slices.Contains(p.RequiresFeatures, "yolo.chat.skill")
	if !resume && !delivery {
		return p
	}
	out := *p
	out.LaunchEnv = maps.Clone(p.LaunchEnv)
	if out.LaunchEnv == nil {
		out.LaunchEnv = make(map[string]string)
	}

	if resume {
		const tui = "OPENCODE_TUI_CONFIG"
		if _, set := cfg.Env[tui]; !set {
			if _, set := out.LaunchEnv[tui]; !set {
				out.LaunchEnv[tui] = features.OpenCodeTUIConfig
			}
		}
	}
	const config = "OPENCODE_CONFIG_CONTENT"
	var plugins []string
	if resume {
		plugins = append(plugins, features.OpenCodeResumeServer)
	}
	if delivery {
		plugins = append(plugins, features.OpenCodeDeliveryServer)
		out.LaunchEnv[openCodeResumeEnv] = resumeID
	}
	if merged, ok := openCodeConfigPlugin(out.LaunchEnv[config], plugins...); ok {
		out.LaunchEnv[config] = merged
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
