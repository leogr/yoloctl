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

// A person who starts, resumes or forks a conversation inside Pi, or reloads
// Pi, must keep the listener that ran before.
func TestPiListenerRunsAgainAfterConversationSwitch(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node.js is required for the Pi runtime adapter fixture")
	}
	listener := filepath.Join(t.TempDir(), "listener.mjs")
	if err := os.WriteFile(listener, selectedPiListener(), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), node, "testdata/pi-switch.mjs", listener)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Pi listener after a switch: %v\n%s", err, output)
	}
}
