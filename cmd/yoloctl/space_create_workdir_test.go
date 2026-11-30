package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/spaceconfig"
)

func TestHostSpaceCreateRejectsBlankWorkdir(t *testing.T) {
	for _, input := range []string{"", "   "} {
		t.Run("value="+input, func(t *testing.T) {
			home := fakeLima(t)
			// Make the empty-path fallback deterministic without touching a user project.
			t.Chdir(t.TempDir())
			t.Setenv("FAKE_LIMA_FAIL", "disk create")
			err := resourceCommand(t, "space", "create", "fresh", "--workdir", input, "--account", "personal", "--backend", "lima", "--disk", "30GiB", "--memory", "4GiB", "--cpus", "1")
			_, bootErr := spaceconfig.LoadBootstrap("fresh")
			calls, _ := os.ReadFile(filepath.Join(home, "calls"))
			if err == nil || !strings.Contains(err.Error(), "workdir") ||
				!errors.Is(bootErr, os.ErrNotExist) || strings.Contains(string(calls), "disk create") {
				t.Fatalf("workdir %q: error=%v bootstrap=%v Lima calls=%q", input, err, bootErr, calls)
			}
		})
	}
}

func TestHostSpaceCreateAcceptsExplicitCurrentWorkdir(t *testing.T) {
	fakeLima(t)
	workspace := t.TempDir()
	t.Chdir(workspace)
	workspace, err := filepath.EvalSymlinks(workspace)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_LIMA_FAIL", "disk create")
	err = resourceCommand(t, "space", "create", "fresh", "--workdir", ".", "--account", "personal", "--backend", "lima", "--disk", "30GiB", "--memory", "4GiB", "--cpus", "1")
	boot, bootErr := spaceconfig.LoadBootstrap("fresh")
	if err == nil || !strings.Contains(err.Error(), "allocate data disk") || bootErr != nil {
		t.Fatalf("explicit workdir did not reach disk allocation: %v, bootstrap: %v", err, bootErr)
	}
	if len(boot.Mounts) != 1 || boot.Mounts[0].Source != workspace {
		t.Fatalf("explicit current workdir did not retain its grant: %+v", boot.Mounts)
	}
}
