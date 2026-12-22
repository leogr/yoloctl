package features

import (
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentnpm"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/sandbox"
)

const (
	managedCodexInstall = "npm install -g --prefix=/opt/yoloctl/npm --cache=\"/var/cache/yoloctl/npm/$(id -u)\" --prefer-online -- '@openai/codex@latest'"
	homeCodexInstall    = "npm install -g @openai/codex@latest --prefix=/home/sandbox/.npm-global"
	agentPathLine       = "ENV PATH=/opt/yoloctl/npm/bin:$PATH"
)

func render(t *testing.T, names ...string) string {
	t.Helper()
	out, _, has, err := InstallPlan("base", names)
	if err != nil || !has {
		t.Fatalf("InstallPlan(%v): has=%v err=%v", names, has, err)
	}
	return out
}

// The same features put Codex in the managed prefix only where Codex is the
// box's agent (its runtime feature is present); as a tool it keeps the
// user's prefix.
func TestAgentNpmPackageGoesToTheManagedPrefixOnlyForTheAgent(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	tool := render(t, "codex", "github")
	agent := render(t, "codex", "github", AgentNpmRuntime("@openai/codex"))
	if !strings.Contains(tool, homeCodexInstall) || strings.Contains(tool, managedCodexInstall) || strings.Contains(tool, agentPathLine) {
		t.Fatalf("Codex as a tool left the user's prefix:\n%s", tool)
	}
	if strings.Contains(agent, homeCodexInstall) || strings.Count(agent, managedCodexInstall) != 1 {
		t.Fatalf("Codex as the agent is not installed once in the managed prefix:\n%s", agent)
	}
	for _, want := range []string{
		"USER yoloctl-maint\n",
		"useradd --system --gid yoloctl-maint --no-create-home --home-dir /var/lib/yoloctl-maint --shell /usr/sbin/nologin yoloctl-maint",
		"install -d -m 0755 -o yoloctl-maint -g yoloctl-maint /opt/yoloctl/npm",
		"cd /var/lib/yoloctl-maint && HOME=/var/lib/yoloctl-maint TMPDIR=/var/lib/yoloctl-maint " + managedCodexInstall,
		"USER root\n",
	} {
		if !strings.Contains(agent, want) {
			t.Fatalf("managed install lacks %q:\n%s", want, agent)
		}
	}
	// The codex recipe's other step stays in place.
	if !strings.Contains(agent, "--no-install-recommends bubblewrap") {
		t.Fatalf("codex recipe lost bubblewrap:\n%s", agent)
	}
}

// The agent is installed where the first feature supplying it stands, so a
// later feature can already run it; PATH puts it first again at the end.
func TestAgentNpmInstallRunsAtTheFirstSupplyingFeature(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfg)
	writeUserFeature(t, testFeaturesDir(t), "check-codex", "name: check-codex\ndescription: check\ninstall:\n  kind: dockerfile\n  dockerfile: \"RUN codex --version\"\n")
	out := render(t, "codex", "check-codex", "npm", AgentNpmRuntime("@openai/codex"))
	install := strings.Index(out, managedCodexInstall)
	firstPath := strings.Index(out, agentPathLine)
	check := strings.Index(out, "RUN codex --version")
	userPath := strings.Index(out, "ENV PATH=/home/sandbox/.npm-global/bin:$PATH")
	lastPath := strings.LastIndex(out, agentPathLine)
	ordered := install >= 0 && install < firstPath && firstPath < check && check < userPath && userPath < lastPath
	if !ordered {
		t.Fatalf("install %d, PATH %d, check %d, user PATH %d, final PATH %d:\n%s", install, firstPath, check, userPath, lastPath, out)
	}
	if !strings.HasSuffix(out, agentPathLine+"\n") {
		t.Fatalf("the agent folder is not first on the final PATH:\n%s", out)
	}
}

// A profile whose package no feature installs still gets the agent install,
// at the runtime feature's place; a second supplier installs nothing more.
func TestAgentNpmInstallIsAppendedOnceWithoutASupplier(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfg)
	alone := render(t, "github", AgentNpmRuntime("my-cli"))
	if strings.Count(alone, "npm install -g --prefix=/opt/yoloctl/npm --cache=\"/var/cache/yoloctl/npm/$(id -u)\" --prefer-online -- 'my-cli@latest'") != 1 {
		t.Fatalf("custom agent package not installed in the managed prefix:\n%s", alone)
	}
	writeUserFeature(t, testFeaturesDir(t), "my-cli-pinned", "name: my-cli-pinned\ndescription: pinned\ninstall:\n  kind: npm\n  package: my-cli\n  version: 1.2.3\n")
	writeUserFeature(t, testFeaturesDir(t), "my-cli-again", "name: my-cli-again\ndescription: again\ninstall:\n  kind: npm\n  package: my-cli\n")
	both := render(t, "my-cli-pinned", "my-cli-again", AgentNpmRuntime("my-cli"))
	if strings.Count(both, "npm install -g ") != 1 || !strings.Contains(both, "--prefer-online -- 'my-cli@latest'") {
		t.Fatalf("agent package not installed exactly once at latest:\n%s", both)
	}
	// As a tool the pinned feature keeps its version and the user's prefix.
	tool := render(t, "my-cli-pinned")
	if !strings.Contains(tool, "npm install -g my-cli@1.2.3 --prefix=/home/sandbox/.npm-global") || strings.Contains(tool, "/opt/yoloctl") {
		t.Fatalf("custom npm tool changed:\n%s", tool)
	}
}

// A published name with a quote stays one shell word in the recipe, and one
// starting with "-" follows "--", so npm never reads it as an option.
func TestAgentNpmInstallQuotesThePackage(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if out := render(t, AgentNpmRuntime("-tool")); !strings.Contains(out, "--prefer-online -- '-tool@latest'\n") {
		t.Fatalf("dash package not after --:\n%s", out)
	}
	out := render(t, AgentNpmRuntime("o'brien"))
	if !strings.Contains(out, `--prefer-online -- 'o'\''brien@latest'`) {
		t.Fatalf("package not quoted:\n%s", out)
	}
}

func TestOpenCodeCheckFollowsItsPrefix(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if out := render(t, "opencode"); !strings.Contains(out, "test -x /home/sandbox/.npm-global/lib/node_modules/@opencode/cli/bin/opencode.exe") {
		t.Fatalf("OpenCode tool check:\n%s", out)
	}
	if out := render(t, "opencode", AgentNpmRuntime("@opencode/cli")); !strings.Contains(out, "test -x /opt/yoloctl/npm/lib/node_modules/@opencode/cli/bin/opencode.exe") {
		t.Fatalf("OpenCode agent check:\n%s", out)
	}
}

// The managed role is internal: only the composer's runtime list (from the
// box's agent profile) selects it. Public lookups and a standalone image build
// reject the marker, and the Codex feature alone keeps the user's prefix.
func TestAgentNpmRuntimeNameIsInternal(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	name := AgentNpmRuntime("@anthropic-ai/claude-code")
	if strings.Contains(name, "/") {
		t.Fatalf("runtime name %q contains a slash (an OCI reference)", name)
	}
	f, err := LookupRuntime(name)
	if err != nil || f.Install == nil || f.Install.Package != "@anthropic-ai/claude-code" {
		t.Fatalf("LookupRuntime(%q) = %+v, %v", name, f.Install, err)
	}
	if _, err := Lookup(name); err == nil || IsBuiltin(name) {
		t.Fatalf("public lookup accepted the internal marker %q", name)
	}
	if _, err := GenerateDockerfile("base", []string{"codex", AgentNpmRuntime("@openai/codex")}); err == nil {
		t.Fatal("a standalone image build accepted the internal marker")
	}
	out, err := GenerateDockerfile("base", []string{"codex"})
	if err != nil || !strings.Contains(out, homeCodexInstall) || strings.Contains(out, "/opt/yoloctl") {
		t.Fatalf("standalone Codex build left the user's prefix (%v):\n%s", err, out)
	}
	for _, bad := range []string{
		agentNpmRuntimePrefix, agentNpmRuntimePrefix + "%zz", agentNpmRuntimePrefix + "a%2fb",
		AgentNpmRuntime("pkg; rm -rf /"), AgentNpmRuntime("a$b"), AgentNpmRuntime("@scope/x y"),
	} {
		if _, err := LookupRuntime(bad); err == nil {
			t.Fatalf("invalid runtime name %q accepted", bad)
		}
	}
}

func TestManagedCodexBundleCaptureIsOfflineAndOnlyRunsOnce(t *testing.T) {
	const pkg = "@openai/codex"
	npm := &npmInstaller{agent: pkg}
	first := codexInstall(npm)
	if strings.Count(first, "debug models --bundled") != 1 {
		t.Fatalf("expected one capture in %s", first)
	}
	installAt := strings.Index(first, "npm install -g")
	captureAt := strings.Index(first, "RUN --network=none")
	rootAt := strings.LastIndex(first, "USER root")
	if installAt < 0 || captureAt < installAt || rootAt < captureAt ||
		!strings.Contains(first, `CODEX_HOME="$state"`) || !strings.Contains(first, "</dev/null") {
		t.Fatalf("capture did not use the installed program and private state: %s", first)
	}
	stamp := `cp -- ` + agentnpm.PackageJSON(pkg) + ` "$state/package.json"`
	capture := strings.Index(first, "debug models --bundled")
	if stampAt := strings.Index(first, stamp); stampAt < captureAt || stampAt > capture ||
		!strings.Contains(first, `mv -- "$state/package.json" `+agentnpm.CodexCaptureManifest) {
		t.Fatal("the captured catalog did not record its producer's package version")
	}
	if later := npm.install(pkg, "latest"); later != "" {
		t.Fatalf("repeated managed install or capture: %s", later)
	}
	if unmanaged := codexInstall(nil); strings.Contains(unmanaged, "debug models --bundled") {
		t.Fatal("unmanaged npm install captured a managed catalog")
	}
}

func TestCodexRequirementsShimPreservesOriginalUntilProjectionIsReady(t *testing.T) {
	root := t.TempDir()
	shim := filepath.Join(root, "entrypoint")
	system := filepath.Join(root, "etc", agentnpm.CodexRequirementsFile)
	projected := filepath.Join(root, "box", agentnpm.CodexRequirementsFile)
	for _, file := range []string{system, projected} {
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for file, raw := range map[string]string{
		shim:      "#!/bin/sh\nexec \"$@\"\n",
		system:    "image requirements",
		projected: "merged requirements",
	} {
		if err := os.WriteFile(file, []byte(raw), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	recipe := codexRequirementsDockerfile()
	_, tail, ok := strings.Cut(recipe, "RUN <<'YOLOCTL_CODEX_SETUP'\n")
	setup, _, ended := strings.Cut(tail, "\nYOLOCTL_CODEX_SETUP\n")
	if !ok || !ended {
		t.Fatal("missing image setup script")
	}
	setup = strings.NewReplacer(
		sandbox.EntrypointShimPath, shim,
		path.Join(layout.BoxDataGuestRoot, agentnpm.CodexDataFolder, agentnpm.CodexRequirementsFile), projected,
		agentnpm.CodexRequirementsPath, system,
		"/etc/codex", filepath.Dir(system),
	).Replace(setup)
	if out, err := exec.CommandContext(t.Context(), "/bin/sh", "-c", setup).CombinedOutput(); err != nil {
		t.Fatalf("install the shim: %v\n%s", err, out)
	}
	for _, test := range []struct {
		flag, want string
	}{
		{"", "image requirements"},
		{"1", "merged requirements"},
		{"1", "merged requirements"},
	} {
		t.Setenv(agentnpm.CodexRequirementsEnv, test.flag)
		run := exec.CommandContext(t.Context(), shim, "/bin/cat", system)
		out, err := run.CombinedOutput()
		if err != nil || string(out) != test.want {
			t.Fatalf("start with projection flag %q: %q, %v", test.flag, out, err)
		}
	}
}

func TestDockerfileFragmentsAfterNpmInstall(t *testing.T) {
	const follow = "RUN install -d /usr/local/share/yoloctl\n"
	for _, tc := range []struct {
		name  string
		agent string
	}{
		{name: "tool"},
		{name: "agent", agent: "@earendil-works/pi-coding-agent"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			npm := &npmInstaller{agent: tc.agent}
			install := npm.install("@earendil-works/pi-coding-agent", "latest")
			want := install + "\n" + follow
			for _, fragments := range [][]string{
				{install, "", follow},
				{install + "\n", follow},
				{install, "\n" + follow},
			} {
				if got := joinDockerfileFragments(fragments...); got != want {
					t.Errorf("joined recipe:\n%s\nwant:\n%s", got, want)
				}
			}
		})
	}
}

func TestPiCatalogLabelOnlyOnTheManagedInstall(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	label := "LABEL " + agentnpm.PiCatalogLabel + "=1"
	if strings.Contains(render(t, "pi"), label) {
		t.Fatal("a tool install advertised a managed table")
	}
	agent := render(t, "pi", AgentNpmRuntime(agentnpm.PiPackage))
	if strings.Count(agent, label) != 1 || strings.Count(agent, agentnpm.PiPackage+"@latest") != 1 {
		t.Fatalf("managed Pi install missing catalog label or latest install: %s", agent)
	}
}
