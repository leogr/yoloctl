package features

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/managedchat"
)

// docs/airc.md, "A manual AIRC server box": a box without a managed chat
// membership uses `airc --config FILE` for a server of its own. The image's
// launcher runs a call that starts with an option as it is there. A box with a
// membership never leaves its managed store.
func TestAIRCLauncherRunsManualClientsOnlyWithoutAMembership(t *testing.T) {
	root := t.TempDir()
	binary := filepath.Join(root, "airc-binary")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\necho \"ran $*\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	member := filepath.Join(root, "member")
	if err := os.Mkdir(member, 0o700); err != nil {
		t.Fatal(err)
	}
	launcher := filepath.Join(root, "airc")
	script := strings.ReplaceAll(selectedAIRCLauncherScript(binary), managedchat.MemberDataMount, member)
	if err := os.WriteFile(launcher, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	config, store := filepath.Join(member, "client.toml"), filepath.Join(member, managedchat.ClientStoreFile)
	options := [][]string{{"--version"}, {"--help"}, {"--config", ".airc/client.toml"}, {"--config", config, "connect", "space"}}
	named := [][]string{{"connect", "space"}, {"status", "space"}, {"--managed-state-dir"}}
	run := func(args []string) (string, error) {
		cmd := exec.Command(launcher, args...)
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "YOLOCTL_CHAT_CONFIG=" + config}
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	refused := func(state string, calls [][]string) {
		for _, args := range calls {
			if out, err := run(args); err == nil || strings.Contains(out, "ran ") || !strings.Contains(out, "no current managed chat configuration") {
				t.Errorf("%s: airc %s was not refused: %v, %q", state, strings.Join(args, " "), err, out)
			}
		}
	}

	for _, args := range options {
		if out, err := run(args); err != nil || out != "ran "+strings.Join(args, " ")+"\n" {
			t.Errorf("no membership: airc %s: %v, %q", strings.Join(args, " "), err, out)
		}
	}
	refused("no membership", named)

	if err := os.WriteFile(config, []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	refused("a membership without a store file", append(options, named...))
	if err := os.WriteFile(store, []byte("../../private\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	refused("a membership with an invalid store", append(options, named...))

	if err := os.WriteFile(store, []byte("root\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range options {
		if out, err := run(args); err != nil || out != "ran --state-dir "+ManagedAIRCStateDir+" "+strings.Join(args, " ")+"\n" {
			t.Errorf("a valid membership: airc %s left the managed store: %v, %q", strings.Join(args, " "), err, out)
		}
	}
}
