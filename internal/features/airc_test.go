package features

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"maps"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/aircrelease"
)

func TestAIRCReviewedSourceAndPackaging(t *testing.T) {
	manifest := aircrelease.Pinned()
	if !regexp.MustCompile(`^[a-f0-9]{40}$`).MatchString(manifest.Revision) {
		t.Fatal("release must name its full source commit")
	}
	// Keep the archive hashes paired with the release's SHA256SUMS asset.
	want := map[string]aircrelease.Asset{
		"amd64": {URL: "https://github.com/leogr/airc/releases/download/v0.4.0-rc.10/airc-linux-amd64.tar.gz", SHA256: "ebd68423369b9f261d1f95201bdddd2de738a22a514293f098fcc8209a151aa0"},
		"arm64": {URL: "https://github.com/leogr/airc/releases/download/v0.4.0-rc.10/airc-linux-arm64.tar.gz", SHA256: "db2f917cb3d4e70944b97292ac63cad0c257d1bb7a7e78c4c94fa97a2af9de84"},
	}
	if manifest.Release != "v0.4.0-rc.10" || manifest.Revision != "2e0c7305759bd13267c2e3e51e3e0ed143e18d45" || !maps.Equal(manifest.Assets, want) {
		t.Fatalf("AIRC must install the published v0.4.0-rc.10 release assets: %+v", manifest)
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

func TestAIRCPackagesOpenCodeDeliveryOnPreinstalledBases(t *testing.T) {
	recipe, err := GenerateDockerfile("base", []string{"yolo.chat.skill", "opencode"})
	if err != nil {
		t.Fatal(err)
	}
	_, install, found := strings.Cut(recipe, "ENV PATH="+aircLauncherDir+":$PATH\nRUN <<'OPENCODE_DELIVERY'\n")
	if !found {
		t.Fatal("OpenCode delivery install is missing outside the AIRC revision guard")
	}
	for _, name := range []string{"server.js", "tui.js", "contract.js", "sink.mjs", "README.md"} {
		if !strings.Contains(install, "chmod 0444 "+openCodeDeliveryDir+"/"+name+"\n") {
			t.Errorf("the packaged %s is missing or writable", name)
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
	// The managed launch supplies the role default. Claude's own settings
	// can supply an explicit override.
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
	_, launcher, found := strings.Cut(recipe, "# The launcher is installed on every base")
	if !found || !strings.Contains(launcher, `printf '%s\n' '`+aircClaudeMonitorsJSON+"' > "+aircClaudePlugin+"/monitors/monitors.json") {
		t.Fatal("the monitor binding must also be installed on bases with the pinned plugin")
	}
	var monitors []struct {
		Name, Command string
	}
	if err := json.Unmarshal([]byte(aircClaudeMonitorsJSON), &monitors); err != nil {
		t.Fatal(err)
	}
	if len(monitors) != 1 || monitors[0].Name != "airc-delivery" ||
		monitors[0].Command != `"${CLAUDE_PLUGIN_ROOT}"/scripts/airc-delivery "$CLAUDE_CODE_SESSION_ID"` {
		t.Fatalf("the monitor must receive only the session ID: %+v", monitors)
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

func TestAIRCFeatureInstallsOnlyItsOwnSkill(t *testing.T) {
	recipe, err := GenerateDockerfile("base", []string{"yolo.chat.skill"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(recipe, "/skills/airc") || strings.Contains(recipe, "yolo-chat-choices") || strings.Contains(recipe, "yolo-team") {
		t.Fatal("chat feature must only install the AIRC skill")
	}
}

// In an enrolled box every airc command names the box-local store unless
// the caller chose one; arguments after the first -- are the receiver's and
// never inspected. Outside managed membership the command runs as typed.
func TestAIRCLauncherNamesTheManagedStore(t *testing.T) {
	dir := t.TempDir()
	fake := dir + "/airc"
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nfor a do printf '%s\\n' \"$a\"; done\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	launcher := dir + "/launcher"
	if err := os.WriteFile(launcher, []byte(aircLauncherScript(fake)), 0o700); err != nil {
		t.Fatal(err)
	}
	member := "YOLOCTL_CHAT_CONFIG=/run/yoloctl/chat/member/client.toml"
	managed := []string{"--state-dir", "/home/sandbox/.local/state/airc"}
	for _, tc := range []struct {
		name string
		env  []string
		args []string
		want []string
	}{
		{"named command", []string{member}, []string{"status", "space"}, append(slices.Clone(managed), "status", "space")},
		{"connect", []string{member}, []string{"connect", "space", "--config", "/run/yoloctl/chat/member/client.toml"}, append(slices.Clone(managed), "connect", "space", "--config", "/run/yoloctl/chat/member/client.toml")},
		{"receiver arguments", []string{member}, []string{"subscribe", "space", "--", "recv", "two words", "--state-dir", "--state-dir=x", "--"}, append(slices.Clone(managed), "subscribe", "space", "--", "recv", "two words", "--state-dir", "--state-dir=x", "--")},
		{"explicit before", []string{member}, []string{"--state-dir", "/tmp/own", "status", "space"}, []string{"--state-dir", "/tmp/own", "status", "space"}},
		{"explicit after", []string{member}, []string{"status", "--state-dir=/tmp/own", "space"}, []string{"status", "--state-dir=/tmp/own", "space"}},
		{"explicit before receiver", []string{member}, []string{"subscribe", "--state-dir", "/tmp/own", "space", "--", "recv"}, []string{"subscribe", "--state-dir", "/tmp/own", "space", "--", "recv"}},
		{"feature probe", []string{member}, []string{"features"}, append(slices.Clone(managed), "features")},
		{"not enrolled", nil, []string{"status", "space"}, []string{"status", "space"}},
		{"chat server", []string{"YOLOCTL_CHAT_CONFIG=/run/yoloctl/chat/human/client.toml"}, []string{"status", "space"}, []string{"status", "space"}},
		{"OpenCode environment", []string{member, "XDG_STATE_HOME=/home/sandbox/.local/share/opencode/state"}, []string{"read", "space"}, append(slices.Clone(managed), "read", "space")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command(launcher, tc.args...)
			cmd.Env = append([]string{"PATH=/usr/bin:/bin"}, tc.env...)
			out, err := cmd.Output()
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n"); !slices.Equal(got, tc.want) {
				t.Fatalf("argv %q, want %q", got, tc.want)
			}
		})
	}
}

// The launcher is installed on every base, also one already holding the
// pinned release, and is first on PATH after the agent's own npm folder.
// The recipe is the runtime's: a profile's npm package adds its managed
// runtime feature (agentbox.RuntimeFeatures).
func TestAIRCLauncherInstallAndPath(t *testing.T) {
	recipe, _, _, err := InstallPlan("base", []string{"yolo.chat.skill", "opencode", AgentNpmRuntime("@opencode/cli")})
	if err != nil {
		t.Fatal(err)
	}
	guardEnd := strings.Index(recipe, "\nfi\n# The launcher is installed on every base")
	install := strings.Index(recipe, "base64 -d > /usr/local/lib/airc/bin/airc <<'AIRC_LAUNCHER'")
	if guardEnd < 0 || install < guardEnd || strings.Index(recipe, "\nAIRC_INSTALL\n") < install {
		t.Fatal("the launcher must be installed after the revision guard, inside the install script")
	}
	_, rest, _ := strings.Cut(recipe, "<<'AIRC_LAUNCHER'\n")
	encoded, _, _ := strings.Cut(rest, "AIRC_LAUNCHER\n")
	script, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(encoded, "\n", ""))
	if err != nil || string(script) != aircLauncherScript("/usr/local/bin/airc") {
		t.Fatalf("installed launcher differs: %v", err)
	}
	cmd := exec.Command("sh", "-n")
	cmd.Stdin = strings.NewReader(string(script))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("invalid launcher: %v\n%s", err, out)
	}
	// Fold the recipe's PATH settings over the base image's own.
	path := []string{"/home/sandbox/.npm-global/bin", "/usr/local/sbin", "/usr/local/bin", "/usr/sbin", "/usr/bin", "/sbin", "/bin"}
	for line := range strings.SplitSeq(recipe, "\n") {
		if dir, ok := strings.CutPrefix(line, "ENV PATH="); ok {
			dir, ok = strings.CutSuffix(dir, ":$PATH")
			if !ok {
				t.Fatalf("unexpected PATH setting %q", line)
			}
			path = append([]string{dir}, path...)
		}
	}
	launcher, pinned := slices.Index(path, "/usr/local/lib/airc/bin"), slices.Index(path, "/usr/local/bin")
	if path[0] != "/opt/yoloctl/npm/bin" || launcher < 0 || launcher > pinned {
		t.Fatalf("PATH = %v", path)
	}
}
