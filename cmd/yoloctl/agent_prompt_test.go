package main

import (
	"slices"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/boxskills"
)

func TestDefaultPromptOnManagedLaunch(t *testing.T) {
	cfg := &agentbox.Config{Agent: "claude", NoTeamSkill: true}
	track, err := agentprofile.Lookup(cfg.Agent)
	if err != nil {
		t.Fatal(err)
	}
	const id = "51d23e73-9e62-4a3a-87fd-fd044f543fd7"
	for _, optOut := range []bool{false, true} {
		cfg.NoDefaultPrompt = optOut
		untracked, err := resolveSessionArgv("dev", cfg)
		if err != nil {
			t.Fatal(err)
		}
		p, err := agentPromptProfile(cfg, track)
		if err != nil {
			t.Fatal(err)
		}
		for _, kind := range []string{agentsession.KindAssign, agentsession.KindResume} {
			argv, err := agentsession.Argv(p, kind, id, cfg.AgentExtraArgs)
			if err != nil {
				t.Fatal(err)
			}
			if slices.Contains(argv, boxskills.PromptFile) == optOut || !slices.Contains(argv, id) {
				t.Fatalf("%s opt-out %t: unexpected argv %v", kind, optOut, argv)
			}
		}
		if slices.Contains(untracked, boxskills.PromptFile) == optOut {
			t.Fatalf("untracked opt-out %t: unexpected argv %v", optOut, untracked)
		}
	}
	if slices.Contains(track.DefaultArgs, boxskills.PromptFile) {
		t.Fatal("adjusting launch arguments mutated the agent profile")
	}
}
