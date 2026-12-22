//go:build linux && amd64

package firecracker

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/vmapi"
)

func createFixture(t *testing.T) (vmapi.Spec, string) {
	t.Helper()
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	image := fixtureImage(t, t.TempDir())
	boot := spaceconfig.Bootstrap{
		SchemaVersion: spaceconfig.BootstrapVersion, Name: "dev", DiskID: diskID, DiskUUID: "retained",
		UID: 1000, GID: 1000, Generation: "generation",
		VM: spaceconfig.VMSettings{Backend: "firecracker", Image: image, CPUs: 1, Memory: "1GiB", Disk: "20GiB"},
	}
	if err := boot.Save(); err != nil {
		t.Fatal(err)
	}
	d := Driver{}
	data, err := d.AccountDiskDir(diskID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(data, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(data, dataDiskFile)
	const marker = "accounts and declarations"
	if err := os.WriteFile(path, []byte(marker), 0600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if got, err := os.ReadFile(path); err != nil || string(got) != marker {
			t.Errorf("data disk changed: %v", err)
		}
	})
	dir, err := d.InstanceDir(boot.Name)
	if err != nil {
		t.Fatal(err)
	}
	return vmapi.Spec{DiskID: diskID, CPUs: 1, Memory: "1GiB", Disk: "256MiB", Image: image}, dir
}

func TestInterruptedCreateLeavesNoVMToStart(t *testing.T) {
	for _, step := range []string{"format", "host key"} {
		t.Run(step, func(t *testing.T) {
			spec, dir := createFixture(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			// A zero last-report time runs this hook on the first format write.
			old := prepReport
			t.Cleanup(func() { prepReport = old })
			hostKey := filepath.Join(dir, "host_ed25519")
			prepReport = func(string, ...any) {
				prepReport = old
				if step == "format" {
					cancel()
					return
				}
				// Fail the host key rename after authorized_keys has been written.
				if err := os.Mkdir(hostKey, 0700); err != nil {
					t.Fatal(err)
				}
			}
			err := (Driver{}).Create(withPrepProgress(ctx, &prepProgress{}), "dev", spec)
			want := context.Canceled.Error()
			if step == "host key" {
				want = hostKey
			}
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("wanted failure at %s, got %v", step, err)
			}
			if _, statErr := os.Lstat(dir); !errors.Is(statErr, os.ErrNotExist) {
				t.Errorf("expected no instance after %v, got Lstat error %v", err, statErr)
			}
		})
	}
}

func TestCreatePreservesExistingVMWithMissingKey(t *testing.T) {
	spec, dir := createFixture(t)
	d := Driver{}
	if err := d.Create(t.Context(), "dev", spec); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "authorized_keys")); err != nil {
		t.Fatal(err)
	}
	disk := filepath.Join(dir, "system.ext4")
	before := inode(t, disk)
	if err := d.Create(t.Context(), "dev", spec); !errors.Is(err, os.ErrExist) {
		t.Fatalf("create over existing VM: %v", err)
	}
	if inode(t, disk) != before {
		t.Fatal("existing system disk replaced")
	}
	if _, found, err := d.Lookup(t.Context(), "dev"); err != nil || !found {
		t.Fatalf("existing VM lost: found=%t err=%v", found, err)
	}
}
