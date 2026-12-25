package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/spf13/cobra"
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

// A VM takes only folders, so neither command goes on with a file, also not
// through a symlink.
func TestSpaceSharesOnlyFolders(t *testing.T) {
	folder, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	project, file, link := filepath.Join(folder, "project"), filepath.Join(folder, "settings"), filepath.Join(folder, "link")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}
	refusal := file + " is a file, and a space shares only folders. Put it in a folder of its own and share that folder."
	t.Run("space create", func(t *testing.T) {
		home := fakeLima(t)
		t.Setenv("FAKE_LIMA_FAIL", "disk create")
		for _, typed := range []string{file, link} {
			err := resourceCommand(t, "space", "create", "fresh", "--workdir", typed, "--account", "personal", "--backend", "lima", "--disk", "30GiB", "--memory", "4GiB", "--cpus", "1")
			_, bootErr := spaceconfig.LoadBootstrap("fresh")
			calls, _ := os.ReadFile(filepath.Join(home, "calls"))
			if err == nil || err.Error() != refusal || !errors.Is(bootErr, os.ErrNotExist) || len(calls) != 0 {
				t.Errorf("workdir %s: error=%v bootstrap=%v Lima calls=%q", typed, err, bootErr, calls)
			}
		}
	})
	t.Run("space mount add", func(t *testing.T) {
		seedRefSpaces(t, refSpace{name: "work"})
		stubOperatorClient(t, nil)
		boot, err := spaceconfig.LoadBootstrap("work")
		if err != nil {
			t.Fatal(err)
		}
		boot.VM.Backend, boot.VM.Image = "lima", ""
		boot.Mounts = []spaceconfig.Mount{{Source: project, Writable: true}}
		if err := boot.Save(); err != nil {
			t.Fatal(err)
		}
		callControllerView = func(ctx context.Context, boot *spaceconfig.Bootstrap, req controller.Request, streams controller.ClientIO) error {
			if req.Method == "space.validate-grants" {
				return callHostController(ctx, boot, req, streams)
			}
			return json.NewEncoder(streams.Out).Encode(spaceconfig.Config{Name: boot.Name, DefaultWorkdir: project, DefaultAccount: "personal", AccountDiskID: boot.DiskID})
		}
		// Without limactl, an accepted folder stops where the VM is first asked.
		t.Setenv("PATH", t.TempDir())
		add := func(path string) error {
			cmd := &cobra.Command{}
			cmd.SetContext(t.Context())
			return controllerMountChange("add")(cmd, []string{"work", path})
		}
		for _, typed := range []string{file, link} {
			if err := add(typed); err == nil || err.Error() != refusal {
				t.Errorf("%s: %v", typed, err)
			}
		}
		for _, accepted := range []string{folder, filepath.Join(folder, "later")} {
			var unsent *controller.BeforeRequestError
			if err := add(accepted); !errors.As(err, &unsent) {
				t.Errorf("%s: %v", accepted, err)
			}
		}
	})
}
