package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/account"
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentboximage"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/agentsession/observe"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/features"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/modelcatalog"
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
		"opencode", "--standalone", "--auto", "--model", "test-model",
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
	if err != nil || !installed || !strings.Contains(recipe, "@opencode/cli@latest") {
		t.Fatalf("OpenCode image does not install CLI: installed=%v, error=%v", installed, err)
	}
	for _, required := range []string{"--no-install-recommends ripgrep", "test -x /opt/yoloctl/npm/lib/node_modules/@opencode/cli/bin/opencode.exe"} {
		if !strings.Contains(recipe, required) {
			t.Fatalf("OpenCode recipe is missing %q", required)
		}
	}
	// The agent's own package goes to the managed prefix, never the user's.
	if !strings.Contains(recipe, "npm install -g --prefix=/opt/yoloctl/npm --cache=\"/var/cache/yoloctl/npm/$(id -u)\" --prefer-online -- '@opencode/cli@latest'") || strings.Contains(recipe, "@opencode/cli@latest --prefix=/home/sandbox/.npm-global") {
		t.Fatalf("OpenCode image does not install the agent in the managed prefix:\n%s", recipe)
	}
	if profile.NpmPackage != "@opencode/cli" {
		t.Fatalf("update package = %q", profile.NpmPackage)
	}
	argv = npmInstallGlobalAtLatestArgs(cfg.Name, profile.NpmPackage)
	if !slices.Contains(argv, "@opencode/cli@latest") || !slices.Contains(argv, "--prefix=/opt/yoloctl/npm") {
		t.Fatalf("OpenCode update does not use managed npm installation: %v", argv)
	}
}

func TestOpenCodeSignInHasNoFileRoute(t *testing.T) {
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	hostHome := t.TempDir()
	t.Setenv("HOME", hostHome)
	native := fakeNativeAccounts(t)
	mustCreate(t, "personal")
	host := filepath.Join(hostHome, ".local", "share", "opencode", "auth.json")
	if err := os.MkdirAll(filepath.Dir(host), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(host, []byte(`{"openai":{"type":"api","key":"synthetic-import"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	builtin, err := agentprofile.Lookup("opencode")
	if err != nil {
		t.Fatal(err)
	}
	copied, custom := *builtin, *builtin
	copied.Auth = &agentprofile.AuthSpec{CredentialFile: "auth.json", ImportHomeDir: ".local/share/opencode"}
	custom.Auth = &agentprofile.AuthSpec{CredentialFile: "keys/mine.json"}
	withFile := func(name string) *agentprofile.Profile {
		p := *builtin
		p.Auth = &agentprofile.AuthSpec{CredentialFile: name}
		return &p
	}
	codex, err := agentprofile.Lookup("codex")
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		profile *agentprofile.Profile
		want    bool
	}{"built-in": {builtin, true}, "copied from OpenCode 1": {&copied, true}, "own file": {&custom, false}, "codex": {codex, false},
		"dotted root file": {withFile("./auth.json"), true}, "root file through a folder": {withFile("sub/../auth.json"), true},
		"file in a folder": {withFile("sub/auth.json"), false}} {
		if got := openCodeSignIn(tc.profile); got != tc.want {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
	const want = "OpenCode 2 stores sign-ins in its database. Sign in inside OpenCode or save a supported API key as an account secret."
	for _, args := range [][]string{{"import"}, {"import", "--file", host}, {"status"}} {
		cmd := newAccountAuthStatusCmd()
		if args[0] == "import" {
			cmd = newAccountAuthImportCmd()
		}
		out, stderr, err := execAccount(t, cmd, "", append([]string{"personal", "opencode"}, args[1:]...)...)
		if err == nil || err.Error() != want || strings.Contains(out+stderr, "synthetic-import") {
			t.Errorf("%v: %v", args, err)
		}
	}
	if _, err := os.Stat(native("personal", "opencode")); !os.IsNotExist(err) {
		t.Fatalf("refused import or status wrote native state: %v", err)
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
	p.RequiredEnv[openCodeConfigEnv] = `{"share":"disabled","instructions":["file.md"],"plugin":[["file:///old.mjs",{"enabled":true}]],"plugins":[{"package":"file:///one","options":{"enabled":true}},"-yoloctl.*"]}`
	original := p.RequiredEnv[openCodeConfigEnv]
	got := agentLaunchArgv(p, &agentbox.Config{}, true, "", []string{"opencode"}, agentbox.PromptLaunch{})
	want := openCodeConfigEnv + `={"instructions":["file.md"],"plugin":["file:///usr/local/share/yoloctl/opencode",["file:///old.mjs",{"enabled":true}]],"plugins":[{"package":"file:///one","options":{"enabled":true}},"-yoloctl.*"],"share":"disabled"}`
	if !slices.Contains(got, want) {
		t.Fatalf("managed launch = %q, want %q", got, want)
	}
	if got[0] != "env" || got[len(got)-1] != "opencode" || strings.Contains(strings.Join(got, " "), "OPENCODE_TUI_CONFIG") {
		t.Fatalf("OpenCode is not started directly: %q", got)
	}
	if p.RequiredEnv[openCodeConfigEnv] != original {
		t.Fatal("modified original profile")
	}
	// The order counts: an entry that switches a plugin off has to follow it.
	// An entry that already loads the folder stays alone, with its options.
	const folder = features.OpenCodeResumeServer
	for _, tc := range []struct{ content, want string }{
		{``, `{"plugins":["` + folder + `"]}`},
		{`{"plugins":["-yoloctl.*"]}`, `{"plugins":["` + folder + `","-yoloctl.*"]}`},
		{`{"plugin":["-yoloctl.*"]}`, `{"plugin":["` + folder + `","-yoloctl.*"]}`},
		{`{"plugin":["-yoloctl-opencode-resume-server"],"plugins":["file:///two"]}`, `{"plugin":["` + folder + `","-yoloctl-opencode-resume-server"],"plugins":["file:///two"]}`},
		{`{"plugins":[{"options":{"level":2},"package":"` + folder + `"}]}`, ""},
		{`{"plugin":[["` + folder + `",{"level":2}]],"plugins":["file:///two"]}`, ""},
		{`{"plugin":["file:///one"],"plugins":["` + folder + `"]}`, ""},
	} {
		if merged, ok := openCodeConfigPlugins(tc.content, folder); !ok || merged != cmp.Or(tc.want, tc.content) {
			t.Errorf("%s became %q, want %q", tc.content, merged, cmp.Or(tc.want, tc.content))
		}
	}
	for _, content := range []string{`{`, `null`, `[]`, `{"plugins":{}}`, `{"plugin":{}}`} {
		if merged, ok := openCodeConfigPlugins(content, features.OpenCodeResumeServer); ok {
			t.Fatalf("%s became %q", content, merged)
		}
	}
}

// openCodePlugins names what the inline configuration loads, in its order.
func openCodePlugins(t *testing.T, content string) []string {
	t.Helper()
	config, ok := openCodeConfig(content)
	if !ok {
		t.Fatalf("invalid configuration %q", content)
	}
	var entries []json.RawMessage
	if raw, ok := config["plugins"]; ok {
		if err := json.Unmarshal(raw, &entries); err != nil {
			t.Fatal(err)
		}
	}
	var out []string
	for _, entry := range entries {
		out = append(out, openCodePluginPackage(entry))
	}
	return out
}

// openCodeLaunchConfig is the inline configuration that a launch carries.
func openCodeLaunchConfig(t *testing.T, argv []string) string {
	t.Helper()
	for _, arg := range argv {
		if content, ok := strings.CutPrefix(arg, openCodeConfigEnv+"="); ok {
			return content
		}
	}
	t.Fatalf("no configuration in %q", argv)
	return ""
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
	profile.RequiredEnv["OPENCODE_CONFIG_CONTENT"] = `{"share":"disabled","plugins":["file:///owner"]}`
	cfg := &agentbox.Config{Features: []string{"yolo.chat.skill"}}
	for _, observed := range []bool{false, true} {
		launch := agentLaunchProfile(profile, cfg, observed, "")
		content := launch.RequiredEnv[openCodeConfigEnv]
		want := []string{features.OpenCodeDeliveryServer, "file:///owner"}
		if observed {
			want = slices.Insert(want, 0, features.OpenCodeResumeServer)
		}
		if got := openCodePlugins(t, content); !slices.Equal(got, want) || !strings.Contains(content, `"share":"disabled"`) {
			t.Fatalf("observed %t config = %q", observed, content)
		}
		if again, ok := openCodeConfigPlugins(content, features.OpenCodeDeliveryServer); !ok || again != content {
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
		var want []string
		if chat {
			want = []string{features.OpenCodeDeliveryServer}
		}
		if !slices.Equal(openCodePlugins(t, openCodeLaunchConfig(t, argv)), want) ||
			!slices.Equal(argv[len(argv)-len(cfg.AgentExtraArgs)-3:], append([]string{"opencode", "--standalone", "--auto"}, cfg.AgentExtraArgs...)) {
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
	const unmapped = "Model %s is not mapped. yoloctl passed it unchanged. Effort %s is not mapped. yoloctl passed it unchanged."
	if marker.ModelSelection == nil || *marker.ModelSelection != (session.ModelSelection{Model: "test/smoke", Effort: "high", Source: "opencode config", Reason: fmt.Sprintf(unmapped, "test/smoke", "high")}) ||
		!strings.Contains(openCodeLaunchConfig(t, firstArgv), `"model":{"model":"smoke","providerID":"test","variant":"high"}`) {
		t.Fatalf("first model selection %+v argv %q", marker.ModelSelection, firstArgv)
	}
	if first.Assigned != nil || first.Launch.Kind != agentsession.KindLearn ||
		slices.Contains(firstArgv, "--continue") || slices.Contains(firstArgv, "--session") {
		t.Fatalf("first launch = %+v, argv %q", first.Launch, firstArgv)
	}
	if got := openCodePlugins(t, openCodeLaunchConfig(t, firstArgv)); !slices.Equal(got, []string{features.OpenCodeResumeServer}) {
		t.Fatalf("managed launch loads %q", got)
	}
	if i := slices.Index(firstArgv, "opencode"); !slices.Equal(firstArgv[i:], []string{"opencode", "--standalone", "--auto", "./project"}) {
		t.Fatalf("fresh argv = %q", firstArgv)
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
		!slices.Equal(argv[i:], []string{"opencode", "--session", id, "--standalone", "--auto", "./project"}) {
		t.Fatalf("exact resume argv = %q", argv)
	}
	if selection := f.marker[cfg.Name].ModelSelection; selection == nil || *selection != (session.ModelSelection{Reason: "The saved request is for a new conversation. yoloctl asked the agent to resume the previous conversation."}) || strings.Contains(openCodeLaunchConfig(t, argv), `"model"`) {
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
	if selection := f.marker[cfg.Name].ModelSelection; selection == nil || *selection != (session.ModelSelection{Model: nextModel, Effort: nextEffort, Source: "opencode config", Reason: fmt.Sprintf(unmapped, nextModel, nextEffort)}) || !strings.Contains(openCodeLaunchConfig(t, f.starts[2]), `"model":{"model":"next","providerID":"test","variant":"low"}`) {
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

// The request is OpenCode's default model, never an option: the full screen
// refuses --model. Personal arguments follow once, exactly as they were saved.
func TestOpenCodeRequestIsOnlyInTheConfiguration(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	table := &modelcatalog.Catalog{
		Version:  "2.6.6",
		Models:   map[string]modelcatalog.Model{"p/team/m": {ID: "p/team/m", Efforts: []string{"low"}}, "p/m-2": {ID: "p/m-2"}},
		Families: map[string]modelcatalog.Model{"p/m": {ID: "p/m-2"}},
	}
	const skipped = "yoloctl supplied the model and skipped the effort. Choose a level from OpenCode’s model list without a # sign."
	for _, tc := range []struct {
		name, model, effort, want string
		table                     *modelcatalog.Catalog
		selection                 session.ModelSelection
	}{
		{name: "known", model: "p/team/m", effort: "low", table: table,
			want:      `{"model":"team/m","providerID":"p","variant":"low"}`,
			selection: session.ModelSelection{Model: "p/team/m", Effort: "low", Source: "OpenCode", Version: "2.6.6"}},
		{name: "family", model: "p/m", table: table,
			want:      `{"model":"m-2","providerID":"p"}`,
			selection: session.ModelSelection{Model: "p/m-2", Source: "OpenCode", Version: "2.6.6"}},
		{name: "unknown", model: "p/other", effort: "odd", table: table,
			want:      `{"model":"other","providerID":"p","variant":"odd"}`,
			selection: session.ModelSelection{Model: "p/other", Effort: "odd", Source: "OpenCode", Version: "2.6.6", Reason: "Model p/other is not mapped. yoloctl passed it unchanged. Effort odd is not mapped. yoloctl passed it unchanged."}},
		{name: "no table", model: "p/team/m",
			want:      `{"model":"team/m","providerID":"p"}`,
			selection: session.ModelSelection{Model: "p/team/m", Source: "opencode config", Reason: "Model p/team/m is not mapped. yoloctl passed it unchanged."}},
		{name: "effort with a hash", model: "p/team/m", effort: "bad#v", table: table,
			want:      `{"model":"team/m","providerID":"p"}`,
			selection: session.ModelSelection{Model: "p/team/m", Source: "OpenCode", Version: "2.6.6", Reason: skipped}},
		{name: "effort alone", effort: "low", table: table,
			selection: session.ModelSelection{Reason: "To request an effort in OpenCode, save it with a model in the form provider/model."}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &agentbox.Config{Name: "open", Agent: "opencode", Model: tc.model, Effort: tc.effort, AgentExtraArgs: []string{"--agent", "plan", ""}}
			argv, selection, err := untrackedArgv(t.Context(), cfg, "", agentbox.PromptLaunch{}, false, tc.table, modelcatalog.Resolution{}, nil)
			if err != nil {
				t.Fatal(err)
			}
			if i := slices.Index(argv, "opencode"); i < 0 || !slices.Equal(argv[i:], []string{"opencode", "--standalone", "--auto", "--agent", "plan", ""}) {
				t.Fatalf("argv = %q", argv)
			}
			if selection == nil || *selection != tc.selection {
				t.Fatalf("selection = %+v, want %+v", selection, tc.selection)
			}
			config, _ := openCodeConfig(openCodeLaunchConfig(t, argv))
			if string(config["model"]) != tc.want || string(config["share"]) != `"disabled"` {
				t.Fatalf("model = %s, want %s", config["model"], tc.want)
			}
		})
	}
}

// A profile that sets the default model itself, or whose configuration can't
// be read, keeps control. Settings of single agents don't: they stay as they
// are, and OpenCode decides between them and the default.
func TestOpenCodeProfileKeepsItsOwnModel(t *testing.T) {
	const owner = "the custom agent profile controls model and effort"
	for _, tc := range []struct{ content, reason string }{
		{content: `{"model":"native/key"}`, reason: owner},
		{content: `{"model":null}`, reason: owner},
		{content: `null`, reason: owner},
		{content: `{`, reason: owner},
		{content: ``},
		{content: `{"default_agent":"plan","agents":{"plan":{"model":"native/key","system":"Keep this prompt"}}}`},
	} {
		p, err := agentprofile.Lookup("opencode")
		if err != nil {
			t.Fatal(err)
		}
		p.RequiredEnv[openCodeConfigEnv] = tc.content
		cfg := &agentbox.Config{Agent: "opencode", Model: "provider/nested/model", Effort: "high"}
		argv := []string{"opencode", "--standalone", "--auto"}
		got, selection, launch := selectManagedModel(t.Context(), cfg, p, "", argv)
		if !slices.Equal(got, argv) || selection == nil || p.RequiredEnv[openCodeConfigEnv] != tc.content {
			t.Fatalf("%s: argv %q selection %+v profile %q", tc.content, got, selection, p.RequiredEnv[openCodeConfigEnv])
		}
		if tc.reason != "" {
			if *selection != (session.ModelSelection{Reason: tc.reason}) || launch != p {
				t.Fatalf("%s: selection %+v", tc.content, selection)
			}
			continue
		}
		before, _ := openCodeConfig(tc.content)
		after, ok := openCodeConfig(launch.RequiredEnv[openCodeConfigEnv])
		if !ok || string(after["model"]) != `{"model":"nested/model","providerID":"provider","variant":"high"}` || selection.Model != cfg.Model {
			t.Fatalf("%s became %s, selection %+v", tc.content, launch.RequiredEnv[openCodeConfigEnv], selection)
		}
		delete(after, "model")
		if len(after) != len(before) {
			t.Fatalf("%s lost settings: %v", tc.content, after)
		}
		for name, raw := range before {
			if string(after[name]) != string(raw) {
				t.Fatalf("%s changed from %s to %s", name, raw, after[name])
			}
		}
	}
}

func TestOpenCodeModelConfigSurvivesWrapping(t *testing.T) {
	p, err := agentprofile.Lookup("opencode")
	if err != nil {
		t.Fatal(err)
	}
	const original = `{"share":"disabled","instructions":["{{state_dir}}/prompt.md"],"permission":{"bash":"ask"},"plugins":[{"package":"file:///one","options":{"keep":true}},"file:///two"],"agents":{"custom":{"model":"other/model"}},"unknown":{"value":true}}`
	p.RequiredEnv[openCodeConfigEnv] = original
	cfg := &agentbox.Config{Name: "coder", Agent: "opencode", Model: `provider/nested/"{{state_dir}}/{env:SENTINEL}/{file:sentinel}`, Effort: `high"{{state_dir}}{env:SENTINEL}{file:sentinel}`}
	for _, chat := range []bool{false, true} {
		for _, observed := range []bool{false, true} {
			for _, team := range []bool{false, true} {
				cfg.Features = nil
				var plugins []string
				prompt := agentbox.PromptLaunch{}
				if team {
					prompt = agentbox.PromptLaunch{File: "/tmp/role.md", Selector: "team"}
					plugins = append(plugins, "file:///tmp/"+agentbox.OpenCodeReminderFolder)
				}
				if observed {
					plugins = append(plugins, features.OpenCodeResumeServer)
				}
				if chat {
					cfg.Features = []string{"yolo.chat.skill"}
					plugins = append(plugins, features.OpenCodeDeliveryServer)
				}
				native := []string{"opencode", "--agent=plan", "--prompt", "run"}
				args, selection, launch := selectManagedModel(t.Context(), cfg, p, "", native)
				argv := agentLaunchArgv(launch, cfg, observed, "", args, prompt)
				i := slices.Index(argv, "opencode")
				if i < 0 || !slices.Equal(argv[i:], native) || selection.Model != cfg.Model || selection.Effort != cfg.Effort {
					t.Fatalf("argv %q selection %+v", argv, selection)
				}
				content := openCodeLaunchConfig(t, argv[:i])
				if strings.Contains(content, "{{state_dir}}") || strings.Contains(content, "{env:SENTINEL}") || strings.Contains(content, "{file:sentinel}") {
					t.Fatalf("unescaped generated value: %s", content)
				}
				var decoded struct {
					Model        struct{ ProviderID, Model, Variant string }
					Agents       map[string]map[string]any
					Instructions []string
					Share        string
					Permission   map[string]string
					Unknown      map[string]bool
				}
				if err := json.Unmarshal([]byte(content), &decoded); err != nil {
					t.Fatal(err)
				}
				if decoded.Model.ProviderID+"/"+decoded.Model.Model != cfg.Model || decoded.Model.Variant != cfg.Effort || decoded.Agents["custom"]["model"] != "other/model" || decoded.Share != "disabled" || decoded.Permission["bash"] != "ask" || !decoded.Unknown["value"] || !slices.Equal(decoded.Instructions, []string{p.StateContainerPath + "/prompt.md"}) {
					t.Fatalf("merged %s", content)
				}
				if got := openCodePlugins(t, content); !slices.Equal(got, append(plugins, "file:///one", "file:///two")) || !strings.Contains(content, `{"package":"file:///one","options":{"keep":true}}`) {
					t.Fatalf("plugins %q in %s", got, content)
				}
				if team && !slices.Contains(argv, teamSelectorEnv+"=team") {
					t.Fatalf("team selector lost: %q", argv)
				}
			}
		}
	}
	if p.RequiredEnv[openCodeConfigEnv] != original {
		t.Fatal("original profile changed")
	}
}

// A box from an earlier version can hold a model with a # sign and personal
// arguments that OpenCode 2 refuses. One box set corrects both, and a comma
// inside a quoted argument stays in it.
func TestOpenCodeBoxSetCorrectsAStoredBox(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := account.New("default", "main").Save(); err != nil {
		t.Fatal(err)
	}
	cfg := &agentbox.Config{Name: "coder", Space: "default", Agent: "opencode", Account: "main", Image: defaultAgentboxImage, Workdir: agentbox.NewEphemeralWorkdir(), Model: "p/m#fast", AgentExtraArgs: []string{"--model", "p/m", "--agent", "plan"}}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	stubSetReconcile(t)
	before := readManifest(t, cfg.Path())
	for _, model := range []string{"p/n#fast", "p#/m"} {
		if _, _, err := execCmd(t, newAgentboxSetCmd(), "", "coder", "--model="+model); err == nil || err.Error() != "OpenCode needs a model in the form provider/model without a # sign. Use a key from the OpenCode picker." {
			t.Fatalf("%s: %v", model, err)
		}
	}
	if after := readManifest(t, cfg.Path()); after != before {
		t.Fatalf("a refused model changed the box:\n%s", after)
	}
	for _, tc := range []struct {
		flags []string
		model string
		args  []string
	}{
		{[]string{"--model=p/m", "--agent-extra-args="}, "p/m", nil},
		{[]string{`--agent-extra-args=--prompt,"first, second"`}, "p/m", []string{"--prompt", "first, second"}},
		{[]string{"--model="}, "", []string{"--prompt", "first, second"}},
	} {
		if _, _, err := execCmd(t, newAgentboxSetCmd(), "", append([]string{"coder"}, tc.flags...)...); err != nil && !strings.Contains(err.Error(), "declaration is saved") {
			t.Fatalf("%q: %v", tc.flags, err)
		}
		saved, err := agentbox.Load("default", "coder")
		if err != nil {
			t.Fatal(err)
		}
		if saved.Model != tc.model || !slices.Equal(saved.AgentExtraArgs, tc.args) {
			t.Fatalf("%q saved model %q and arguments %q", tc.flags, saved.Model, saved.AgentExtraArgs)
		}
		argv, _, err := resolveSessionArgv(t.Context(), saved)
		if err != nil {
			t.Fatal(err)
		}
		if i := slices.Index(argv, "opencode"); i < 0 || !slices.Equal(argv[i:], append([]string{"opencode", "--standalone", "--auto"}, tc.args...)) {
			t.Fatalf("%q launches %q", tc.flags, argv)
		}
	}
}

// Saving names a request that OpenCode can't use, before anything launches.
func TestOpenCodeSavedRequestNotice(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	const saved = "Saved the model and effort settings for box coder."
	for _, tc := range []struct{ model, effort, session, want string }{
		{effort: "high", want: saved + " To request an effort in OpenCode, save it with a model in the form provider/model."},
		{effort: "high", session: agentbox.AgentSessionUnmanaged, want: saved + " To request an effort in OpenCode, save it with a model in the form provider/model."},
		{model: "p/m", effort: "bad#v", want: saved + " OpenCode cannot use this effort. Choose a level from OpenCode’s model list without a # sign."},
		{model: "p/m", effort: "high", session: agentbox.AgentSessionNew, want: saved + " With --agent-session-default=new, yoloctl requests them on every launch unless you override the default."},
		{want: "Cleared the model and effort request for new conversations in box coder."},
	} {
		cfg := &agentbox.Config{Name: "coder", Agent: "opencode", Model: tc.model, Effort: tc.effort}
		if tc.session != "" {
			cfg.AgentSession = &agentbox.AgentSession{Default: tc.session}
		}
		if got := savedModelNotice(cfg); got != tc.want {
			t.Errorf("%q %q: %q, want %q", tc.model, tc.effort, got, tc.want)
		}
	}
}
