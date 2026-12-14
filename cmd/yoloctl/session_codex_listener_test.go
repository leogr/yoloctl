package main

import (
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
)

func TestCodexResumeListenerAdmission(t *testing.T) {
	const thread = "7c9e6679-7425-40de-944b-e07fc1f90ae7"
	for _, tc := range []struct {
		name, agent, saved, optOut string
		privileged, fresh, recipe  bool
		want                       bool
	}{
		{name: "default on", agent: "codex", saved: thread, want: true},
		{name: "old opt-in value", agent: "codex", saved: thread, optOut: "1", want: true},
		{name: "opt-out", agent: "codex", saved: thread, optOut: "0"},
		{name: "new-session flag", agent: "codex", saved: thread, fresh: true},
		{name: "new-session recipe", agent: "codex", saved: thread, recipe: true},
		{name: "fresh or untracked", agent: "codex"},
		{name: "invalid ID", agent: "codex", saved: "last"},
		{name: "privileged", agent: "codex", saved: thread, privileged: true},
		{name: "custom profile", agent: "my-codex", saved: thread},
		{name: "other built-in", agent: "claude", saved: thread},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			cfg := &agentbox.Config{Name: "worker", Agent: tc.agent, Privileged: tc.privileged}
			if tc.optOut != "" {
				cfg.Env = map[string]agentbox.EnvVar{"YOLOCTL_CODEX_AIRC_AUTOSTART": {Literal: tc.optOut}}
			}
			if tc.recipe {
				ctx = withNewSessionListenerOwner(ctx, cfg.Name)
			}
			if got := codexResumeEligible(ctx, cfg, tc.fresh, tc.saved); got != tc.want {
				t.Fatalf("eligible = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestCodexResumeListenerWakeFromDeclaration(t *testing.T) {
	t.Setenv(aircDeliveryWakeEnv, "all")
	cfg := &agentbox.Config{}
	if wake, valid := codexResumeWake(cfg); !valid || wake != "mentions" {
		t.Fatalf("absent setting: %q, valid=%v", wake, valid)
	}
	cfg.Role = "coordinator"
	if wake, valid := codexResumeWake(cfg); !valid || wake != "messages" {
		t.Fatalf("absent setting for coordinator: %q, valid=%v", wake, valid)
	}
	for _, value := range []string{"mentions", "messages", "all", "", "invalid"} {
		cfg.Env = map[string]agentbox.EnvVar{aircDeliveryWakeEnv: {Literal: value}}
		wake, valid := codexResumeWake(cfg)
		want := value == "mentions" || value == "messages" || value == "all"
		if valid != want || valid && wake != value {
			t.Fatalf("setting %q: %q, valid=%v", value, wake, valid)
		}
	}
}
