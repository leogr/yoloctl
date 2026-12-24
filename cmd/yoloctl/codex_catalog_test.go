package main

import (
	"bytes"
	"context"
	"encoding/json"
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
	"github.com/leogr/yoloctl/internal/agentnpm"
	"github.com/leogr/yoloctl/internal/boxdata"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/modelcatalog"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/strictyaml"
)

func TestCodexUpdateKeepsDefaultsBoundToTheInstallation(t *testing.T) {
	const child = "YOLOCTL_TEST_CODEX_UPDATE_STEPS"
	if os.Getenv(child) != "1" {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestCodexUpdateKeepsDefaultsBoundToTheInstallation$")
		cmd.Env = append(os.Environ(), child+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return
	}
	store, _ := nativeTeamAdmissionFixture(t)
	npmFailed := errors.New("npm install failed")
	runGone := &container.StoppedDuringOperation{Box: "coder", Next: "capturing its Codex catalog"}
	captureFailed := errors.New("capture failed")
	for i, test := range []struct {
		name        string
		installErr  error
		after       string
		canceled    bool
		captureErr  error
		replaced    bool
		unavailable bool
		wantErr     error
		want        []string
	}{
		{name: "same-version reinstall", want: []string{"fingerprint", "verify", "clear", "install", "capture", "verify", "publish"}},
		{name: "old package intact", installErr: npmFailed, after: "old", wantErr: npmFailed, want: []string{"fingerprint", "verify", "clear", "install", "fingerprint", "verify", "restore"}},
		{name: "same version with damaged executable", installErr: npmFailed, after: "changed", wantErr: npmFailed, want: []string{"fingerprint", "verify", "clear", "install", "fingerprint"}},
		{name: "interrupted after npm", canceled: true, wantErr: context.Canceled, want: []string{"fingerprint", "verify", "clear", "install"}},
		{name: "missing catalog after install", captureErr: captureFailed, unavailable: true, want: []string{"fingerprint", "verify", "clear", "install", "capture", "verify"}},
		{name: "replaced during capture", replaced: true, wantErr: runGone, want: []string{"fingerprint", "verify", "clear", "install", "capture", "verify"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			name := fmt.Sprintf("update-%d", i)
			cfg := &agentbox.Config{Name: name, Space: store.Space, Agent: "codex", Account: "fixture", Image: defaultAgentboxImage, Workdir: agentbox.NewEphemeralWorkdir(), Model: "sol"}
			if err := cfg.Save(); err != nil {
				t.Fatal(err)
			}
			paths, _ := nativeCodexFiles(t, cfg, "sha256:"+strings.Repeat("a", 64))
			before, err := agentbox.ReadCodexProjection(cfg)
			if err != nil || before == nil {
				t.Fatalf("fixture publication: %+v %v", before, err)
			}
			cfg.Model = "terra"
			if err := cfg.Save(); err != nil {
				t.Fatal(err)
			}
			// The production registry/table writer is tested with an isolated
			// registry in agentbox. Here the callbacks persist its selected
			// receipt and the real restore path, under the update state machine.
			data := []string{readManifest(t, paths[0]), readManifest(t, paths[2])}
			first, err := os.Stat(paths[0])
			if err != nil {
				t.Fatal(err)
			}
			owner, err := os.Stat(paths[2])
			if err != nil {
				t.Fatal(err)
			}
			unchanged := func() {
				t.Helper()
				for j, idx := range []int{0, 2} {
					info, err := os.Stat(paths[idx])
					if err != nil || !os.SameFile(info, []os.FileInfo{first, owner}[j]) || readManifest(t, paths[idx]) != data[j] {
						t.Fatalf("maintenance touched %s", paths[idx])
					}
				}
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var calls []string
			installed := false
			captured := &modelcatalog.Catalog{Version: "0.175.0"}
			update := codexUpdateSteps{
				fingerprint: func() (string, error) {
					calls = append(calls, "fingerprint")
					if installed {
						return test.after, nil
					}
					return "old", nil
				},
				verify: func() error {
					calls = append(calls, "verify")
					if test.replaced && installed {
						return runGone
					}
					return nil
				},
				install: func() error {
					calls = append(calls, "install")
					unchanged()
					installed = true
					if test.canceled {
						cancel()
					}
					return test.installErr
				},
				capture: func() (*modelcatalog.Catalog, error) {
					calls = append(calls, "capture")
					return captured, test.captureErr
				},
				publish: func(table *modelcatalog.Catalog) error {
					selection := *before
					selection.RuntimeUpdate = true
					selection.ContainerID = "fixture-run"
					switch table {
					case nil:
						calls = append(calls, "clear")
					case captured:
						calls = append(calls, "publish")
						selection.RuntimeVersion = table.Version
						selection.RuntimeTable = "fixture-capture"
					default:
						t.Fatalf("published another catalog: %+v", table)
					}
					return cfg.RestoreCodexUpdate(selection)
				},
				restore: func() {
					calls = append(calls, "restore")
					if err := cfg.RestoreCodexUpdate(*before); err != nil {
						t.Fatal(err)
					}
				},
			}
			unavailable, err := update.run(ctx)
			unchanged()
			after, readErr := agentbox.ReadCodexProjection(cfg)
			if readErr != nil || after == nil || after.Version != before.Version || after.RequestedModel != before.RequestedModel || after.RequirementsSHA != before.RequirementsSHA || after.Model != before.Model || after.RuntimeUpdate == slices.Contains(calls, "restore") || (after.RuntimeTable != "") != slices.Contains(calls, "publish") {
				t.Fatalf("maintenance receipt %+v %v", after, readErr)
			}
			if unavailable != test.unavailable || !errors.Is(err, test.wantErr) || !slices.Equal(calls, test.want) {
				t.Fatalf("catalog unavailable=%v err=%v calls=%v, want %v", unavailable, err, calls, test.want)
			}
		})
	}
}

func TestCodexRuntimeCatalogCaptureUsesNeutralStateAndEOF(t *testing.T) {
	dir := t.TempDir()
	manifest := filepath.Join(dir, "package.json")
	binary := filepath.Join(dir, "codex")
	if err := os.WriteFile(manifest, []byte(`{"version":"0.175.0"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(binary, []byte(`#!/bin/sh
set -eu
test "$#" = 3
test "$1 $2 $3" = "debug models --bundled"
test "$PWD" -ef "$CODEX_HOME"
test "$PWD" -ef "$HOME"
test ! -e "$HOME/config.toml"
test -z "${OPENAI_API_KEY:-}"
if read -r line; then exit 1; fi
printf '%s\n' '{"models":[{"slug":"gpt-6.2-sol","visibility":"list"}]}'
`), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPENAI_API_KEY", "fixture-absent-from-capture")
	cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", codexCaptureScript, "test-capture", manifest, binary, container.SystemExecPath)
	raw, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	table, err := decodeInstalledCodexCatalog(raw, "linux/amd64")
	if err != nil || table.Version != "0.175.0" || table.Families["sol"].ID != "gpt-6.2-sol" {
		t.Fatalf("captured catalog: %+v, %v", table, err)
	}
}

func TestCodexFailedInstallDoesNotRestoreDefaultsWithAnUnusableExecutable(t *testing.T) {
	if _, err := exec.LookPath("sha256sum"); err != nil {
		t.Skip("the managed Linux fingerprint requires sha256sum")
	}
	for _, lose := range []string{"launcher", "native"} {
		t.Run(lose, func(t *testing.T) {
			dir := t.TempDir()
			manifest := filepath.Join(dir, "package.json")
			launcher := filepath.Join(dir, "codex.js")
			binary := filepath.Join(dir, "node_modules", "platform", "vendor", "target", "bin", "codex")
			if err := os.MkdirAll(filepath.Dir(binary), 0o700); err != nil {
				t.Fatal(err)
			}
			for _, file := range []string{manifest, launcher, binary, filepath.Join(dir, "node_modules", "platform", "package.json")} {
				if err := os.WriteFile(file, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			fingerprint := func() (string, error) {
				cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", codexFingerprintScript,
					"test-fingerprint", manifest, launcher, "platform", dir, "target")
				raw, err := cmd.Output()
				return string(raw), err
			}
			if raw, err := fingerprint(); err != nil || raw == "" {
				t.Fatalf("intact installation fingerprint: %q, %v", raw, err)
			}
			npmFailed := errors.New("npm install failed")
			cleared := false
			steps := codexUpdateSteps{
				fingerprint: fingerprint,
				verify:      func() error { return nil },
				publish: func(table *modelcatalog.Catalog) error {
					cleared = table == nil
					return nil
				},
				install: func() error {
					file := binary
					if lose == "launcher" {
						file = launcher
					}
					if err := os.Chmod(file, 0o644); err != nil {
						t.Fatal(err)
					}
					return npmFailed
				},
				restore: func() { t.Fatal("restored defaults for a non-executable install") },
			}
			if _, err := steps.run(t.Context()); !errors.Is(err, npmFailed) || !cleared {
				t.Fatalf("failed install returned %v, cleared=%v", err, cleared)
			}
		})
	}
}

func TestCodexUpdateAfterApplyingSavedReadOnlyMount(t *testing.T) {
	const child = "YOLOCTL_TEST_CODEX_UPDATE_SAVED_MOUNT"
	if os.Getenv(child) != "1" {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestCodexUpdateAfterApplyingSavedReadOnlyMount$")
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
	spaceenv.UseCatalogSnapshot(filepath.Join(disk, "catalogs"))
	cfg := &agentbox.Config{
		Name: "coder", Space: "work", Agent: "codex", Account: "shared", ID: agentbox.NewIdentity(),
		Image: "local/codex:fixture", Workdir: agentbox.NewEphemeralWorkdir(),
	}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	// A retained declaration may predate reservation of this mount. Current
	// saves refuse it, so create the historical input directly.
	saveOld := func() {
		t.Helper()
		raw, err := strictyaml.Marshal(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(cfg.Path(), raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	cfg.DataMounts = boxdata.Declarations{agentnpm.CodexDataFolder: boxdata.ReadOnly}

	saveOld()

	engine := t.TempDir()
	t.Setenv("YOLOCTL_TEST_CODEX_ENGINE", engine)
	t.Setenv("PATH", engine+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := os.WriteFile(filepath.Join(engine, "nerdctl"), []byte(`#!/bin/sh
set -eu
printf '%s\n' "$*" >>"$YOLOCTL_TEST_CODEX_ENGINE/calls"
case "$1" in
    inspect) cat "$YOLOCTL_TEST_CODEX_ENGINE/runtime.json" ;;
    exec) exit 0 ;;
    *) exit 97 ;;
esac
`), 0o700); err != nil {
		t.Fatal(err)
	}
	runtime := func(id, setting string) {
		t.Helper()
		image := "sha256:" + strings.Repeat("a", 64)
		state := fmt.Sprintf(`[{"Id":%q,"Name":"coder","Image":%q,"State":{"Status":"running","Running":true,"StartedAt":"2026-01-01T00:00:00Z"},"Config":{"Env":[%q]}}]`,
			id, image, agentnpm.CodexRequirementsEnv+"="+setting)
		if err := os.WriteFile(filepath.Join(engine, "runtime.json"), []byte(state), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	client := container.NewWithOutput(cfg.Space, io.Discard, io.Discard)
	old := strings.Repeat("b", 64)
	runtime(old, "1")
	for _, args := range [][]string{nil, {"--model", "o3"}} {
		cfg.AgentExtraArgs = args
		saveOld()
		err := installCodexWithCatalog(t.Context(), client, old, cfg.Name)
		if !errors.Is(err, errCodexProjectionUnavailable) || err.Error() != cfg.CodexRequirementsMountsError().Error() {
			t.Errorf("same-mode mount change did not name the conflicting mount: %v", err)
		}
	}

	cfg.AgentExtraArgs = nil
	saveOld()
	previous := readInspectRuntime
	t.Cleanup(func() { readInspectRuntime = previous })
	readInspectRuntime = func(context.Context, string, string, *inspectPolicy) (*inspectRuntime, string) {
		return &inspectRuntime{containerID: old, codexProjection: true}, ""
	}
	report := buildInspectReport(t.Context(), cfg.Space, cfg.Name, boxstate.Box{
		Config: cfg, Runtime: boxstate.RuntimeRunning, Container: &container.Container{Name: cfg.Name},
	})
	var human bytes.Buffer
	if err := writeInspectHuman(&human, report); err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	for _, output := range []string{human.String(), string(encoded)} {
		if !strings.Contains(output, cfg.CodexRequirementsMountsError().Error()) {
			t.Errorf("inspect without a model request hid the recreate warning: %q", output)
		}
	}

	// Legacy containers can lack the managed link. Preserve their existing
	// package-only maintenance path.
	replacement := strings.Repeat("c", 64)
	runtime(replacement, "0")
	if err := installCodexWithCatalog(t.Context(), client, replacement, cfg.Name); err != nil {
		t.Fatal("package update in a retained legacy container:", err)
	}
	raw, err := os.ReadFile(filepath.Join(engine, "calls"))
	calls := strings.SplitN(strings.TrimSpace(string(raw)), "\n", 4) // the install's script has several lines
	if err != nil || len(calls) != 4 || !slices.Equal(calls[:3], []string{"inspect --type container coder", "inspect --type container coder", "inspect --type container coder"}) ||
		strings.Count(calls[3], "exec --user ") != 1 ||
		!strings.HasPrefix(calls[3], "exec --user "+agentnpm.User+" ") ||
		!strings.Contains(calls[3], replacement+" ") || !strings.HasSuffix(calls[3], agentnpm.CodexPackage+"@latest") {
		t.Fatalf("expected a single npm update on the replacement: %q, %v", raw, err)
	}
}
