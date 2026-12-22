//go:build linux && amd64

package main

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/firecracker"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/leogr/yoloctl/internal/vmapi"
)

// stoppedFirecrackerSpace saves a space with a stopped VM and its data disk. It
// returns the VM's folder, which holds a file of its system disk.
func stoppedFirecrackerSpace(t *testing.T, name, diskID string) string {
	t.Helper()
	boot := &spaceconfig.Bootstrap{SchemaVersion: 3, Name: name, DiskID: diskID, DiskUUID: "uuid-" + name, UID: 1000, GID: 1000, Bundle: "bundle", Generation: "generation",
		VM: spaceconfig.VMSettings{Backend: "firecracker", Image: "/images/one", CPUs: 2, Memory: "2GiB", Disk: "30GiB"}}
	if err := boot.Save(); err != nil {
		t.Fatal(err)
	}
	dir, err := vmhost.InstanceDir(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	config := firecracker.Config{Schema: 1, Name: name, UID: 1000, GID: 1000, Spec: vmapi.Spec{DiskID: diskID, CPUs: 2, Memory: "2GiB", Disk: "30GiB", Image: "/images/one"}}
	if err := firecracker.WriteConfig(dir, config); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "system.ext4"), []byte("files of "+name), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := vmhost.New().CreateAccountDisk(t.Context(), diskID); err != nil {
		t.Fatal(err)
	}
	return dir
}

// interruptLaunch leaves the record of a host that lost power while it launched
// the VM: the launch is pending and its helper is gone.
func interruptLaunch(t *testing.T, dir string) {
	t.Helper()
	record := `{"helper":{"pid":2147483647,"start":"1"},"vm":{"pid":0,"start":""},"dir":"/tmp/yfc-fixture","launch_pending":true}`
	if err := os.WriteFile(filepath.Join(dir, "runtime.json"), []byte(record), 0o600); err != nil {
		t.Fatal(err)
	}
}

const (
	workDisk  = "11111111111111111111111111111111"
	trialDisk = "22222222222222222222222222222222"
)

// Another space can refuse the deletion of this space's data disk. That must
// come before this space's VM is removed.
func TestSpaceDestroyChecksTheOtherSpacesFirst(t *testing.T) {
	destroy := func(t *testing.T) error {
		t.Helper()
		root := newClientRootCmd()
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetErr(&out)
		root.SetArgs([]string{"space", "destroy", "work", "--force"})
		return root.ExecuteContext(t.Context())
	}
	for _, tc := range []struct {
		name, reason   string
		damage, repair func(*testing.T, string)
	}{
		{"interrupted launch", "VM launch interrupted", interruptLaunch, func(t *testing.T, dir string) {
			if err := os.Remove(filepath.Join(dir, "runtime.json")); err != nil {
				t.Fatal(err)
			}
		}},
		{"names the same disk", "remove VM metadata", func(t *testing.T, dir string) { useDisk(t, dir, workDisk) },
			func(t *testing.T, dir string) { useDisk(t, dir, trialDisk) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			shortYoloctlHome(t)
			work := stoppedFirecrackerSpace(t, "work", workDisk)
			trial := stoppedFirecrackerSpace(t, "trial", trialDisk)
			tc.damage(t, trial)
			if err := destroy(t); err == nil || !strings.Contains(err.Error(), tc.reason) {
				t.Fatalf("destroy beside %s: %v", tc.name, err)
			}
			if raw, err := os.ReadFile(filepath.Join(work, "system.ext4")); err != nil || string(raw) != "files of work" {
				t.Errorf("the refused destroy removed the VM: %q, %v", raw, err)
			}
			if _, err := spaceconfig.LoadBootstrap("work"); err != nil {
				t.Errorf("the refused destroy removed the settings: %v", err)
			}
			if err := vmhost.New().RequireAccountDisk(t.Context(), "work", workDisk); err != nil {
				t.Errorf("the refused destroy removed the data disk: %v", err)
			}
			tc.repair(t, trial)
			if err := destroy(t); err != nil {
				t.Fatalf("destroy after the repair: %v", err)
			}
			if _, err := os.Lstat(work); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("the VM remained: %v", err)
			}
			if _, err := spaceconfig.LoadBootstrap("work"); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("the settings remained: %v", err)
			}
			if raw, err := os.ReadFile(filepath.Join(trial, "system.ext4")); err != nil || string(raw) != "files of trial" {
				t.Errorf("the other space changed: %q, %v", raw, err)
			}
			if err := vmhost.New().RequireAccountDisk(t.Context(), "trial", trialDisk); err != nil {
				t.Errorf("the other space's data disk: %v", err)
			}
		})
	}
}

func useDisk(t *testing.T, dir, id string) {
	t.Helper()
	c, err := firecracker.ReadConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	c.Spec.DiskID = id
	if err := firecracker.WriteConfig(dir, c); err != nil {
		t.Fatal(err)
	}
}
