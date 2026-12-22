package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
)

func TestClaudeManagedAndExplicitLoginUseTheSameNativeProfileTree(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	profile, err := agentprofile.Lookup("claude")
	if err != nil {
		t.Fatal(err)
	}
	leaf := t.TempDir()
	profile.StateContainerPath = leaf
	program := filepath.Join(t.TempDir(), "fake-agent")
	if err := os.WriteFile(program, []byte("#!/bin/sh\nset -eu\n: \"${ANTHROPIC_CONFIG_DIR:?profile directory required}\"\nmkdir -p \"$ANTHROPIC_CONFIG_DIR\"\nprintf 'synthetic-profile' > \"$ANTHROPIC_CONFIG_DIR/selected\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	managed := applyRequiredEnv(profile, []string{program})
	direct := []string{"env", "CLAUDE_CONFIG_DIR=" + leaf, "ANTHROPIC_CONFIG_DIR=" + leaf + "/anthropic", program}
	for _, argv := range [][]string{managed, direct} {
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("profile selection fixture: %v: %s", err, out)
		}
		got, err := os.ReadFile(filepath.Join(leaf, "anthropic/selected"))
		if err != nil || string(got) != "synthetic-profile" {
			t.Fatal("managed and explicit invocation selected different storage", err)
		}
	}
	// Bare exec intentionally does not acquire a profile launch prefix.
	bare := exec.Command(program)
	bare.Env = []string{"PATH=" + os.Getenv("PATH")}
	if err := bare.Run(); err == nil {
		t.Fatal("bare direct exec silently acquired managed profile configuration")
	}
}

func TestApplyLaunchEnv(t *testing.T) {
	claude := &agentprofile.Profile{
		Name:               "claude",
		Command:            "claude",
		StateContainerPath: "/home/sandbox/.claude",
		RequiredEnv:        map[string]string{"CLAUDE_CONFIG_DIR": "{{state_dir}}"},
	}
	multi := &agentprofile.Profile{
		Name:               "multi",
		StateContainerPath: "/home/sandbox/.claude",
		// Two keys, declared out of order, to prove sorted output.
		RequiredEnv: map[string]string{"ZED": "z", "ABC": "{{state_dir}}/sub"},
	}
	bare := &agentprofile.Profile{Name: "codex", Command: "codex"} // no required_env

	cases := []struct {
		name    string
		profile *agentprofile.Profile
		argv    []string
		want    []string
	}{
		{
			"claude collapse",
			claude,
			[]string{"claude", "--dangerously-skip-permissions"},
			[]string{"env", "CLAUDE_CONFIG_DIR=/home/sandbox/.claude", "claude", "--dangerously-skip-permissions"},
		},
		{
			"sorted keys + token expansion mid-value",
			multi,
			[]string{"claude"},
			[]string{"env", "ABC=/home/sandbox/.claude/sub", "ZED=z", "claude"},
		},
		{"no required_env is a passthrough", bare, []string{"codex", "--foo"}, []string{"codex", "--foo"}},
		{"nil profile is a passthrough", nil, []string{"bash"}, []string{"bash"}},
		{"empty required_env is a passthrough", &agentprofile.Profile{RequiredEnv: map[string]string{}}, []string{"sh"}, []string{"sh"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := applyRequiredEnv(c.profile, c.argv); !reflect.DeepEqual(got, c.want) {
				t.Errorf("applyRequiredEnv() = %v, want %v", got, c.want)
			}
		})
	}
}

// The prefix must not alias or mutate the caller's argv slice — both
// run.go and session_client.go reuse the base argv elsewhere.
func TestApplyLaunchEnv_DoesNotMutateInput(t *testing.T) {
	p := &agentprofile.Profile{
		StateContainerPath: "/home/sandbox/.claude",
		RequiredEnv:        map[string]string{"CLAUDE_CONFIG_DIR": "{{state_dir}}"},
	}
	argv := []string{"claude", "--flag"}
	_ = applyRequiredEnv(p, argv)
	if !reflect.DeepEqual(argv, []string{"claude", "--flag"}) {
		t.Errorf("applyRequiredEnv mutated its input argv: %v", argv)
	}
}

func TestResolveSessionArgv_AppendsAgentExtraArgs(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	cfg := &agentbox.Config{
		Name:           "coder",
		Agent:          "claude",
		AgentExtraArgs: []string{"--model", "opus"},
	}
	got, _, err := resolveSessionArgv(t.Context(), cfg)
	if err != nil {
		t.Fatalf("resolveSessionArgv: %v", err)
	}
	want := []string{
		"env", "-u", "YOLOCTL_PROMPT_FILE", "-u", teamSelectorEnv,
		"ANTHROPIC_CONFIG_DIR=/home/sandbox/.claude/anthropic",
		"CLAUDE_CONFIG_DIR=/home/sandbox/.claude",
		"DISABLE_AUTOUPDATER=1",
		"env", "-u", "YOLOCTL_AGENT_GEN", "-u", "YOLOCTL_AGENT_LAUNCH",
		"claude",
		"--dangerously-skip-permissions",
		"--model",
		"opus",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("resolveSessionArgv() = %v, want %v", got, want)
	}
}
