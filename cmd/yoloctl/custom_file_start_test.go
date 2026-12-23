package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/capabilities"
	"github.com/leogr/yoloctl/internal/catalogsnapshot"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/spf13/cobra"
)

// A custom network rule that names no program, and the words that say so.
const (
	ruleWithoutPrograms       = "name: my-rule\ngrants:\n  network:\n    egress:\n      - hosts: [a.example.com]\n        ports: [443]\n"
	ruleWithoutProgramsReason = `capability "my-rule": grants.network.egress[0] has no binaries; list the full paths of the programs that may connect, such as /usr/bin/curl`
)

// Every custom capability file is read at a start, so a file that can't be
// used stops the start of a box that doesn't select it. The refusal names the
// file and what to change in it.
func TestStartNamesACustomCapabilityFileItCannotUse(t *testing.T) {
	setupExistingStartFixture(t, "none")
	recordStartFixtureStops(t)
	swapBinarySeams(t, false, false, func(context.Context, *container.Client) error { return nil })
	dir, err := layout.CapabilitiesDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "my-rule.yaml")
	if err := os.WriteFile(path, []byte(ruleWithoutPrograms), 0o600); err != nil {
		t.Fatal(err)
	}
	want := "load user capabilities: " + path + ": " + ruleWithoutProgramsReason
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
func TestWorkerNamesACustomFileOnTheHost(t *testing.T) {
	const child = "YOLOCTL_TEST_WORKER_CUSTOM_FILE"
	if os.Getenv(child) == "" { // the native environment is set once per process
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestWorkerNamesACustomFileOnTheHost$")
		cmd.Env = append(os.Environ(), child+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return
	}
	disk, host := t.TempDir(), t.TempDir()
	if err := spaceenv.Configure(spaceenv.Context{Schema: 1, Space: "work", DiskID: testDisk, DiskUUID: "fixture", DiskMount: disk,
		ConfigDir: filepath.Join(disk, "config"), CatalogDir: spaceenv.CatalogRoot, HostConfigRoot: host,
		UID: 1000, GID: 1000, Bundle: "fixture", Generation: "fixture"}); err != nil {
		t.Fatal(err)
	}
	grants := func(cfg *agentbox.Config) error { _, err := agentbox.EffectiveCapabilities(cfg); return err }
	agent := func(cfg *agentbox.Config) error { _, err := agentprofile.LookupForBox(cfg.Agent); return err }
	for _, tc := range []struct {
		name, file, body string
		box              agentbox.Config
		read             func(*agentbox.Config) error
		before, after    string // the message around the file
	}{
		{"capability", "capabilities/my-rule.yaml", ruleWithoutPrograms, agentbox.Config{Agent: "none", Capabilities: []string{capabilities.WorkdirWriteCapability}}, grants,
			"load user capabilities: ", ": " + ruleWithoutProgramsReason},
		{"feature", "features/my-tool.yaml", "description: no name\n", agentbox.Config{Agent: "none", Features: []string{"yolo.chat.skill"}}, grants,
			"load user features: ", ": `name` is required"},
		{"feature with an unknown field", "features/my-tool.yaml", "name: my-tool\nnonsense: 1\n", agentbox.Config{Agent: "none", Features: []string{"yolo.chat.skill"}}, grants,
			"load user features: parse ", ": yaml: unmarshal errors:"},
		{"agent", "agents/my-agent.yaml", "name: other\n", agentbox.Config{Agent: "my-agent"}, agent,
			"", `: profile name "other" must equal filename "my-agent"`},
		{"agent with an unknown field", "agents/my-agent.yaml", "name: my-agent\nnonsense: 1\n", agentbox.Config{Agent: "my-agent"}, agent,
			"parse ", ": yaml: unmarshal errors:"},
		{"agent without its file", "agents/my-agent.yaml", "", agentbox.Config{Agent: "my-agent"}, agent,
			"open ", ": no such file or directory"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, kind := range []string{"agents", "features", "capabilities"} {
				if err := os.MkdirAll(filepath.Join(host, kind), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			path := filepath.Join(host, filepath.FromSlash(tc.file))
			if tc.body != "" {
				if err := os.WriteFile(path, []byte(tc.body), 0o600); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Remove(path) })
			}
			snapshot, _, cleanup, err := controller.CatalogSnapshot(host, disk)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(cleanup)
			catalogsnapshot.Use(snapshot)
			want := tc.before + path + tc.after
			if err := tc.read(&tc.box); err == nil || !strings.HasPrefix(err.Error(), want) {
				t.Fatalf("got:  %v\nwant: %s", err, want)
			}
		})
	}
}
