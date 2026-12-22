package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	vmhost "github.com/leogr/yoloctl/internal/vm"
)

// Model the temporary boot in the real export orchestration. The retained VM
// boot and companion installation are substituted; the fake Lima adapter
// records and performs the stop. No real VM or native disk is involved.
func TestSpaceExportRestoresOriginalVMStateAfterStartupFailure(t *testing.T) {
	for _, tc := range []struct {
		name, status    string
		cancelAfterBoot bool
	}{
		{name: "stopped-then-canceled-during-install", status: "Stopped", cancelAfterBoot: true},
		{name: "stopped-start-refused", status: "Stopped"},
		{name: "running-start-refused", status: "Running"},
		{name: "broken-start-refused", status: "Broken"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fakeLima(t)
			project, _, err := canonicalizeMountArg(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			cfg, err := spaceconfig.New("backup", project, "personal")
			if err != nil {
				t.Fatal(err)
			}
			cfg.AccountDiskUUID = "fake-filesystem-uuid"
			boot, _, err := spaceconfig.Split(cfg, os.Getuid(), os.Getgid(), "fixture")
			if err != nil {
				t.Fatal(err)
			}
			boot.VM.Backend, boot.VM.Image = "lima", ""
			boot.VM.CPUs, boot.VM.Memory, boot.VM.Disk = 2, "2GiB", "30GiB"
			boot.Bundle, err = controller.ExecutableIdentity()
			if err != nil {
				t.Fatal(err)
			}
			if !tc.cancelAfterBoot {
				// The selected build mismatch refuses startup before any boot
				// or deployment. An already-running VM must not get a resume.
				boot.Bundle = "different-selected-build"
			}
			if err := boot.Save(); err != nil {
				t.Fatal(err)
			}
			template := string(vmhost.TemplateWithAccountDisk(nil, boot.DiskID, false))
			limaStackFixture(t, boot.Name, template, template)
			dir, err := vmhost.InstanceDir(boot.Name)
			if err != nil {
				t.Fatal(err)
			}
			status := filepath.Join(dir, "status")
			if err := os.WriteFile(status, []byte(tc.status), 0600); err != nil {
				t.Fatal(err)
			}
			oldVM, oldInstall := newDeploymentVM, installControllerBinary
			t.Cleanup(func() { newDeploymentVM, installControllerBinary = oldVM, oldInstall })
			var events []string
			newDeploymentVM = func() controllerDeploymentVM {
				return retainedUpgradeVM{t: t, boot: boot, record: func(event string) { events = append(events, event) }, start: func() error {
					if !tc.cancelAfterBoot {
						t.Fatal("refused start booted a VM")
					}
					return os.WriteFile(status, []byte("Running"), 0600)
				}}
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			installControllerBinary = func(context.Context, string) error {
				current, err := os.ReadFile(status)
				if !tc.cancelAfterBoot || err != nil || string(current) != "Running" {
					t.Fatalf("did not reach started VM: %q, %v", current, err)
				}
				cancel()
				return ctx.Err()
			}
			path := filepath.Join(t.TempDir(), "backup.tar.gz")
			cmd := newSpaceExportCmd()
			cmd.SetContext(ctx)
			cmd.SetErr(io.Discard)
			cmd.SetOut(io.Discard)
			err = exportSpace(cmd, []string{boot.Name, path})
			if tc.cancelAfterBoot {
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("did not reach injected post-boot cancellation: %v, events=%v", err, events)
				}
			} else if err == nil || !strings.Contains(err.Error(), "selects a different controller build") {
				t.Fatalf("expected mismatch refusal, got %v", err)
			}
			if strings.Contains(err.Error(), "restore VM state after export") {
				t.Fatalf("startup failure unexpectedly caused a recovery error: %v", err)
			}
			if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("published archive from failed start: %v", err)
			}
			current, err := os.ReadFile(status)
			if err != nil || string(current) != tc.status {
				t.Fatalf("export left VM %q, want %q: %v", current, tc.status, err)
			}
		})
	}
}
