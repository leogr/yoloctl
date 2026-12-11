package features

import (
	"os/exec"
	"testing"
)

func TestPiRuntimeAdapter(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node.js is required for the Pi runtime adapter fixture")
	}
	cmd := exec.CommandContext(t.Context(), node, "testdata/pi-observe.mjs")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Pi runtime adapter: %v\n%s", err, output)
	}
}
