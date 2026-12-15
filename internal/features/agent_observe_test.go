package features

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// The drop-in is the finished file: the contract hooks plus the question and
// permission groups the Python reporter's `--configure` added at build time.
// Its JSON value is the one that step wrote.
func TestAgentObserveSettingsAreTheFinishedFile(t *testing.T) {
	hook := []any{map[string]any{"type": "command", "command": agentObserveHook, "async": true}}
	hooks := map[string]any{}
	for _, event := range []string{"SessionStart", "SessionEnd", "PostModelSwitch", "Stop", "UserPromptSubmit", "Notification", "StopFailure", "PermissionRequest"} {
		hooks[event] = []any{map[string]any{"hooks": hook}}
	}
	// The team file reminder runs synchronously so its output reaches the prompt.
	facts := map[string]any{"type": "command", "command": "/opt/yoloctl/box-programs/yolo-team facts --hook claude"}
	hooks["SessionStart"] = []any{map[string]any{"hooks": []any{
		hook[0], map[string]any{"type": "command", "command": agentPromptHook}, facts,
	}}}
	hooks["UserPromptSubmit"] = []any{map[string]any{"hooks": []any{hook[0], facts}}}
	for _, event := range []string{"PermissionDenied", "PostToolUse", "PostToolUseFailure"} {
		hooks[event] = []any{map[string]any{"hooks": hook, "matcher": "^AskUserQuestion$"}}
	}
	// Event-driven only: no refreshInterval or padding, nothing else set.
	want := map[string]any{
		"statusLine": map[string]any{"type": "command", "command": agentObserveStatusLine},
		"hooks":      hooks,
	}
	var got any
	if err := json.Unmarshal([]byte(agentObserveSettingsJSON()), &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("settings:\n%s", agentObserveSettingsJSON())
	}
}

// installScript returns the feature's build script and checks its form.
func installScript(t *testing.T, feature string) (recipe, script string) {
	t.Helper()
	recipe, err := GenerateDockerfile("base", []string{feature})
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(recipe, "<<'AGENT_OBSERVE_INSTALL'\n")
	if !ok {
		t.Fatal("missing build script")
	}
	script, _, ok = strings.Cut(rest, "\nAGENT_OBSERVE_INSTALL\n")
	if !ok || !strings.HasPrefix(script, "#!/bin/sh\n") {
		t.Fatal("script must have a shebang so BuildKit keeps the payload out of argv")
	}
	if out, err := exec.Command("sh", "-n", "-c", script).CombinedOutput(); err != nil {
		t.Fatalf("invalid installation script: %v\n%s", err, out)
	}
	if strings.Contains(recipe, "python") || strings.Contains(recipe, "apt-get") || strings.Contains(recipe, "/usr/local/lib/yoloctl") {
		t.Fatal("the image needs no interpreter: the reporter is the mounted program")
	}
	return recipe, script
}

// runLinks runs the script's link lines with the paths moved under dir and
// returns each link's target.
func runLinks(t *testing.T, script string, links ...string) map[string]string {
	t.Helper()
	dir := t.TempDir()
	var lines []string
	for _, line := range strings.Split(script, "\n") {
		if strings.HasPrefix(line, "ln ") {
			lines = append(lines, strings.ReplaceAll(line, "/usr/local/libexec/yoloctl/", dir+"/"))
		}
	}
	if out, err := exec.Command("sh", "-eu", "-c", strings.Join(lines, "\n")).CombinedOutput(); err != nil {
		t.Fatalf("links: %v\n%s", err, out)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, e := range entries {
		target, err := os.Readlink(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		got["/usr/local/libexec/yoloctl/"+e.Name()] = target
	}
	want := map[string]string{}
	for _, link := range links {
		want[link] = AgentObserveProgram
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("links: %v, want %v", got, want)
	}
	return got
}

func TestAgentObserveInstall(t *testing.T) {
	recipe, script := installScript(t, "yolo.agent.observe")
	runLinks(t, script, agentObserveHook, agentObserveStatusLine, agentPromptHook)
	if !strings.HasSuffix(script, "\nprintf '%s\\n' '"+agentObserveSettingsJSON()+"' > "+agentObserveSettings) {
		t.Fatal("the drop-in must be written verbatim as one single-quoted word")
	}
	if strings.Contains(recipe, "/home/sandbox") || strings.Contains(recipe, "/etc/claude-code/managed-settings.json") {
		t.Fatal("the hook must not write the shared account leaf or replace the base managed settings")
	}
	if strings.Contains(recipe, AgentObserveAgyStatusLine) || strings.Contains(recipe, agentObserveCodexHook) {
		t.Fatal("the feature links only its own entry points")
	}
}

// The agy feature installs its link only: no image-level agy settings exist,
// and the account leaf is never written at build time.
func TestAgentObserveAgyInstall(t *testing.T) {
	recipe, script := installScript(t, "yolo.agent.observe-agy")
	runLinks(t, script, AgentObserveAgyStatusLine)
	if strings.Contains(recipe, "/home/sandbox") || strings.Contains(recipe, ".gemini") || strings.Contains(recipe, "/etc/") {
		t.Fatal("the build writes no agy or account settings")
	}
}
