package features

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
)

// Keep the Claude recipe and managed hook contract exact.
func TestAgentObserveClaudeRecipeMatchesContract(t *testing.T) {
	golden, err := os.ReadFile(filepath.Join("testdata", "agent-observe-claude.Dockerfile"))
	if err != nil {
		t.Fatal(err)
	}
	if got := agentObserveInstallDockerfile(); got != string(golden) {
		t.Fatalf("the Claude recipe changed:\n%s", got)
	}
}

// The System-layer config holds only the hooks table, in Codex's schema
// (config/src/hook_config.rs): the reporter, the SessionStart prompt and the
// synchronous team file reminder on SessionStart and UserPromptSubmit.
func TestAgentObserveCodexHooksTOML(t *testing.T) {
	type handler struct {
		Type    string `toml:"type"`
		Command string `toml:"command"`
		Async   bool   `toml:"async"`
		Timeout int    `toml:"timeout"`
	}
	type group struct {
		Matcher *string   `toml:"matcher"`
		Hooks   []handler `toml:"hooks"`
	}
	var cfg struct {
		Hooks map[string][]group `toml:"hooks"`
	}
	dec := toml.NewDecoder(strings.NewReader(agentObserveCodexTOML()))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		t.Fatal(err)
	}
	var events []string
	for event, groups := range cfg.Hooks {
		events = append(events, event)
		want := 1
		switch event {
		case "SessionStart":
			want = 3
		case "UserPromptSubmit":
			want = 2
		}
		if len(groups) != 1 || groups[0].Matcher != nil || len(groups[0].Hooks) != want {
			t.Fatalf("%s: want one unmatched group with %d hook(s), got %+v", event, want, groups)
		}
		if event == "SessionStart" {
			if prompt := groups[0].Hooks[1]; prompt != (handler{Type: "command", Command: agentPromptHook}) {
				t.Fatalf("SessionStart prompt must be synchronous: %+v", prompt)
			}
		}
		if event == "SessionStart" || event == "UserPromptSubmit" {
			facts := handler{Type: "command", Command: "/opt/yoloctl/box-programs/yolo-team facts --hook codex"}
			if got := groups[0].Hooks[want-1]; got != facts {
				t.Fatalf("%s: the team file reminder must be synchronous and last: %+v", event, got)
			}
		}
		h := groups[0].Hooks[0]
		if h.Type != "command" || h.Command != agentObserveCodexHook {
			t.Fatalf("%s: hook %+v", event, h)
		}
		// Codex runs an async SessionEnd synchronously; it is bounded instead.
		if event == "SessionEnd" {
			if h.Async || h.Timeout != 2 {
				t.Fatalf("SessionEnd must be synchronous with a 2 s timeout: %+v", h)
			}
		} else if !h.Async || h.Timeout != 0 {
			t.Fatalf("%s must be async: %+v", event, h)
		}
	}
	slices.Sort(events)
	if want := slices.Sorted(slices.Values(agentObserveCodexEvents)); !slices.Equal(events, want) {
		t.Fatalf("hook events %v, want %v", events, want)
	}
}

func TestAgentObserveCodexInstall(t *testing.T) {
	recipe, script := installScript(t, "yolo.agent.observe-codex")
	runLinks(t, script, agentObserveCodexHook, AgentObserveCodexQuery, agentPromptHook)
	if strings.Contains(recipe, "/home/sandbox") || strings.Contains(recipe, ".codex/") || strings.Contains(recipe, "hooks.json") {
		t.Fatal("the feature must not write the shared account leaf")
	}
	// The quoted heredoc writes the config byte for byte.
	tail := script[strings.Index(script, "cat > "+agentObserveCodexConfig):]
	path := filepath.Join(t.TempDir(), "config.toml")
	if out, err := exec.Command("sh", "-c", strings.Replace(tail, agentObserveCodexConfig, path, 1)).CombinedOutput(); err != nil {
		t.Fatalf("writing the config failed: %v\n%s", err, out)
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, []byte(agentObserveCodexTOML())) {
		t.Fatalf("installed config differs:\n%s", got)
	}
}
