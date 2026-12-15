package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/boxskills"
)

func TestDefaultPromptOnManagedLaunch(t *testing.T) {
	cfg := &agentbox.Config{Name: "coder", Agent: "claude", Role: "coordinator", NoTeamSkill: true, Features: []string{"yolo.chat.skill"}}
	track, err := agentprofile.Lookup(cfg.Agent)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	program := "#!/bin/sh\nprintf '%s\\n' \"${YOLOCTL_PROMPT_FILE-unset}\" \"${AIRC_DELIVERY_WAKE-unset}\" \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, cfg.Agent), []byte(program), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv(boxskills.PromptEnv, boxskills.PromptFile("other-box"))
	check := func(argv []string, want string) []string {
		t.Helper()
		out, err := exec.Command(argv[0], argv[1:]...).Output()
		if err != nil {
			t.Fatal(err)
		}
		path, args, _ := strings.Cut(string(out), "\n")
		if path != want {
			t.Fatalf("managed child got %q, want %q", path, want)
		}
		wake, args, _ := strings.Cut(args, "\n")
		if wake != "messages" {
			t.Fatalf("managed child wake = %q", wake)
		}
		return strings.Split(strings.TrimSpace(args), "\n")
	}
	const id = "51d23e73-9e62-4a3a-87fd-fd044f543fd7"
	for _, optOut := range []bool{false, true} {
		cfg.NoDefaultPrompt = optOut
		want := boxskills.PromptFile(cfg.Name)
		if optOut {
			want = "unset"
		}
		untracked, _, err := resolveSessionArgv(t.Context(), cfg)
		if err != nil {
			t.Fatal(err)
		}
		p, unset, err := agentPromptProfile(cfg, track)
		if err != nil {
			t.Fatal(err)
		}
		for _, kind := range []string{agentsession.KindAssign, agentsession.KindResume} {
			argv, err := agentsession.Argv(p, kind, id, cfg.AgentExtraArgs)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Contains(check(agentLaunchArgv(p, cfg, true, id, argv, agentbox.TeamLaunch{}, unset...), want), id) {
				t.Fatalf("%s opt-out %t: unexpected argv %v", kind, optOut, argv)
			}
		}
		check(untracked, want)
	}
	if _, changed := track.RequiredEnv[boxskills.PromptEnv]; changed {
		t.Fatal("adjusting launch environment mutated the agent profile")
	}
}

func TestDefaultPromptOptOutUnsetsCustomRoute(t *testing.T) {
	const key = "CUSTOM_INSTRUCTIONS"
	cfg := &agentbox.Config{Name: "coder", NoDefaultPrompt: true}
	p := &agentprofile.Profile{
		DefaultPrompt: &agentprofile.DefaultPromptSpec{Env: key},
		RequiredEnv:   map[string]string{key: "profile", boxskills.PromptEnv: "profile", "OTHER": "keep"},
	}
	t.Setenv(key, "inherited")
	t.Setenv(boxskills.PromptEnv, "inherited")
	profile, unset, err := agentPromptProfile(cfg, p)
	if err != nil {
		t.Fatal(err)
	}
	argv := applyRequiredEnv(profile, []string{"sh", "-c", `printf '%s\n' "${CUSTOM_INSTRUCTIONS-unset}" "${YOLOCTL_PROMPT_FILE-unset}" "$OTHER"`}, unset...)
	out, err := exec.Command(argv[0], argv[1:]...).Output()
	if err != nil || string(out) != "unset\nunset\nkeep\n" {
		t.Fatalf("managed child: %q, %v", out, err)
	}
}
