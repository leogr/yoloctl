package features

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestPiRuntimeAdapter(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node.js is required for the Pi runtime adapter fixture")
	}
	listener := filepath.Join(t.TempDir(), "listener.mjs")
	if err := os.WriteFile(listener, selectedPiListener(), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), node, "testdata/pi-observe.mjs", listener)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Pi runtime adapter: %v\n%s", err, output)
	}
}
