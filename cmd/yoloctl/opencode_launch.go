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

func openCodeObserved(p *agentprofile.Profile, observed bool) bool {
	return observed && p.Session.RecordIDFormat() == agentprofile.SessionIDFormatOpenCode &&
		p.PushFeature() == features.OpenCodeObserveFeature
}

func openCodeLaunchArgv(p *agentprofile.Profile, cfg *agentbox.Config, observed bool, resumeID string, argv []string, unset ...string) []string {
	argv = applyRequiredEnv(openCodeLaunchProfile(p, cfg, observed, resumeID), argv, unset...)
	if !openCodeObserved(p, observed) {
		return argv
	}
	// The child already has its applied workload environment. An empty value
	// is intentional. The required prefix in argv still runs last.
	return append([]string{"/bin/sh", "-c", `export OPENCODE_TUI_CONFIG="${OPENCODE_TUI_CONFIG-$1}"; shift; exec "$@"`, "sh", features.OpenCodeTUIConfig}, argv...)
}

func openCodeLaunchProfile(p *agentprofile.Profile, cfg *agentbox.Config, observed bool, resumeID string) *agentprofile.Profile {
	if p.Session.RecordIDFormat() != agentprofile.SessionIDFormatOpenCode {
		return p
	}
	resume := openCodeObserved(p, observed)
	delivery := slices.Contains(cfg.Features, "yolo.chat.skill") || slices.Contains(p.RequiresFeatures, "yolo.chat.skill")
	if !resume && !delivery {
		return p
	}
	out := *p
	out.RequiredEnv = maps.Clone(p.RequiredEnv)
	if out.RequiredEnv == nil {
		out.RequiredEnv = make(map[string]string)
	}

	const config = "OPENCODE_CONFIG_CONTENT"
	var plugins []string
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
