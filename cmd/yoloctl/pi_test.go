package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentboximage"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/modelcatalog"
	"github.com/leogr/yoloctl/internal/spaceenv"
)

func TestPiManagedLaunchAndState(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	profile, err := agentprofile.Lookup("pi")
	if err != nil {
		t.Fatal(err)
	}
	cfg := &agentbox.Config{
		Name: "reviewer", Space: "default", Agent: "pi", Account: "personal",
		Image: profile.Image, AgentExtraArgs: []string{"--model", "test-model"},
	}
	argv, _, err := resolveSessionArgv(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"env", "-u", "YOLOCTL_PROMPT_FILE", "-u", teamSelectorEnv, "PI_CODING_AGENT_DIR=/home/sandbox/.pi/agent",
		"env", "-u", "YOLOCTL_AGENT_GEN", "-u", "YOLOCTL_AGENT_LAUNCH",
		"pi", "--model", "test-model"}
	if !slices.Equal(argv, want) {
		t.Fatalf("managed launch = %v, want %v", argv, want)
	}
	mount, err := resolveAgentStateMount(profile, cfg)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := layout.AccountStatePath("personal", "pi")
	if err != nil {
		t.Fatal(err)
	}
	if !mount.Enabled || mount.Source != leaf || mount.Destination != "/home/sandbox/.pi" {
		t.Fatalf("wrong native leaf bind: %+v", mount)
	}
	effective, err := agentbox.EffectiveFeaturesStrict(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(effective, []string{"pi", "github"}) {
		t.Fatalf("effective features = %v", effective)
	}
	runtime, err := agentbox.RuntimeFeatures(cfg)
	if err != nil {
		t.Fatal(err)
	}
	_, recipe, installed, err := agentboximage.ComposedImageRef(cfg.Image, runtime)
	if err != nil || !installed || !strings.Contains(recipe, "@earendil-works/pi-coding-agent@latest") {
		t.Fatalf("Pi image does not install CLI: installed=%v, error=%v", installed, err)
	}
	// The agent's own package goes to the managed prefix, never the user's.
	if !strings.Contains(recipe, "npm install -g --prefix=/opt/yoloctl/npm --cache=\"/var/cache/yoloctl/npm/$(id -u)\" --prefer-online -- '@earendil-works/pi-coding-agent@latest'") || strings.Contains(recipe, "@earendil-works/pi-coding-agent@latest --prefix=/home/sandbox/.npm-global") {
		t.Fatalf("Pi image does not install the agent in the managed prefix:\n%s", recipe)
	}
	if profile.NpmPackage != "@earendil-works/pi-coding-agent" {
		t.Fatalf("update package = %q", profile.NpmPackage)
	}
	argv = npmInstallGlobalAtLatestArgs(cfg.Name, profile.NpmPackage)
	if !slices.Contains(argv, "@earendil-works/pi-coding-agent@latest") || !slices.Contains(argv, "--prefix=/opt/yoloctl/npm") {
		t.Fatalf("Pi update does not use managed npm installation: %v", argv)
	}
}

func TestPiNativeImportDoesNotCopySettingsOrSynchronize(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	hostHome := t.TempDir()
	t.Setenv("HOME", hostHome)
	native := fakeNativeAccounts(t)
	mustCreate(t, "personal")
	hostDir := filepath.Join(hostHome, ".pi", "agent")
	if err := os.MkdirAll(hostDir, 0700); err != nil {
		t.Fatal(err)
	}
	const initial = `{"openai":{"type":"api_key","key":"synthetic-import"}}`
	hostAuth := filepath.Join(hostDir, "auth.json")
	if err := os.WriteFile(hostAuth, []byte(initial), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hostDir, "settings.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	out, stderr, err := execAccount(t, newAccountAuthImportCmd(), "", "personal", "pi")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out+stderr, "synthetic-import") {
		t.Fatal("import printed credential contents")
	}
	dst := filepath.Join(native("personal", "pi"), "agent", "auth.json")
	raw, err := os.ReadFile(dst)
	if err != nil || string(raw) != initial {
		t.Fatalf("import did not copy native credentials: %v", err)
	}
	info, err := os.Stat(dst)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("import permissions: %v, %v", info, err)
	}
	if _, err := os.Stat(filepath.Join(native("personal", "pi"), "agent", "settings.json")); !os.IsNotExist(err) {
		t.Fatal("credential import unexpectedly copied settings")
	}
	const refreshed = `{"openai":{"type":"api_key","key":"synthetic-agent-refresh"}}`
	if err := os.WriteFile(dst, []byte(refreshed), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(hostAuth); err != nil {
		t.Fatal(err)
	}
	if _, _, err := execAccount(t, newAccountAuthStatusCmd(), "", "personal", "pi"); err != nil {
		t.Fatal(err)
	}
	raw, err = os.ReadFile(dst)
	if err != nil || string(raw) != refreshed {
		t.Fatal("status changed agent-owned credentials or depended on the host file")
	}
}

func TestPiCatalogCompletion(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, path := range [][]string{{"agent", "show"}, {"agent", "copy"}, {"agent", "update"}} {
		got, _ := runCompleter(t, nil, path...)
		if !slices.Contains(got, "pi") {
			t.Fatalf("%v does not complete Pi: %v", path, got)
		}
	}
	for _, path := range [][]string{{"account", "auth", "import"}, {"account", "auth", "status"}} {
		got, _ := runCompleter(t, []string{"personal"}, path...)
		if !slices.Contains(got, "pi") {
			t.Fatalf("%v does not complete Pi: %v", path, got)
		}
	}
}

// While another install replaces the files, a second update must not save a
// model list: it would be the old version's, beside the new version.
func TestPiUpdateWhileAnotherRunsSavesNoModelList(t *testing.T) {
	const child = "YOLOCTL_TEST_PI_UPDATE_BUSY"
	if os.Getenv(child) != "1" {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestPiUpdateWhileAnotherRunsSavesNoModelList$")
		cmd.Env = append(os.Environ(), child+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("native fixture failed: %v\n%s", err, out)
		}
		return
	}
	disk := t.TempDir()
	config := filepath.Join(disk, "config")
	if err := os.Mkdir(config, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := spaceenv.Configure(spaceenv.Context{
		Schema: 1, Space: "work", DiskID: agentbox.NewIdentity(), DiskUUID: "fixture",
		DiskMount: disk, ConfigDir: config, CatalogDir: spaceenv.CatalogRoot, HostConfigRoot: filepath.Join(disk, "host"),
		UID: 1000, GID: 1000, Bundle: "fixture", Generation: "fixture",
	}); err != nil {
		t.Fatal(err)
	}
	registry := modelcatalog.Registry{Root: t.TempDir()}
	piUpdateRegistry = func() (modelcatalog.Registry, error) { return registry, nil }
	engine, id := t.TempDir(), strings.Repeat("b", 64)
	t.Setenv("YOLOCTL_TEST_PI_ENGINE", engine)
	t.Setenv("PATH", engine+string(os.PathListSeparator)+os.Getenv("PATH"))
	heldNpmLock(t, engine)
	script := fmt.Sprintf(`#!/bin/sh
printf '%%s\n' "$*" >>"$YOLOCTL_TEST_PI_ENGINE/calls"
case "$*" in
    inspect*) printf '%%s' '[{"Id":"%s","Name":"coder","State":{"Status":"running","Running":true,"StartedAt":"2026-01-01T00:00:00Z"}}]' ;;
    *npm-install*) while [ "$1" != sh ]; do shift; done; "$@" || exit 1 ;; # nerdctl ends with 1 for any status
    *) exit 97 ;;
esac
`, id)
	if err := os.WriteFile(filepath.Join(engine, "nerdctl"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	err := installPiWithCatalog(t.Context(), container.NewWithOutput("work", io.Discard, io.Discard), id, "coder", "pi")
	if !errors.Is(err, errNpmInstallRunning) {
		t.Fatalf("busy update: %v", err)
	}
	calls, err := os.ReadFile(filepath.Join(engine, "calls"))
	if err != nil || strings.Contains(string(calls), " cat -- ") {
		t.Fatalf("read the files of an unfinished install: %q, %v", calls, err)
	}
}
