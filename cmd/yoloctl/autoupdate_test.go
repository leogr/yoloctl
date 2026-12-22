package main

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentnpm"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/browserbridge"
	"github.com/leogr/yoloctl/internal/container"
)

func TestNpmAgentMaintenanceUsesExplicitConfigPaths(t *testing.T) {
	id := strings.Repeat("f", 64)
	for _, tc := range []struct {
		agent   string
		pkg     string
		retired string // from npm's own lib/retire-path.js
	}{
		{agent: "claude", pkg: "@anthropic-ai/claude-code", retired: "/opt/yoloctl/npm/lib/node_modules/@anthropic-ai/.claude-code-4SQjZdL4"},
		{agent: "codex", pkg: "@openai/codex", retired: "/opt/yoloctl/npm/lib/node_modules/@openai/.codex-UhlDG7Kr"},
		{agent: "opencode", pkg: "@opencode/cli", retired: "/opt/yoloctl/npm/lib/node_modules/@opencode/.cli-T64J5Zq5"},
		{agent: "pi", pkg: "@earendil-works/pi-coding-agent", retired: "/opt/yoloctl/npm/lib/node_modules/@earendil-works/.pi-coding-agent-YATjPnCc"},
	} {
		t.Run(tc.agent, func(t *testing.T) {
			profile, err := agentprofile.Lookup(tc.agent)
			if err != nil {
				t.Fatal(err)
			}
			c, calls := maintenanceTargetFixture(t, "[]")
			if tc.agent == "opencode" {
				cfg := &agentbox.Config{Space: "work", Name: "coder", Agent: tc.agent, Account: "main"}
				sessionImageFixtureFor(t, cfg, "local/recipe:new", nil)
				c = container.NewWithOutput(cfg.Space, nil, nil)
			}
			if err := installAgentLatest(t.Context(), c, id, "coder", profile); err != nil {
				t.Fatal(err)
			}
			// The agent's program is maintained as yoloctl-maint in /opt,
			// started in and writing temporary files to its private home.
			want := []string{
				"sudo", "nerdctl", "exec",
				"--user", "yoloctl-maint",
				"--workdir", "/var/lib/yoloctl-maint",
				"--env", wantAgentMaintenancePath,
				"--env", "HOME=/var/lib/yoloctl-maint",
				"--env", "TMPDIR=/var/lib/yoloctl-maint",
				id,
			}
			want = append(want, agentnpm.InstallCommand(tc.pkg)[:4]...) // the script, tested in internal/agentnpm
			want = append(want,
				"/opt/yoloctl/npm/lib/node_modules/"+tc.pkg, tc.retired, "/proc",
				"npm", "install", "-g",
				"--userconfig=/dev/null",
				"--globalconfig=/dev/yoloctl-maintenance.npmrc",
				"--prefix=/opt/yoloctl/npm",
				"--cache=/var/lib/yoloctl-maint/.npm",
				"--prefer-online",
				"--",
				tc.pkg+"@latest",
			)
			if got := calls(); len(got) != 1 || !slices.Equal(got[0], want) {
				t.Fatalf("npm install calls = %q, want one call %q", got, want)
			}
		})
	}
}

// A published name starting with "-" stays the package in the update argv.
func TestNpmAgentMaintenanceEndsOptionsBeforeThePackage(t *testing.T) {
	argv := npmInstallGlobalAtLatestArgs(strings.Repeat("f", 64), "-tool")
	if got := argv[len(argv)-2:]; !slices.Equal(got, []string{"--", "-tool@latest"}) {
		t.Fatalf("argv tail = %q", got)
	}
}

func TestAutoupdatePropagatesCallerCancellation(t *testing.T) {
	id := strings.Repeat("a", 64)
	profile := &agentprofile.Profile{NpmPackage: "@vendor/agent"}
	t.Run("canceled", func(t *testing.T) {
		c, _ := maintenanceTargetFixture(t, "[]")
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		var updated bool
		err := updateAgentInRun(ctx, c, id, profile, "1.2.4", &updated)
		if !errors.Is(err, context.Canceled) || updated {
			t.Errorf("canceled metadata read: error %v, updated %v, want context.Canceled", err, updated)
		}
	})
	t.Run("cancel-in-flight", func(t *testing.T) {
		c, _ := maintenanceTargetFixture(t, "[]")
		socket := filepath.Join(shortSocketDir(t), "read.sock")
		listener, err := net.Listen("unix", socket)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = listener.Close() })
		t.Setenv("YOLOCTL_TEST_MAINTENANCE_SOCKET", socket)
		script := `#!/usr/bin/env python3
import os, socket, sys
args = sys.argv[sys.argv.index('--')+1:]
if len(args) <= 8 or args[8] != 'cat':
    sys.exit(95)
with socket.socket(socket.AF_UNIX) as ready:
    ready.connect(os.environ['YOLOCTL_TEST_MAINTENANCE_SOCKET'])
    ready.recv(1)
`
		file := filepath.Join(os.Getenv("YOLOCTL_TEST_MAINTENANCE_DIR"), "limactl")
		if err := os.WriteFile(file, []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		readStarted := make(chan error, 1)
		go func() {
			conn, err := listener.Accept()
			readStarted <- err
			if err == nil {
				defer func() { _ = conn.Close() }()
				<-ctx.Done()
			}
		}()
		done := make(chan error, 1)
		var updated bool
		go func() {
			done <- updateAgentInRun(ctx, c, id, profile, "1.2.4", &updated)
		}()
		select {
		case err := <-readStarted:
			if err != nil {
				t.Fatal(err)
			}
		case err := <-done:
			t.Fatal("update returned before reading installed metadata", err)
		}
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) || updated {
			t.Errorf("interrupted metadata read: error %v, updated %v, want context.Canceled", err, updated)
		}
	})
	t.Run("unreadable-still-skips", func(t *testing.T) {
		c, calls := maintenanceTargetFixture(t, "[]")
		t.Setenv("YOLOCTL_TEST_MAINTENANCE_EXEC_EXIT", "7")
		var updated bool
		err := updateAgentInRun(t.Context(), c, id, profile, "1.2.4", &updated)
		got := calls()
		if err != nil || updated || len(got) != 1 || got[0][8] != "cat" {
			t.Errorf("unreadable metadata: calls %v, error %v, updated %v, want one metadata read and soft skip", got, err, updated)
		}
	})
}

// An observed old set keeps the installed agent with one warning that advises
// recreation. An unreported list fails instead (see the test below).
func TestNativeAutoUpdateWarnsOnceAndKeepsInstalledAgentWithoutHelper(t *testing.T) {
	id := strings.Repeat("f", 64)
	// Observed old sets only: no set at all, or another mount in its place.
	for _, mounts := range []string{
		`,"Mounts":[]`,
		`,"Mounts":[{"Source":"/srv/other","Destination":"` + browserbridge.Mount + `","RW":true}]`,
	} {
		c, calls := maintenanceTargetFixture(t, `[{"Id":"`+id+`","Name":"old-agy"`+mounts+`}]`)
		wire, logger := captureCLIRecords(t)
		updated := false
		if err := updateAgentInRun(t.Context(), c, "old-agy", &agentprofile.Profile{NativeRelease: "antigravity"}, "9.0.0", &updated); err != nil || updated {
			t.Fatalf("Mounts %q: autoupdate should continue with the installed agent: updated=%v, err=%v", mounts, updated, err)
		}
		if err := logger.Close(); err != nil {
			t.Fatal(err)
		}
		warnings := 0
		for _, record := range readCLIRecords(t, wire) {
			if strings.Contains(record.Message, "Auto-update skipped") {
				warnings++
				if !strings.Contains(record.Message, "box recreate old-agy") {
					t.Errorf("Mounts %q: no recreation advice in %q", mounts, record.Message)
				}
			}
		}
		if warnings != 1 {
			t.Fatalf("Mounts %q: got %d installer warnings", mounts, warnings)
		}
		for _, call := range calls() {
			if slices.Contains(call, "/opt/yoloctl/box-programs/native-release-install") {
				t.Fatalf("Mounts %q: old box attempted a native install: %v", mounts, call)
			}
		}
	}
}

// A set that could not be checked is not an old set: automatic update fails
// with the inspection diagnosis and its cause, and a caller's cancellation
// stays a cancellation. Nothing is installed.
func TestNativeAutoUpdatePropagatesUncheckedProgramSet(t *testing.T) {
	id := strings.Repeat("f", 64)
	for _, scenario := range []string{"mounts-missing", "mounts-null", "inspect-exit", "receipt", "canceled"} {
		t.Run(scenario, func(t *testing.T) {
			mounts := `,"Mounts":[]`
			switch scenario {
			case "mounts-missing":
				mounts = ""
			case "mounts-null":
				mounts = `,"Mounts":null`
			}
			c, calls := maintenanceTargetFixture(t, `[{"Id":"`+id+`","Name":"old-agy"`+mounts+`}]`)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			receipt := errors.New("box program set differs from its build receipt")
			old := inspectNativeInstaller
			t.Cleanup(func() { inspectNativeInstaller = old })
			switch scenario {
			case "inspect-exit":
				t.Setenv("YOLOCTL_TEST_MAINTENANCE_INSPECT_EXIT", "17")
			case "receipt":
				inspectNativeInstaller = func(*container.Details) (bool, error) { return false, receipt }
			case "canceled":
				inspectNativeInstaller = func(*container.Details) (bool, error) { cancel(); return false, ctx.Err() }
			}
			updated := false
			// By exact ID, so the version read passes and the installer check runs.
			err := updateAgentInRun(ctx, c, id, &agentprofile.Profile{NativeRelease: "antigravity"}, "9.0.0", &updated)
			if err == nil || updated {
				t.Fatalf("autoupdate continued: updated=%v, err=%v", updated, err)
			}
			switch scenario {
			case "canceled":
				if !errors.Is(err, context.Canceled) || strings.Contains(err.Error(), "box inspect") {
					t.Fatalf("cancellation: %v", err)
				}
			default:
				if !errors.Is(err, errNativeInstallerUnchecked) || errors.Is(err, errNativeInstallerAbsent) ||
					!strings.Contains(err.Error(), "yoloctl box inspect "+id) || strings.Contains(err.Error(), "recreate") {
					t.Fatalf("unchecked set: %v", err)
				}
				if scenario == "receipt" && !errors.Is(err, receipt) {
					t.Fatalf("lost the receipt cause: %v", err)
				}
			}
			for _, call := range calls() {
				if slices.Contains(call, "/opt/yoloctl/box-programs/native-release-install") {
					t.Fatalf("an unchecked set ran the installer: %v", call)
				}
			}
		})
	}
}
