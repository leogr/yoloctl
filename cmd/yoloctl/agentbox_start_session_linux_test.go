package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/container"
)

// The start fixture's launcher answer is the real Linux launcher's reading
// of the fixture container, before and after its start.
func TestStartFixtureLauncherMatchesLinuxLauncher(t *testing.T) {
	dir := setupAgentStartFixture(t)
	client := container.New("default")
	for _, started := range []bool{false, true} {
		if started {
			if err := os.WriteFile(filepath.Join(dir, "started"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		details, err := client.Inspect(t.Context(), "coder")
		if err != nil {
			t.Fatal(err)
		}
		support, err := agentbox.BoxLauncher(t.Context(), client, "coder", details)
		if err != nil || support != startFixtureLauncher {
			t.Fatalf("started=%t: Linux launcher reads %+v, %v; fixture answers %+v", started, support, err, startFixtureLauncher)
		}
	}
}
