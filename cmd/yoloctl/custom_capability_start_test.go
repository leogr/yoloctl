package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/capabilities"
	"github.com/leogr/yoloctl/internal/catalogsnapshot"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/spf13/cobra"
)

// writeRuleWithoutPrograms saves a custom network rule that names no program
// under root and returns the words that say what to change in it.
func writeRuleWithoutPrograms(t *testing.T, root string) string {
	t.Helper()
	path := filepath.Join(root, "capabilities", "my-rule.yaml")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("name: my-rule\ngrants:\n  network:\n    egress:\n      - hosts: [a.example.com]\n        ports: [443]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path + `: capability "my-rule": grants.network.egress[0] has no binaries; list the full paths of the programs that may connect, such as /usr/bin/curl`
}

// Every custom capability file is read at a start, so a file that can't be
// used stops the start of a box that doesn't select it. The refusal names the
// file and what to change in it.
func TestStartNamesACustomCapabilityFileItCannotUse(t *testing.T) {
	setupExistingStartFixture(t, "none")
	recordStartFixtureStops(t)
	swapBinarySeams(t, false, false, func(context.Context, *container.Client) error { return nil })
	home, err := layout.ConfigRoot()
	if err != nil {
		t.Fatal(err)
	}
	want := "load user capabilities: " + writeRuleWithoutPrograms(t, home)
	root := &cobra.Command{Use: "yoloctl", SilenceUsage: true, SilenceErrors: true}
	box := &cobra.Command{Use: "box"}
	box.AddCommand(newAgentboxStartCmd())
	root.AddCommand(box)
	out := runStartCommand(t, root, []string{"box", "start", "coder", "--space", "default", "--no-autoupdate", "--no-attach"})
	if out.err == nil || out.err.Error() != want {
		t.Fatalf("start: %v\nwant: %s\n%s", out.err, want, out.output)
	}
}

// Inside the VM a start reads a private copy of the custom files. Its refusal
// names the file on the host, which is the one the person can change.
func TestWorkerNamesACustomCapabilityFileOnTheHost(t *testing.T) {
	const child = "YOLOCTL_TEST_WORKER_CAPABILITY_FILE"
	if os.Getenv(child) == "" { // the native environment is set once per process
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestWorkerNamesACustomCapabilityFileOnTheHost$")
		cmd.Env = append(os.Environ(), child+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return
	}
	disk, host := t.TempDir(), t.TempDir()
	for _, kind := range []string{"agents", "features"} {
		if err := os.Mkdir(filepath.Join(host, kind), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	want := "load user capabilities: " + writeRuleWithoutPrograms(t, host)
	if err := spaceenv.Configure(spaceenv.Context{Schema: 1, Space: "work", DiskID: testDisk, DiskUUID: "fixture", DiskMount: disk,
		ConfigDir: filepath.Join(disk, "config"), CatalogDir: spaceenv.CatalogRoot, HostConfigRoot: host,
		UID: 1000, GID: 1000, Bundle: "fixture", Generation: "fixture"}); err != nil {
		t.Fatal(err)
	}
	snapshot, _, cleanup, err := controller.CatalogSnapshot(host, disk)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cleanup)
	catalogsnapshot.Use(snapshot)
	cfg := &agentbox.Config{Name: "coder", Space: "work", Agent: "none", Account: "none", Capabilities: []string{capabilities.WorkdirWriteCapability}}
	if _, err := agentbox.EffectiveCapabilities(cfg); err == nil || err.Error() != want {
		t.Fatalf("got:  %v\nwant: %s", err, want)
	}
}
