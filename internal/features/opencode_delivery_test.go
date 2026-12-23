package features

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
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
	server := filepath.Join(t.TempDir(), "server.js")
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

// The installed plugins are made from the sources by replacing text. A text
// that is no longer there would leave the old chat store in place silently.
func TestSelectedChatStoreReplacesEveryFixedOne(t *testing.T) {
	for name, plugin := range map[string]struct {
		source, selected []byte
		gone, installed  []string
	}{
		"OpenCode": {openCodeDeliveryServer, selectedOpenCodeDelivery(),
			[]string{"storeRoot", "clientState", " aircArgs", "...aircArgs"},
			[]string{`["--managed-state-dir"]`, `join(job.store, "space")`, `[...job.aircArgs, "subscribe"`, `[...job.aircArgs, "status"`}},
		"Pi": {piAIRCListener, selectedPiListener(),
			[]string{"stores", "(store, ", "access(process.env.YOLOCTL_CHAT_CONFIG)"},
			[]string{`["--managed-state-dir"]`, `join(active.store, "space")`, `stdout.trimEnd() === active.store`, `[...args, "subscribe"`, `[...args, "status"`}},
	} {
		for _, text := range plugin.gone {
			if !strings.Contains(string(plugin.source), text) {
				t.Errorf("%s: the source no longer has %q, so this test checks nothing", name, text)
			}
			if strings.Contains(string(plugin.selected), text) {
				t.Errorf("%s: the installed plugin still uses the fixed store: %q", name, text)
			}
		}
		for _, text := range plugin.installed {
			if !strings.Contains(string(plugin.selected), text) {
				t.Errorf("%s: the installed plugin does not use the selected store: missing %q", name, text)
			}
		}
	}
}
