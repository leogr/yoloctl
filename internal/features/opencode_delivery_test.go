package features

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func TestOpenCodeDeliveryAdapter(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node.js is required for the OpenCode delivery adapter fixture")
	}
	// The plugin saves the listening choice under util-linux's flock command,
	// which a yoloctl box has. A Linux host must have it too, so the lock
	// contention checks cannot pass without the real lock.
	if _, err := exec.LookPath("flock"); err != nil {
		if runtime.GOOS == "linux" {
			t.Fatal("the OpenCode delivery adapter fixture requires util-linux's flock command on PATH")
		}
		t.Skip("the OpenCode delivery adapter fixture requires util-linux's flock command, which this host lacks")
	}
	server := filepath.Join(t.TempDir(), "server.mjs")
	if err := os.WriteFile(server, selectedOpenCodeDelivery(), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), node, "testdata/opencode-delivery.mjs", server)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("OpenCode delivery adapter: %v\n%s", err, output)
	} else {
		t.Logf("%s", output)
	}
}
