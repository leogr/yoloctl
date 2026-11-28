package session

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestBrowserHelperRejectsInvalidCallbackPort(t *testing.T) {
	directory := browserTestDirectory(t)
	b := startTestBrowserBridge(t, directory)
	for _, args := range [][]string{
		{"--callback-port", "0", "https://example.test/"},
		{"--callback-port", "65536", "https://example.test/"},
		{"--callback-port", "x", "https://example.test/"},
		{"--callback-port", "", "https://example.test/"},
	} {
		out, err := exec.CommandContext(t.Context(), filepath.Join(directory, "open-url"), args...).CombinedOutput()
		if err == nil || !strings.Contains(string(out), "--callback-port needs a port") {
			t.Fatalf("%q: %v %s", args, err, out)
		}
	}
	b.stop(t, false)
}
