package main

import (
	"encoding/json"
	"fmt"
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
	"github.com/leogr/yoloctl/internal/features"
	"github.com/leogr/yoloctl/internal/session"
)

func TestDefaultPromptOnManagedLaunch(t *testing.T) {
	cfg := &agentbox.Config{Name: "coder", Agent: "claude", Role: "coordinator", Features: []string{"yolo.chat.skill"}}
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
	for _, legacy := range []bool{false, true} {
		launch := agentbox.PromptLaunch{File: boxskills.PromptFile(cfg.Name), Version: agentbox.PromptTextVersion("solo"), Role: cfg.Role}
		copy := *track
		copy.DefaultPrompt = &agentprofile.DefaultPromptSpec{Env: boxskills.PromptEnv}
		want := boxskills.PromptFile(cfg.Name)
		if legacy {
			launch = agentbox.PromptLaunch{}
			want = "unset"
		}
		untracked, _, err := resolveSessionArgv(t.Context(), cfg)
		if err != nil {
			t.Fatal(err)
		}
		p, unset, err := sessionPromptProfile(cfg, &copy, launch)
		if err != nil {
			t.Fatal(err)
		}
		for _, kind := range []string{agentsession.KindAssign, agentsession.KindResume} {
			argv, err := agentsession.Argv(p, kind, id, cfg.AgentExtraArgs)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Contains(check(agentLaunchArgv(p, cfg, true, id, argv, agentbox.PromptLaunch{}, unset...), want), id) {
				t.Fatalf("%s legacy %t: unexpected argv %v", kind, legacy, argv)
			}
		}
		check(untracked, "unset")
	}
	if _, changed := track.RequiredEnv[boxskills.PromptEnv]; changed {
		t.Fatal("adjusting launch environment mutated the agent profile")
	}
}

func TestDefaultPromptCustomRoute(t *testing.T) {
	const key = "CUSTOM_INSTRUCTIONS"
	cfg := &agentbox.Config{Name: "coder"}
	p := &agentprofile.Profile{
		DefaultPrompt: &agentprofile.DefaultPromptSpec{Env: key},
		RequiredEnv:   map[string]string{key: "profile", boxskills.PromptEnv: "profile", "OTHER": "keep"},
	}
	t.Setenv(key, "inherited")
	t.Setenv(boxskills.PromptEnv, "inherited")
	profile, unset, err := sessionPromptProfile(cfg, p, agentbox.PromptLaunch{File: boxskills.PromptFile(cfg.Name)})
	if err != nil {
		t.Fatal(err)
	}
	argv := applyRequiredEnv(profile, []string{"sh", "-c", `printf '%s\n' "${CUSTOM_INSTRUCTIONS-unset}" "${YOLOCTL_PROMPT_FILE-unset}" "$OTHER"`}, unset...)
	out, err := exec.Command(argv[0], argv[1:]...).Output()
	if err != nil || string(out) != boxskills.PromptFile(cfg.Name)+"\nunset\nkeep\n" {
		t.Fatalf("managed child: %q, %v", out, err)
	}
}

// Observe the final arguments after both the environment and recipe shells.
// Substitute only a readable path for the installed recipe extension.
func TestPiModelWithStablePromptAndRecipe(t *testing.T) {
	dir := t.TempDir()
	program := filepath.Join(dir, "pi")
	if err := os.WriteFile(program, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, mode := range []string{agentbox.ModeSolo, agentbox.ModeTeam} {
		for _, binding := range []string{"", "fixture"} {
			cfg := &agentbox.Config{Name: "coder", Agent: "pi", Model: "ONE/a/b", Effort: "high", AgentExtraArgs: []string{"--", "auth", "--models", "a,b"}}
			if mode == agentbox.ModeTeam {
				cfg.Features = []string{boxskills.TeamFeature}
			}
			launch := agentbox.PromptLaunch{File: boxskills.PromptFile(cfg.Name), Version: agentbox.PromptTextVersion(mode), Role: cfg.Role}
			argv, selection, err := resolveSessionArgvWithPiBinding(t.Context(), cfg, binding, launch)
			if err != nil || selection == nil || selection.Source != "pi argv" {
				t.Fatalf("launch %q: %+v %v", argv, selection, err)
			}
			want := []string{"--provider", "ONE", "--model", "a/b", "--thinking", "high", "-e", boxskills.PromptDir(cfg.Name) + "/pi.mjs"}
			if binding != "" {
				i := slices.Index(argv, features.PiRecipeExtension)
				if i < 0 {
					t.Fatal("missing recipe extension")
				}
				argv[i] = program
				want = slices.Concat([]string{"--extension", program}, want)
			}
			want = append(want, cfg.AgentExtraArgs...)
			out, err := exec.CommandContext(t.Context(), argv[0], argv[1:]...).CombinedOutput()
			if err != nil || string(out) != strings.Join(want, "\n")+"\n" {
				t.Fatalf("%s binding %q: %v, got %q want %q", mode, binding, err, out, want)
			}
		}
	}
}

func TestOpenCodeModelWithStablePrompt(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "opencode"), []byte("#!/bin/sh\nprintf '%s\\n' \"$OPENCODE_CONFIG_CONTENT\" \"$AIRC_DELIVERY_WAKE\" \"$@\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, mode := range []string{agentbox.ModeSolo, agentbox.ModeTeam} {
		cfg := &agentbox.Config{Name: "coder", Agent: "opencode", Model: "provider/nested/model", Effort: "high", Role: "coordinator"}
		if mode == agentbox.ModeTeam {
			cfg.Features = []string{boxskills.TeamFeature}
		}
		launch := agentbox.PromptLaunch{File: boxskills.PromptFile(cfg.Name), Version: agentbox.PromptTextVersion(mode), Role: cfg.Role}
		argv, selection, err := resolveSessionArgvWithPiBinding(t.Context(), cfg, "", launch)
		if err != nil || selection == nil || selection.Source != "opencode argv and agent.build config" {
			t.Fatalf("launch %q selection %+v: %v", argv, selection, err)
		}
		out, err := exec.CommandContext(t.Context(), argv[0], argv[1:]...).CombinedOutput()
		if err != nil {
			t.Fatalf("launch %q: %v", out, err)
		}
		lines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
		var config struct {
			Instructions []string
			Agent        map[string]map[string]string
			Plugin       []string
		}
		if err := json.Unmarshal([]byte(lines[0]), &config); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(config.Instructions, []string{launch.File}) || config.Agent["build"]["model"] != cfg.Model || config.Agent["build"]["variant"] != cfg.Effort || !slices.Equal(lines[2:], []string{"--model", cfg.Model, "--auto"}) {
			t.Fatalf("%s: %q", mode, out)
		}
		if mode == agentbox.ModeTeam && (lines[1] != "messages" || !slices.Contains(config.Plugin, features.OpenCodeDeliveryServer)) {
			t.Fatalf("missing team delivery: %q", out)
		}
	}
}

// The stand-in verifies the required environment and prints the final native
// arguments. A readable recipe path exercises the shell's extension branch.
func piArgumentRecorder(t *testing.T) func(*testing.T, []string, []string) {
	t.Helper()
	dir := t.TempDir()
	program := filepath.Join(dir, "pi")
	if err := os.WriteFile(program, []byte("#!/bin/sh\n[ \"$PI_CODING_AGENT_DIR\" = /home/sandbox/.pi/agent ] || exit 1\nprintf '%s\\n' \"$@\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func(t *testing.T, argv, want []string) {
		t.Helper()
		argv = slices.Clone(argv)
		if i := slices.Index(argv, features.PiRecipeExtension); i >= 0 {
			argv[i] = program
		}
		out, err := exec.CommandContext(t.Context(), argv[0], argv[1:]...).CombinedOutput()
		if err != nil || string(out) != strings.ReplaceAll(strings.Join(want, "\n"), features.PiRecipeExtension, program)+"\n" {
			t.Fatalf("Pi arguments %q (%v), want %q", out, err, want)
		}
	}
}

func checkPiCommandSelection(t *testing.T, selection *session.ModelSelection, requested bool) {
	t.Helper()
	const reason = "For this launch, --agent-session=unmanaged was in effect. yoloctl left out the saved model and effort."
	if !requested && selection != nil || requested && (selection == nil || *selection != (session.ModelSelection{Reason: reason})) {
		t.Fatalf("command selection %+v, requested=%t", selection, requested)
	}
}

func TestPiManualCommandPosition(t *testing.T) {
	check := piArgumentRecorder(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	p, err := agentprofile.Lookup("pi")
	if err != nil {
		t.Fatal(err)
	}
	p.Name = "pi-dir"
	p.DefaultArgs = []string{"--agent-dir"}
	if err := p.Save(); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{agentbox.ModeSolo, agentbox.ModeTeam} {
		for _, binding := range []string{"", "fixture"} {
			for _, requested := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/binding=%t/request=%t", mode, binding != "", requested), func(t *testing.T) {
					cfg := &agentbox.Config{Name: "coder", Agent: "pi", AgentSession: &agentbox.AgentSession{Default: agentbox.AgentSessionUnmanaged}}
					if requested {
						cfg.Model, cfg.Effort = "one/model-a", "high"
					}
					if mode == agentbox.ModeTeam {
						cfg.Features = []string{boxskills.TeamFeature}
					}
					launch := agentbox.PromptLaunch{File: boxskills.PromptFile(cfg.Name), Version: agentbox.PromptTextVersion(mode)}
					for _, verb := range []string{"auth", "mcp", "config", "install", "remove", "uninstall", "update", "list", "split"} {
						cfg.AgentExtraArgs = []string{verb}
						var want []string
						if binding != "" {
							want = append(want, "--extension", features.PiRecipeExtension)
						}
						if verb == "split" {
							cfg.Agent = p.Name
							cfg.AgentExtraArgs = []string{"custom path", "auth"}
							want = append(want, p.DefaultArgs...)
						}
						argv, selection, err := resolveSessionArgvWithPiBinding(t.Context(), cfg, binding, launch)
						if err != nil {
							t.Fatal(err)
						}
						checkPiCommandSelection(t, selection, requested)
						want = append(want, "-e", boxskills.PromptDir(cfg.Name)+"/pi.mjs")
						check(t, argv, append(want, cfg.AgentExtraArgs...))
					}
				})
			}
		}
	}
}
