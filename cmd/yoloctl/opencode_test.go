package main

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentboximage"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/agentsession/observe"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/features"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/session"
)

func TestOpenCodeManagedLaunchAndState(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	profile, err := agentprofile.Lookup("opencode")
	if err != nil {
		t.Fatal(err)
	}
	cfg := &agentbox.Config{
		Name: "reviewer", Space: "default", Agent: "opencode", Account: "personal",
		Image: profile.Image, AgentExtraArgs: []string{"--model", "test-model"},
	}
	argv, _, err := resolveSessionArgv(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"env", "-u", "YOLOCTL_PROMPT_FILE", "-u", teamSelectorEnv, "NO_PROXY=localhost,127.0.0.1,::1", "NPM_CONFIG_CACHE=/home/sandbox/.local/share/opencode/cache/npm",
		`OPENCODE_CONFIG_CONTENT={"share":"disabled"}`,
		"OPENCODE_DISABLE_AUTOUPDATE=true",
		"XDG_CACHE_HOME=/home/sandbox/.local/share/opencode/cache", "XDG_CONFIG_HOME=/home/sandbox/.local/share/opencode/config",
		"XDG_DATA_HOME=/home/sandbox/.local/share", "XDG_STATE_HOME=/home/sandbox/.local/share/opencode/state",
		"env", "-u", "YOLOCTL_AGENT_GEN", "-u", "YOLOCTL_AGENT_LAUNCH",
		"opencode", "--auto", "--model", "test-model",
	}
	if !slices.Equal(argv, want) {
		t.Fatalf("managed launch = %v, want %v", argv, want)
	}
	mount, err := resolveAgentStateMount(profile, cfg)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := layout.AccountStatePath("personal", "opencode")
	if err != nil {
		t.Fatal(err)
	}
	if !mount.Enabled || mount.Source != leaf || mount.Destination != "/home/sandbox/.local/share/opencode" {
		t.Fatalf("wrong native leaf bind: %+v", mount)
	}
	effective, err := agentbox.EffectiveFeaturesStrict(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(effective, []string{"opencode", "github", features.OpenCodeObserveFeature}) {
		t.Fatalf("effective features = %v", effective)
	}
	runtime, err := agentbox.RuntimeFeatures(cfg)
	if err != nil {
		t.Fatal(err)
	}
	_, recipe, installed, err := agentboximage.ComposedImageRef(cfg.Image, runtime)
	if err != nil || !installed || !strings.Contains(recipe, "opencode-ai@latest") {
		t.Fatalf("OpenCode image does not install CLI: installed=%v, error=%v", installed, err)
	}
	for _, required := range []string{"--no-install-recommends ripgrep", "test -x /opt/yoloctl/npm/lib/node_modules/opencode-ai/bin/opencode.exe"} {
		if !strings.Contains(recipe, required) {
			t.Fatalf("OpenCode recipe is missing %q", required)
		}
	}
	// The agent's own package goes to the managed prefix, never the user's.
	if !strings.Contains(recipe, "npm install -g --prefix=/opt/yoloctl/npm --cache=\"/var/cache/yoloctl/npm/$(id -u)\" --prefer-online -- 'opencode-ai@latest'") || strings.Contains(recipe, "opencode-ai@latest --prefix=/home/sandbox/.npm-global") {
		t.Fatalf("OpenCode image does not install the agent in the managed prefix:\n%s", recipe)
	}
	if profile.NpmPackage != "opencode-ai" {
		t.Fatalf("update package = %q", profile.NpmPackage)
	}
	argv = npmInstallGlobalAtLatestArgs(cfg.Name, profile.NpmPackage)
	if !slices.Contains(argv, "opencode-ai@latest") || !slices.Contains(argv, "--prefix=/opt/yoloctl/npm") {
		t.Fatalf("OpenCode update does not use managed npm installation: %v", argv)
	}
}

func TestOpenCodeNativeImportDoesNotCopySettingsOrSynchronize(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	hostHome := t.TempDir()
	t.Setenv("HOME", hostHome)
	native := fakeNativeAccounts(t)
	mustCreate(t, "personal")
	hostDir := filepath.Join(hostHome, ".local", "share", "opencode")
	if err := os.MkdirAll(hostDir, 0700); err != nil {
		t.Fatal(err)
	}
	const initial = `{"openai":{"type":"api","key":"synthetic-import"}}`
	hostAuth := filepath.Join(hostDir, "auth.json")
	if err := os.WriteFile(hostAuth, []byte(initial), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hostDir, "settings.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	out, stderr, err := execAccount(t, newAccountAuthImportCmd(), "", "personal", "opencode")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out+stderr, "synthetic-import") {
		t.Fatal("import printed credential contents")
	}
	dst := filepath.Join(native("personal", "opencode"), "auth.json")
	raw, err := os.ReadFile(dst)
	if err != nil || string(raw) != initial {
		t.Fatalf("import did not copy native credentials: %v", err)
	}
	info, err := os.Stat(dst)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("import permissions: %v, %v", info, err)
	}
	if _, err := os.Stat(filepath.Join(native("personal", "opencode"), "settings.json")); !os.IsNotExist(err) {
		t.Fatal("credential import unexpectedly copied settings")
	}
	const refreshed = `{"openai":{"type":"api","key":"synthetic-agent-refresh"}}`
	if err := os.WriteFile(dst, []byte(refreshed), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(hostAuth); err != nil {
		t.Fatal(err)
	}
	if _, _, err := execAccount(t, newAccountAuthStatusCmd(), "", "personal", "opencode"); err != nil {
		t.Fatal(err)
	}
	raw, err = os.ReadFile(dst)
	if err != nil || string(raw) != refreshed {
		t.Fatal("status changed agent-owned credentials or depended on the host file")
	}
}

func TestOpenCodeCatalogCompletion(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, path := range [][]string{{"agent", "show"}, {"agent", "copy"}, {"agent", "update"}} {
		got, _ := runCompleter(t, nil, path...)
		if !slices.Contains(got, "opencode") {
			t.Fatalf("%v does not complete OpenCode: %v", path, got)
		}
	}
	for _, path := range [][]string{{"account", "auth", "import"}, {"account", "auth", "status"}} {
		got, _ := runCompleter(t, []string{"personal"}, path...)
		if !slices.Contains(got, "opencode") {
			t.Fatalf("%v does not complete OpenCode: %v", path, got)
		}
	}
}

func TestAuthImportHomeDirPreservesPreferredOrder(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	profile := &agentprofile.Profile{
		StateContainerPath: "/home/sandbox/.custom",
		Auth: &agentprofile.AuthSpec{
			ImportHomeDir: ".local/share/custom", CredentialFile: "auth.json",
			ImportFiles: []string{"preferred.json", "auth.json", "preferred.json"},
		},
	}
	paths, err := defaultHostAuthPaths(profile)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Join(home, ".local/share/custom/preferred.json"), filepath.Join(home, ".local/share/custom/auth.json")}
	if !slices.Equal(paths, want) {
		t.Fatalf("host import candidates = %v, want %v", paths, want)
	}
	profile.Auth.ImportHomeDir = ""
	paths, err = defaultHostAuthPaths(profile)
	if err != nil {
		t.Fatal(err)
	}
	want = []string{filepath.Join(home, ".custom/preferred.json"), filepath.Join(home, ".custom/auth.json")}
	if !slices.Equal(paths, want) {
		t.Fatalf("legacy host import candidates = %v, want %v", paths, want)
	}
}

func TestOpenCodeLaunchPreservesConfigAndInheritsTUI(t *testing.T) {
	p, err := agentprofile.Lookup("opencode")
	if err != nil {
		t.Fatal(err)
	}
	cfg := &agentbox.Config{}
	p.RequiredEnv["OPENCODE_CONFIG_CONTENT"] = `{"share":"disabled","instructions":["file.md"],"plugin":[["file:///one.mjs",{"enabled":true}]]}`
	got := agentLaunchProfile(p, cfg, true, "")
	if got.RequiredEnv["OPENCODE_CONFIG_CONTENT"] != `{"instructions":["file.md"],"plugin":[["file:///one.mjs",{"enabled":true}],"file:///usr/local/share/yoloctl/opencode/resume-server.mjs"],"share":"disabled"}` {
		t.Fatalf("managed profile = %+v", got.RequiredEnv)
	}
	if strings.Contains(p.RequiredEnv["OPENCODE_CONFIG_CONTENT"], "resume-server") {
		t.Fatal("modified original profile")
	}
	const key = "OPENCODE_TUI_CONFIG"
	cfg = featureEnvConfig()
	cfg.Agent = "opencode"
	cfg.FeatureLocks[0] = goFeatureLock(cfg.Features[0], `{"id":"rust","version":"1","containerEnv":{"OPENCODE_TUI_CONFIG":"./feature/tui.json"}}`)
	featureValue := agentbox.FeatureEnvironment(cfg)[key]
	if featureValue != "./feature/tui.json" {
		t.Fatalf("Feature fixture delivered %q", featureValue)
	}
	for _, tc := range []struct {
		name      string
		inherited []string
		required  string
		want      string
	}{
		{name: "fallback", want: features.OpenCodeTUIConfig},
		{name: "Feature", inherited: []string{key + "=" + featureValue}, want: featureValue},
		{name: "account", inherited: []string{key + "=./account/tui.json"}, want: "./account/tui.json"},
		{name: "empty", inherited: []string{key + "="}},
		{name: "required", inherited: []string{key + "=" + featureValue}, required: "./required/tui.json", want: "./required/tui.json"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.required != "" {
				p.RequiredEnv[key] = tc.required
				t.Cleanup(func() { delete(p.RequiredEnv, key) })
			}
			argv := agentLaunchArgv(p, cfg, true, "", []string{"sh", "-c", `printf '%s' "$OPENCODE_TUI_CONFIG"`}, agentbox.PromptLaunch{})
			cmd := exec.CommandContext(t.Context(), argv[0], argv[1:]...)
			cmd.Env = append([]string{"PATH=" + os.Getenv("PATH")}, tc.inherited...)
			out, err := cmd.CombinedOutput()
			if err != nil || string(out) != tc.want {
				t.Fatalf("launch output = %q (%v), want %q", out, err, tc.want)
			}
		})
	}
}

func TestOpenCodeLaunchRequiresObservationAndReporter(t *testing.T) {
	profile, err := agentprofile.Lookup("opencode")
	if err != nil {
		t.Fatal(err)
	}
	cfg := &agentbox.Config{}
	if got := agentLaunchProfile(profile, cfg, false, ""); got != profile {
		t.Fatalf("launch without observation changed the profile: %+v", got.RequiredEnv)
	}
	custom := *profile
	session := *profile.Session
	session.Observe = nil
	custom.Session = &session
	if got := agentLaunchProfile(&custom, cfg, true, ""); got != &custom {
		t.Fatalf("launch without the declared reporter changed the profile: %+v", got.RequiredEnv)
	}
}

func TestOpenCodeLaunchAddsChatPluginIndependently(t *testing.T) {
	profile, err := agentprofile.Lookup("opencode")
	if err != nil {
		t.Fatal(err)
	}
	profile.RequiredEnv["OPENCODE_CONFIG_CONTENT"] = `{"share":"disabled","plugin":[["file:///owner.mjs",{"mode":"keep"}]]}`
	cfg := &agentbox.Config{Features: []string{"yolo.chat.skill"}}
	for _, observed := range []bool{false, true} {
		launch := agentLaunchProfile(profile, cfg, observed, "")
		content := launch.RequiredEnv["OPENCODE_CONFIG_CONTENT"]
		if !strings.Contains(content, `[["file:///owner.mjs",{"mode":"keep"}]`) ||
			!strings.Contains(content, `"share":"disabled"`) || strings.Count(content, features.OpenCodeDeliveryServer) != 1 ||
			strings.Contains(content, features.OpenCodeResumeServer) != observed {
			t.Fatalf("observed %t config = %q", observed, content)
		}
		if again, ok := openCodeConfigPlugin(content, features.OpenCodeDeliveryServer); !ok || again != content {
			t.Fatalf("composing already installed delivery changed the config: %q → %q", content, again)
		}
	}
	if strings.Contains(profile.RequiredEnv["OPENCODE_CONFIG_CONTENT"], features.OpenCodeDeliveryServer) {
		t.Fatal("modified the original profile")
	}
}

func TestOpenCodeManualLaunchComposesChatDelivery(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	for _, chat := range []bool{false, true} {
		cfg := &agentbox.Config{
			Name: "open", Agent: "opencode", Account: "shared",
			AgentSession:   &agentbox.AgentSession{Default: agentbox.AgentSessionUnmanaged},
			AgentExtraArgs: []string{"--session", "ses_0123456789abCdEf0123456789"},
		}
		if chat {
			cfg.Features = []string{"yolo.chat.skill"}
		}
		tracking, _, err := sessionTrackingFor(cfg)
		if err != nil || tracking != nil {
			t.Fatalf("manual session should use the untracked launch: %v, %v", tracking, err)
		}
		argv, _, err := resolveSessionArgv(t.Context(), cfg)
		if err != nil {
			t.Fatal(err)
		}
		command := strings.Join(argv, " ")
		pluginCount := strings.Count(command, features.OpenCodeDeliveryServer)
		if (pluginCount == 1) != chat || pluginCount > 1 ||
			strings.Contains(command, features.OpenCodeResumeServer) ||
			strings.Contains(command, "OPENCODE_TUI_CONFIG=") ||
			!slices.Equal(argv[len(argv)-len(cfg.AgentExtraArgs):], cfg.AgentExtraArgs) {
			t.Fatalf("manual launch with chat=%t: %q", chat, argv)
		}
	}
}

func TestOpenCodeResumeThroughTrackedLaunch(t *testing.T) {
	f := newObserveFixture(t)
	cfg := &agentbox.Config{Image: defaultAgentboxImage, Workdir: agentbox.NewEphemeralWorkdir(), Name: "open", Space: "work", Agent: "opencode", Account: "shared", Model: "test/smoke", Effort: "high", AgentExtraArgs: []string{"./project"}}
	f.names = []string{cfg.Name}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	first, err := f.launchOnce(cfg, sessionStartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	firstArgv := f.starts[0]
	marker := f.marker[cfg.Name]
	if marker.ModelSelection == nil || *marker.ModelSelection != (session.ModelSelection{Model: "test/smoke", Effort: "high", Source: "opencode argv and agent.build config"}) ||
		!strings.Contains(strings.Join(firstArgv, " "), `"agent":{"build":{"model":"test/smoke","variant":"high"}}`) {
		t.Fatalf("first model selection %+v argv %q", marker.ModelSelection, firstArgv)
	}
	if first.Assigned != nil || first.Launch.Kind != agentsession.KindLearn ||
		slices.Contains(firstArgv, "--continue") || slices.Contains(firstArgv, "--session") {
		t.Fatalf("first launch = %+v, argv %q", first.Launch, firstArgv)
	}
	if !strings.Contains(strings.Join(firstArgv, " "), "resume-server.mjs") ||
		!slices.Contains(firstArgv, features.OpenCodeTUIConfig) {
		t.Fatalf("managed launch did not load both reporters: %q", firstArgv)
	}
	const id = "ses_0123456789abCdEf0123456789"
	const prompt = "msg_0123456789abCdEf0123456789"
	evidence := func(generation uint64, at time.Time) []observe.Observation {
		first := observe.Observation{Event: observe.OpenCodeCandidate, PID: 13, SessionID: id, PromptID: prompt, AgentTS: at, Offset: 150, Generation: generation}
		second := first
		second.Event, second.Offset = observe.OpenCodeForeground, 300
		return []observe.Observation{first, second}
	}
	f.reports[1] = evidence(1, sessionNow())
	// A new saved request cannot change this holder or its submitted values.
	nextModel, nextEffort := "test/next", "low"
	if changed, err := applySetOptions(cfg, setOptions{Model: &nextModel, Effort: &nextEffort}); err != nil || !changed {
		t.Fatalf("save: %v %v", changed, err)
	}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	if _, err := ensureAgentSession(held(t.Context()), container.New(cfg.Space), cfg.Space, cfg.Name, io.Discard, true, nil, sessionStartOptions{}); err != nil {
		t.Fatal(err)
	}
	if len(f.starts) != 1 || f.marker[cfg.Name] != marker || marker.ModelSelection.Model != "test/smoke" {
		t.Fatal("reattach changed holder")
	}
	f.exit(cfg.Name, 0)
	f.noteExit(cfg)
	second, err := f.planObserved(cfg, sessionStartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	argv := f.starts[1]
	if i := slices.Index(argv, "opencode"); i < 0 ||
		!slices.Equal(argv[i:], []string{"opencode", "--session", id, "--auto", "./project"}) {
		t.Fatalf("exact resume argv = %q", argv)
	}
	if selection := f.marker[cfg.Name].ModelSelection; selection == nil || *selection != (session.ModelSelection{Reason: "resuming with the conversation's native selection"}) || strings.Contains(strings.Join(argv, " "), `"variant":"high"`) || strings.Contains(strings.Join(argv, " "), `"variant":"low"`) {
		t.Fatalf("resume selection %+v argv %q", selection, argv)
	}
	if second.Resume == nil || second.Resume.Outcome != agentsession.OutcomeUnverified || second.Target() != id {
		t.Fatalf("expected unverified exact resume: %+v", second.Resume)
	}
	f.reports[2] = evidence(2, sessionNow())
	view := agentsession.Describe(cfg, f.tracking(cfg).profile, true, f.marker[cfg.Name].LaunchToken)
	if view.Current == nil || view.Current.ID != id || view.Selection != agentsession.SelectionUnknown ||
		!strings.Contains(view.Line(), "after an accepted prompt") {
		t.Fatalf("OpenCode conversation view = %+v", view)
	}
	f.exit(cfg.Name, 0)
	f.noteExit(cfg)
	third, err := f.planObserved(cfg, sessionStartOptions{Override: "new"})
	if err != nil {
		t.Fatal(err)
	}
	if selection := f.marker[cfg.Name].ModelSelection; selection == nil || *selection != (session.ModelSelection{Model: nextModel, Effort: nextEffort, Source: "opencode argv and agent.build config"}) || !strings.Contains(strings.Join(f.starts[2], " "), `"agent":{"build":{"model":"test/next","variant":"low"}}`) {
		t.Fatalf("fresh selection %+v", selection)
	}
	if third.Target() != "" || third.Launch.Generation != 3 || third.Launch.Kind != agentsession.KindLearn ||
		third.Previous[len(third.Previous)-1].ID != id || slices.Contains(f.starts[2], "--session") {
		t.Fatalf("new-session did not retire the saved target: %+v", third)
	}
}

// P7 (check-opencode-chat-parity): box restart --agent-session=new on an OpenCode
// box whose learned root was reported by its last launch but not yet folded
// into the record. The restart retires the conversation under its box lock
// (applySessionStart with newSession); the next workload launch must start
// fresh, never resume the old root.
func TestOpenCodeRestartNewSessionRetiresAnUnfoldedRoot(t *testing.T) {
	f := newObserveFixture(t)
	cfg := &agentbox.Config{Name: "open", Space: "work", Agent: "opencode", Account: "shared", AgentExtraArgs: []string{"./project", "--model", "test/smoke"}}
	f.names = []string{cfg.Name}
	if _, err := f.launchOnce(cfg, sessionStartOptions{}); err != nil {
		t.Fatal(err)
	}
	const id = "ses_0123456789abCdEf0123456789"
	at := sessionNow()
	candidate := observe.Observation{Event: observe.OpenCodeCandidate, PID: 13, SessionID: id, PromptID: "msg_0123456789abCdEf0123456789", AgentTS: at, Offset: 150, Generation: 1}
	foreground := candidate
	foreground.Event, foreground.Offset = observe.OpenCodeForeground, 300
	// The accepted prompt reached the observation file; nothing folded it.
	f.reports[1] = []observe.Observation{candidate, foreground}
	f.exit(cfg.Name, 0)
	// box restart --agent-session=new: the stopped box starts again, then the
	// start applies the session outcome under its box lock.
	l := f.begin(cfg)
	if err := settlePreviousLaunch(held(t.Context()), nil, cfg, l.lock, "ended"); err != nil {
		t.Fatal(err)
	}
	l.Release()
	next, err := f.planObserved(cfg, sessionStartOptions{Override: "new"})
	if err != nil {
		t.Fatal(err)
	}
	if argv := f.starts[len(f.starts)-1]; slices.Contains(argv, "--session") || slices.Contains(argv, id) {
		t.Fatalf("restart --agent-session=new resumed the old root: %q", argv)
	}
	if next.Launch.Kind != agentsession.KindLearn || next.Launch.Generation != 2 || next.Target() != "" || (next.Observed != nil && next.Observed.ID != "") {
		t.Fatalf("the old launch was not retired: %+v", next)
	}
}

// P2: the delivery plugin learns the root a launch resumes from the launch
// itself: empty on a fresh (learn) launch, the exact --session ID on a
// resume. It never reads an earlier record or the TUI.
func TestOpenCodeLaunchNamesItsResumedRootForTheDeliveryPlugin(t *testing.T) {
	f := newObserveFixture(t)
	cfg := &agentbox.Config{Name: "open", Space: "work", Agent: "opencode", Account: "shared", Features: []string{"yolo.chat.skill"}, AgentExtraArgs: []string{"./project"}}
	f.names = []string{cfg.Name}
	if _, err := f.launchOnce(cfg, sessionStartOptions{}); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(f.starts[0], openCodeResumeEnv+"=") {
		t.Fatalf("a fresh launch did not name an empty resume root: %q", f.starts[0])
	}
	const id = "ses_0123456789abCdEf0123456789"
	at := sessionNow()
	candidate := observe.Observation{Event: observe.OpenCodeCandidate, PID: 13, SessionID: id, PromptID: "msg_0123456789abCdEf0123456789", AgentTS: at, Offset: 150, Generation: 1}
	foreground := candidate
	foreground.Event, foreground.Offset = observe.OpenCodeForeground, 300
	f.reports[1] = []observe.Observation{candidate, foreground}
	f.exit(cfg.Name, 0)
	f.noteExit(cfg)
	if _, err := f.planObserved(cfg, sessionStartOptions{}); err != nil {
		t.Fatal(err)
	}
	argv := f.starts[1]
	if !slices.Contains(argv, openCodeResumeEnv+"="+id) || !slices.Contains(argv, "--session") {
		t.Fatalf("a resume did not name its root for the plugin: %q", argv)
	}
}

func TestOpenCodeModelTargetAndProfile(t *testing.T) {
	const owner = "the custom agent profile controls model and effort"
	const targetReason = "yoloctl passed only the model. To request effort, select one enabled OpenCode agent, build or plan."
	for _, tc := range []struct {
		content, target, reason string
		extra                   []string
		modelOnlyAllowed        bool
	}{
		{content: `{"share":"disabled"}`, target: "build"},
		{content: `{"default_agent":"plan"}`, target: "plan"},
		{content: `{"default_agent":"plan"}`, target: "build", extra: []string{"--agent", "build"}},
		{content: `{"default_agent":"build"}`, target: "plan", extra: []string{"--agent=plan"}},
		{content: `{"agent":{"plan":{"model":"native/key"}}}`, target: "build"},
		{content: `{"agents":{"build":{"model":"native/key","system":"Keep this prompt"} } }`, reason: owner},
		{content: `{"agents":{"build":{"model":{"id":"native/key","variant":"low"}}}}`, reason: owner},
		{content: `{"agents":{"build":{"system":"Keep this prompt"}}}`, reason: owner, modelOnlyAllowed: true},
		{content: `{"agents":{"build":{}}}`, target: "build"},
		{content: `{"agents":{"build":{"disabled":true}}}`, reason: targetReason},
		{content: `{"agents":{"build":{"hidden":true}}}`, reason: targetReason},
		{content: `{"agents":{"build":{"mode":"subagent"}}}`, reason: targetReason},
		{content: `{"agents":{"plan":{"model":"native/key","system":"Keep this prompt"}}}`, target: "build"},
		{content: `{"default_agent":"plan","agents":{"plan":{"model":"native/key"}}}`, reason: owner},
		{content: `{"agents":{"build":{"model":"native/key","disabled":true}},"agent":{"build":{"prompt":"Keep singular"}}}`, target: "build"},
		{content: `{"agents":{"build":{}},"agent":{"build":{"model":"native/key"}}}`, reason: owner},
		{content: `{"mode":{"build":{"model":"native/key"} } }`, reason: owner},
		{content: `{"mode":{"build":{"variant":"low"}}}`, reason: owner},
		{content: `{"mode":{"build":{"disable":true}}}`, reason: targetReason},
		{content: `{"mode":{"build":{"prompt":"Keep legacy"}}}`, target: "build"},
		{content: `{"mode":{"plan":{"model":"native/key"}}}`, target: "build"},
		{content: `{"mode":{"build":{"model":"native/key"}},"agent":{"build":{"prompt":"Keep singular"}}}`, reason: owner},
		{content: `{"mode":{"build":{"disable":true}},"agent":{"build":{"disable":false}}}`, reason: targetReason},
		{content: `{"mode":{"build":{"disable":false}},"agent":{"build":{"disable":true}}}`, target: "build"},
		{content: `{"agents":[]}`, reason: owner},
		{content: `{"mode":{"build":null}}`, reason: owner},
		{content: `{"model":"native/key"}`, reason: owner},
		{content: `{"agent":{"build":{"model":"native/key"}}}`, reason: owner},
		{content: `{"default_agent":"plan","agent":{"plan":{"variant":"low"}}}`, reason: owner},
		{content: `{"agent":{"plan":{"variant":"low"}}}`, reason: owner, extra: []string{"--agent=plan"}},
		{content: `{"agent":[]}`, reason: owner},
		{content: `{"agent":{"build":null}}`, reason: owner},
		{content: `{"default_agent":42}`, reason: owner},
		{content: `null`, reason: owner},
		{content: `{`, reason: owner},
		{content: `{"default_agent":"unknown"}`, reason: targetReason},
		{content: `{"agent":{"plan":{"disable":true}},"default_agent":"plan"}`, reason: targetReason},
		{content: `{"agent":{"build":{"hidden":true}}}`, reason: targetReason},
		{content: `{"agent":{"build":{"mode":"subagent"}}}`, reason: targetReason},
		{content: `{}`, reason: targetReason, extra: []string{"--agent=custom"}},
		{content: `{}`, reason: targetReason, extra: []string{"--agent", "build", "--agent=plan"}},
		{content: `{}`, reason: targetReason, extra: []string{"--agent"}},
		{content: `{}`, target: "build", extra: []string{"--prompt", "plan", "--", "--agent=plan"}},
	} {
		p, err := agentprofile.Lookup("opencode")
		if err != nil {
			t.Fatal(err)
		}
		p.RequiredEnv["OPENCODE_CONFIG_CONTENT"] = tc.content
		for _, effort := range []string{"", "high"} {
			cfg := &agentbox.Config{Agent: "opencode", Model: "provider/nested/model", Effort: effort}
			reason := tc.reason
			if effort == "" && (reason == targetReason || tc.modelOnlyAllowed) {
				reason = ""
			}
			pair := tc.target != "" && effort != ""
			args := slices.Concat([]string{"opencode"}, tc.extra)
			got, selection, launch := selectManagedModel(t.Context(), cfg, p, "", args)
			want := session.ModelSelection{Reason: reason}
			wantArgs := slices.Clone(args)
			if reason != owner {
				wantArgs = slices.Insert(wantArgs, 1, "--model", cfg.Model)
				want.Model, want.Source = cfg.Model, "opencode argv"
			}
			if pair {
				want.Effort, want.Source = cfg.Effort, "opencode argv and agent."+tc.target+" config"
			}
			if selection == nil || *selection != want || !slices.Equal(got, wantArgs) || (p != launch) != pair {
				t.Fatalf("%s %q effort %q: args %q selection %+v, want %q %+v", tc.content, tc.extra, effort, got, selection, wantArgs, want)
			}
			if p.RequiredEnv["OPENCODE_CONFIG_CONTENT"] != tc.content {
				t.Fatal("original profile was changed")
			}
			if pair {
				var merged struct{ Agent map[string]map[string]any }
				if err := json.Unmarshal([]byte(launch.RequiredEnv["OPENCODE_CONFIG_CONTENT"]), &merged); err != nil {
					t.Fatal(err)
				}
				if merged.Agent[tc.target]["model"] != cfg.Model || merged.Agent[tc.target]["variant"] != cfg.Effort {
					t.Fatalf("incorrect target: %+v", merged)
				}
				var original, result map[string]json.RawMessage
				if err := json.Unmarshal([]byte(tc.content), &original); err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal([]byte(launch.RequiredEnv["OPENCODE_CONFIG_CONTENT"]), &result); err != nil {
					t.Fatal(err)
				}
				for _, name := range []string{"agents", "mode"} {
					if raw := original[name]; raw != nil {
						want, _ := json.Marshal(raw)
						if string(result[name]) != string(want) {
							t.Fatalf("profile %s changed: %s to %s", name, raw, result[name])
						}
					}
				}
				cfg.Effort = ""
				_, second, next := selectManagedModel(t.Context(), cfg, p, "", args)
				if next != p || second.Effort != "" || next.RequiredEnv["OPENCODE_CONFIG_CONTENT"] != tc.content {
					t.Fatal("launch settings leaked")
				}
			}
		}
	}
}

func TestOpenCodeModelConfigSurvivesWrapping(t *testing.T) {
	p, err := agentprofile.Lookup("opencode")
	if err != nil {
		t.Fatal(err)
	}
	const key = "OPENCODE_CONFIG_CONTENT"
	const original = `{"share":"disabled","instructions":["{{state_dir}}/prompt.md"],"permission":{"bash":"ask"},"plugin":[["file:///one.mjs",{"keep":true}],"file:///two.mjs"],"agent":{"plan":{"description":"keep"},"custom":{"model":"other/model"}},"unknown":{"value":true}}`
	p.RequiredEnv[key] = original
	p.RequiredEnv["OPENCODE_TUI_CONFIG"] = "./explicit.json"
	cfg := &agentbox.Config{Name: "coder", Agent: "opencode", Model: `provider/nested/"{{state_dir}}/{env:SENTINEL}/{file:sentinel}`, Effort: `high"{{state_dir}}{env:SENTINEL}{file:sentinel}`}
	for _, chat := range []bool{false, true} {
		for _, observed := range []bool{false, true} {
			for _, team := range []bool{false, true} {
				cfg.Features = nil
				if chat {
					cfg.Features = []string{"yolo.chat.skill"}
				}
				prompt := agentbox.PromptLaunch{}
				if team {
					prompt = agentbox.PromptLaunch{File: "/tmp/role.md", Selector: "team"}
				}
				args, selection, launch := selectManagedModel(t.Context(), cfg, p, "", []string{"opencode", "--agent=plan", "--prompt", "run"})
				argv := agentLaunchArgv(launch, cfg, observed, "", args, prompt)
				i := slices.Index(argv, "opencode")
				if i < 0 || !slices.Equal(argv[i:], []string{"opencode", "--model", cfg.Model, "--agent=plan", "--prompt", "run"}) || selection.Source != "opencode argv and agent.plan config" {
					t.Fatalf("argv %q selection %+v", argv, selection)
				}
				var content string
				for _, arg := range argv[:i] {
					if value, ok := strings.CutPrefix(arg, key+"="); ok {
						content = value
					}
				}
				if strings.Contains(content, "{{state_dir}}") || strings.Contains(content, "{env:SENTINEL}") || strings.Contains(content, "{file:sentinel}") {
					t.Fatalf("unescaped generated value: %s", content)
				}
				var decoded struct {
					Agent        map[string]map[string]any
					Instructions []string
					Plugin       []json.RawMessage
					Share        string
					Permission   map[string]string
					Unknown      map[string]bool
				}
				if err := json.Unmarshal([]byte(content), &decoded); err != nil {
					t.Fatal(err)
				}
				if decoded.Agent["plan"]["model"] != cfg.Model || decoded.Agent["plan"]["variant"] != cfg.Effort || decoded.Agent["plan"]["description"] != "keep" || decoded.Agent["custom"]["model"] != "other/model" || decoded.Share != "disabled" || decoded.Permission["bash"] != "ask" || !decoded.Unknown["value"] || !slices.Equal(decoded.Instructions, []string{p.StateContainerPath + "/prompt.md"}) {
					t.Fatalf("merged %s", content)
				}
				if len(decoded.Plugin) < 2 || string(decoded.Plugin[0]) != `["file:///one.mjs",{"keep":true}]` || string(decoded.Plugin[1]) != `"file:///two.mjs"` || strings.Contains(content, features.OpenCodeResumeServer) != observed || strings.Contains(content, features.OpenCodeDeliveryServer) != chat || !slices.Contains(argv, "OPENCODE_TUI_CONFIG=./explicit.json") {
					t.Fatalf("wrapper %q", argv)
				}
				if team && !slices.Contains(argv, teamSelectorEnv+"=team") {
					t.Fatalf("team selector lost: %q", argv)
				}
			}
		}
	}
	if p.RequiredEnv[key] != original {
		t.Fatal("original profile changed")
	}
}
