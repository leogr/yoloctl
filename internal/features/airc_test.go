package features

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"maps"
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

func TestAIRCReviewedSourceAndPackaging(t *testing.T) {
	manifest := aircReleaseManifest()
	if !regexp.MustCompile(`^[a-f0-9]{40}$`).MatchString(manifest.Revision) {
		t.Fatal("release must name its full source commit")
	}
	// The published archive hashes match the release's SHA256SUMS asset.
	want := map[string]aircAsset{
		"amd64": {"https://github.com/leogr/airc/releases/download/v0.1.3/airc-linux-amd64.tar.gz", "479930c013675092fc9f29d96b1a2ac9f0266b8747355b6165c9347188b494f1"},
		"arm64": {"https://github.com/leogr/airc/releases/download/v0.1.3/airc-linux-arm64.tar.gz", "8e1b1ea9d3c22e8bfac8beaaaa3fa378a84260541cbbb344b3a6b5cb7dbfaa4e"},
	}
	if manifest.Release != "v0.1.3" || manifest.Revision != "9a7953bb5e417974ae3a9300bda3853666d341c8" || !maps.Equal(manifest.Assets, want) {
		t.Fatalf("AIRC must install the published v0.1.3 release assets: %+v", manifest)
	}
	for _, name := range []string{"yolo.chat.skill"} {
		f, err := Lookup(name)
		if err != nil {
			t.Fatal(err)
		}
		if len(f.RequiresCapabilities) != 0 {
			t.Fatal("installing AIRC must not grant network or operator authority")
		}
		recipe, err := GenerateDockerfile("base", []string{name, "codex"})
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{want["amd64"].URL, want["amd64"].SHA256, want["arm64"].URL, want["arm64"].SHA256, "x86_64) AIRC_URL=", "aarch64) AIRC_URL=", "/tmp/yoloctl-airc/release/bin/airc-codex", "/etc/codex/skills/airc", "/etc/claude-code/.claude/skills/airc", "/home/sandbox/.agents/skills/airc", "@openai/codex@latest", "cp -R /tmp/yoloctl-airc/release/integrations/claude-plugin " + aircClaudePlugin, aircClaudeSettings} {
			if !strings.Contains(recipe, want) {
				t.Errorf("%s missing %q", name, want)
			}
		}
		for _, want := range []string{
			"curl -fsSL --proto '=https' --tlsv1.2",
			"if [ \"$(cat /usr/local/share/airc/revision 2>/dev/null)\" != '" + manifest.Revision + "' ]; then",
			"printf '%s\\n' '" + manifest.Revision + "' > /usr/local/share/airc/revision",
		} {
			if !strings.Contains(recipe, want) {
				t.Errorf("source verification/revision guard missing %q", want)
			}
		}
		for _, forbidden := range []string{"cargo", "codeload.github.com", "--mount=from="} {
			if strings.Contains(recipe, forbidden) {
				t.Errorf("release install must not build from source (%q)", forbidden)
			}
		}
		if lower := strings.ToLower(recipe); strings.Contains(lower, "repartee") || strings.Contains(lower, "airc-box") {
			t.Fatal("the AIRC tools must not package the removed human client or its launcher")
		}
	}
}

// Installing the client/recipe must not start an app server, subscriber or
// select a new delivery route for an existing Codex session.
func TestAIRCCodexDeliveryRemainsOptIn(t *testing.T) {
	recipe, err := GenerateDockerfile("base", []string{"yolo.chat.skill", "codex"})
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"airc subscribe", "--app-server-socket", "AIRC_CODEX_SOCKET="} {
		if strings.Contains(recipe, forbidden) {
			t.Fatalf("client installation activates delivery with %q", forbidden)
		}
	}
	if !strings.Contains(recipe, "cp -R /tmp/yoloctl-airc/release/skills/airc /usr/local/share/airc/skill") {
		t.Fatal("the release's delivery/recovery recipe must be installed recursively")
	}
}

func TestAIRCClaudeDeliverySettings(t *testing.T) {
	var settings struct {
		Env map[string]string `json:"env"`
	}
	decoder := json.NewDecoder(strings.NewReader(aircClaudeSettingsJSON()))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&settings); err != nil {
		t.Fatal(err)
	}
	// Workers get the default mentions wake; a coordinator sets
	// AIRC_DELIVERY_WAKE in its own box env.
	want := map[string]string{"CLAUDE_CODE_PLUGIN_DIRS": aircClaudePlugin, "AIRC_DELIVERY_SESSION": "space"}
	if !maps.Equal(settings.Env, want) {
		t.Fatalf("managed env = %v, want %v", settings.Env, want)
	}
	recipe, err := GenerateDockerfile("base", []string{"yolo.chat.skill"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(recipe, "printf '%s\\n' '"+aircClaudeSettingsJSON()+"' > "+aircClaudeSettings+"\n") {
		t.Fatal("the drop-in must be written verbatim as one single-quoted word")
	}
	if strings.Contains(recipe, "/home/sandbox/.claude") || strings.Contains(recipe, "/etc/claude-code/managed-settings.json") {
		t.Fatal("delivery must not write the shared account leaf or replace the base managed settings")
	}
}

// The Repartee client and its airc-box launcher are gone. Their feature
// names fail with one explanation, are not aliases and no longer block a
// custom feature of that name.
func TestRemovedChatClientFeatures(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfg)
	for _, name := range []string{"yolo.chat.server", "yolo.chat.repartee"} {
		if _, err := Lookup(name); err == nil || !strings.Contains(err.Error(), "was removed") || !strings.Contains(err.Error(), "yolo.chat.skill") || !strings.Contains(err.Error(), "yoloctl chat") {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := GenerateDockerfile("base", []string{"yolo.chat.skill", name}); err == nil {
			t.Errorf("%s still composes", name)
		}
		if IsBuiltin(name) || strings.Contains(strings.Join(Names(), ","), name) {
			t.Errorf("%s is still listed", name)
		}
	}
	writeUserFeature(t, testFeaturesDir(t), "yolo.chat.server", "name: yolo.chat.server\ndescription: Custom\n")
	if f, err := Lookup("yolo.chat.server"); err != nil || f.Description != "Custom" {
		t.Fatalf("custom feature: %+v %v", f, err)
	}
}

func TestAIRCDockerfileLineLengths(t *testing.T) {
	for _, name := range []string{"yolo.chat.skill"} {
		t.Run(name, func(t *testing.T) {
			recipe, err := GenerateDockerfile("base", []string{name})
			if err != nil {
				t.Fatal(err)
			}
			// BuildKit scans physical Dockerfile lines with bufio's default
			// token limit. An inline base64 archive used to exceed that limit.
			scanner := bufio.NewScanner(strings.NewReader(recipe))
			for scanner.Scan() {
			}
			if err := scanner.Err(); err != nil {
				t.Fatalf("Dockerfile exceeds BuildKit's physical line limit: %v", err)
			}
		})
	}
}

func TestAIRCDockerfileScripts(t *testing.T) {
	recipe, err := GenerateDockerfile("base", []string{"yolo.chat.skill"})
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(recipe, "<<'AIRC_INSTALL'\n")
	if !ok {
		t.Fatal("missing build script")
	}
	script, _, ok := strings.Cut(rest, "\nAIRC_INSTALL\n")
	if !ok || !strings.HasPrefix(script, "#!/bin/sh\n") {
		t.Fatal("script must have a shebang so BuildKit keeps the payload out of argv")
	}
	cmd := exec.Command("sh", "-n")
	cmd.Stdin = strings.NewReader(script)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("invalid installation script: %v\n%s", err, out)
	}
	fetch := strings.Index(script, "curl -fsSL")
	verify := strings.Index(script, "sha256sum -c -")
	extract := strings.Index(script, "tar -xzf")
	if fetch < 0 || verify <= fetch || extract <= verify {
		t.Fatal("the release archive must be downloaded and verified before extraction")
	}
}

// The quick-reply skill is yoloctl's own file: it is written on every build,
// after and outside the AIRC revision guard, and linked where agents find
// AIRC's skill.
func TestChatChoicesSkillShipsOutsideTheAIRCGuard(t *testing.T) {
	recipe, err := GenerateDockerfile("base", []string{"yolo.chat.skill"})
	if err != nil {
		t.Fatal(err)
	}
	guardEnd := strings.Index(recipe, "\nAIRC_INSTALL\n")
	_, rest, ok := strings.Cut(recipe, "RUN <<'CHAT_CHOICES_INSTALL'\n")
	if !ok || guardEnd < 0 || strings.Index(recipe, "RUN <<'CHAT_CHOICES_INSTALL'") < guardEnd {
		t.Fatal("the skill step must be its own RUN after the AIRC install")
	}
	script, _, ok := strings.Cut(rest, "\nCHAT_CHOICES_INSTALL")
	if !ok || !strings.HasPrefix(script, "#!/bin/sh\n") || strings.Contains(script, "revision") {
		t.Fatalf("the skill step is an unguarded script:\n%s", script)
	}
	cmd := exec.Command("sh", "-n")
	cmd.Stdin = strings.NewReader(script)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("invalid skill script: %v\n%s", err, out)
	}
	_, payload, _ := strings.Cut(script, "<<'CHAT_CHOICES_SKILL'\n")
	payload, _, _ = strings.Cut(payload, "CHAT_CHOICES_SKILL")
	decoded, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(payload, "\n", ""))
	if err != nil || !bytes.Equal(decoded, chatChoicesSkill) {
		t.Fatalf("the skill payload must be the embedded file: %v", err)
	}
	for _, link := range []string{
		"ln -sfn /usr/local/share/yoloctl/skills/yolo-chat-choices /etc/codex/skills/yolo-chat-choices",
		"ln -sfn /usr/local/share/yoloctl/skills/yolo-chat-choices /etc/claude-code/.claude/skills/yolo-chat-choices",
		"ln -sfn /usr/local/share/yoloctl/skills/yolo-chat-choices /home/sandbox/.agents/skills/yolo-chat-choices",
	} {
		if !strings.Contains(script, link) {
			t.Fatalf("missing link %q", link)
		}
	}
	skill := string(chatChoicesSkill)
	if !strings.HasPrefix(skill, "---\nname: yolo-chat-choices\ndescription: ") || !strings.Contains(skill, "```choices\nWhich build should I test?\n- Signed build\n- Nightly\n```") {
		t.Fatal("the skill names itself and carries the example")
	}
}
