package main

import (
	"maps"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/boxrole"
)

func TestChatWakeForRole(t *testing.T) {
	for _, tc := range []struct{ role, wake string }{
		{"manager", "messages"}, {"coordinator", "messages"},
		{boxrole.BuiltinRoot + "/manager", "messages"}, {boxrole.BuiltinRoot + "/coordinator", "messages"},
		{"architect", "mentions"}, {"dev", "mentions"}, {"devops", "mentions"}, {"researcher", "mentions"},
		{"", "mentions"}, {"/workdir/project/coordinator", "mentions"},
	} {
		if got := chatWakeForRole(tc.role); got != tc.wake {
			t.Errorf("role %q: wake = %q, want %q", tc.role, got, tc.wake)
		}
	}
	cfg := &agentbox.Config{DefaultRole: &boxrole.Snapshot{Source: "manager", Text: "Legacy role text"}}
	if got := chatWakeForRole(cfg.Role); got != "mentions" {
		t.Fatalf("legacy role text: wake = %q", got)
	}
}

func TestAgentLaunchWake(t *testing.T) {
	for _, tc := range []struct {
		name, agent, role, want              string
		boxFeature, profileFeature, observed bool
	}{
		{name: "claude feature", agent: "claude", role: "manager", boxFeature: true, want: "messages"},
		{name: "claude profile feature", agent: "claude", role: "dev", profileFeature: true, want: "mentions"},
		{name: "opencode tracked", agent: "opencode", role: "coordinator", boxFeature: true, observed: true, want: "messages"},
		{name: "opencode untracked", agent: "opencode", role: "devops", boxFeature: true, want: "mentions"},
		{name: "pi", agent: "pi", role: "coordinator", boxFeature: true, want: "messages"},
		{name: "pi without chat", agent: "pi", role: "coordinator"},
		{name: "codex handled separately", agent: "codex", role: "manager", boxFeature: true},
		{name: "agy handled separately", agent: "agy", role: "manager", boxFeature: true},
		{name: "copied profile", agent: "local-claude", role: "manager", boxFeature: true, want: "messages"},
		{name: "profile without adapter", agent: "plain-claude", role: "manager", boxFeature: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name := tc.agent
			if name == "local-claude" || name == "plain-claude" {
				name = "claude"
			}
			p, err := agentprofile.Lookup(name)
			if err != nil {
				t.Fatal(err)
			}
			p.Name = tc.agent
			if tc.agent == "plain-claude" {
				p.Adapter = ""
			}
			cfg := &agentbox.Config{Agent: tc.agent, Role: tc.role}
			if tc.boxFeature {
				cfg.Features = []string{"yolo.chat.skill"}
			}
			if tc.profileFeature {
				p.RequiresFeatures = append(p.RequiresFeatures, "yolo.chat.skill")
			}
			before := maps.Clone(p.RequiredEnv)
			launch := agentLaunchProfile(p, cfg, tc.observed, "saved")
			if got := launch.RequiredEnv[aircDeliveryWakeEnv]; got != tc.want {
				t.Fatalf("launch wake = %q, want %q", got, tc.want)
			}
			if !maps.Equal(p.RequiredEnv, before) {
				t.Fatalf("shared profile settings changed: %v", p.RequiredEnv)
			}
		})
	}
}
