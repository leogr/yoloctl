package features

import (
	"os/exec"
	"testing"
)

func TestOpenCodeDeliveryAdapter(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node.js is required for the OpenCode delivery adapter fixture")
	}
	cmd := exec.CommandContext(t.Context(), node, "testdata/opencode-delivery.mjs")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("OpenCode delivery adapter: %v\n%s", err, output)
	} else {
		t.Logf("%s", output)
	}
}
