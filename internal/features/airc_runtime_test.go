package features

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/managedchat"
)

func TestManagedAIRCLauncherSelectsOnlyTheCurrentMembershipStore(t *testing.T) {
	dir := t.TempDir()
	config := filepath.Join(dir, "client.toml")
	selector := filepath.Join(dir, "store")
	route := filepath.Join(dir, "upload-route")
	legacyConfig := filepath.Join(dir, "legacy.toml")
	client := filepath.Join(dir, "client")
	if err := os.WriteFile(client, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	launcher := strings.NewReplacer(
		managedchat.MemberDataMount+"/client.toml", config,
		managedchat.MemberDataMount+"/"+managedchat.ClientStoreFile, selector,
		managedchat.MemberDataMount+"/"+managedchat.ClientUploadRoute, route,
		managedchat.IdentityMount+"/client.toml", legacyConfig,
	).Replace(selectedAIRCLauncherScript(client))
	path := filepath.Join(dir, "airc")
	if err := os.WriteFile(path, []byte(launcher), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("YOLOCTL_CHAT_CONFIG", config)
	run := func(args ...string) (string, error) {
		raw, err := exec.CommandContext(t.Context(), path, args...).CombinedOutput()
		return string(raw), err
	}
	if out, err := run("status", "space"); err == nil || out != "! This box has no current managed chat configuration. Enroll the box before connecting its space client. For a client of your own, add --state-dir DIR.\n" {
		t.Fatal("unenrolled managed invocation reached the personal store", out, err)
	}
	if out, err := run("--state-dir", dir, "status", "private"); err != nil || out != "--state-dir\n"+dir+"\nstatus\nprivate\n" {
		t.Fatal("independent explicit store was changed", out, err)
	}
	if err := os.WriteFile(config, []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, selection := range []string{"root", ".aaaaaaaaaaaaaaaaaaaaaa", ".bbbbbbbbbbbbbbbbbbbbbg"} {
		if err := os.WriteFile(selector, []byte(selection+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		want := ManagedAIRCStateDir
		if selection != "root" {
			want = filepath.Join(want, selection)
		}
		if out, err := run("--managed-state-dir"); err != nil || out != want+"\n" {
			t.Fatal("incorrect store selection", out, err)
		}
		if out, err := run("subscribe", "space", "--", "sink", "--state-dir"); err != nil ||
			out != "--state-dir\n"+want+"\nsubscribe\nspace\n--\nsink\n--state-dir\n" {
			t.Fatal("subscriber did not receive the selected store and unchanged sink arguments", out, err)
		}
	}
	// Emulate the pinned client's canonical-config guard. The same
	// executable sees both writer choices without a new launch.
	probe := `#!/bin/sh
	if [ "$*" = "--state-dir explicit artifact upload fixture --config $YOLOCTL_CHAT_CONFIG" ]; then
	    printf '%s\n' "$AIRC_UPLOAD_BACKEND" "$AIRC_UPLOAD_SPACE" "$AIRC_UPLOAD_SERVER_BOX" "$AGENT_KEY"
	else
	    printf '%s\n' independent
	fi
	`
	if err := os.WriteFile(client, []byte(probe), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AGENT_KEY", "fixture")
	// Only the VM service route selects a writer. A route that names a
	// server box, as an earlier room published it, selects none.
	for _, tc := range []struct{ file, env string }{
		{"dev.one\n\n", "vm-service\ndev.one\n\nfixture\n"},
		{"work\nchat\n", "\n\n\nfixture\n"},
		{"work\nchat.one\n", "\n\n\nfixture\n"},
	} {
		if err := os.WriteFile(route, []byte(tc.file), 0o600); err != nil {
			t.Fatal(err)
		}
		args := []string{"--state-dir", "explicit", "artifact", "upload", "fixture", "--config"}
		if out, err := run(append(args, config)...); err != nil || out != tc.env {
			t.Fatalf("managed upload route = %q, %v", out, err)
		}
		if out, err := run(append(args, legacyConfig)...); err != nil || out != "independent\n" {
			t.Fatalf("independent upload route = %q, %v", out, err)
		}
	}
	if err := os.WriteFile(selector, []byte("../../private\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := run("--managed-state-dir"); err == nil {
		t.Fatal("a path was accepted as a selector", out)
	}
	if err := os.WriteFile(legacyConfig, []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("YOLOCTL_CHAT_CONFIG", legacyConfig)
	if out, err := run("--managed-state-dir"); err == nil || !strings.Contains(out, "no current managed chat configuration") {
		t.Fatal("the replaced managed config selected a store", out, err)
	}
}
