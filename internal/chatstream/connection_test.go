package chatstream

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/pelletier/go-toml/v2"
)

// serviceStream is the VM service's human stream launch on a fixture (the
// guest's chatClientArgv): a private copy of the published configuration
// with the nickname replaced and, only for takeOver, the same-account regain
// enabled, then AIRC's JSONL v2 stream, with the typed SYSTEM opt-in only
// when asked. The copy sits beside the published file so its relative paths
// keep their meaning.
func serviceStream(t *testing.T, airc, published, nick string, takeOver, system bool) []string {
	t.Helper()
	raw, err := os.ReadFile(published)
	if err != nil {
		t.Fatal(err)
	}
	var config map[string]any
	if err := toml.Unmarshal(raw, &config); err != nil {
		t.Fatal(err)
	}
	config["nick"] = nick
	delete(config, "regain")
	if takeOver {
		config["regain"] = true
	}
	raw, err = toml.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	private, err := os.CreateTemp(filepath.Dir(published), "stream-*.toml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := private.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := private.Close(); err != nil {
		t.Fatal(err)
	}
	argv := []string{airc, "--config", private.Name(), "--jsonl", "2"}
	if system {
		argv = append(argv, "--system-messages")
	}
	return argv
}
