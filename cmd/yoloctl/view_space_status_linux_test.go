//go:build linux && amd64

package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/leogr/yoloctl/internal/firecracker"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/vmapi"
)

func TestStoppedSpaceViewsUseSelectedFirecrackerInventory(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	boot := saveSpaceLookupFixture(t, "work")
	boot.VM.Backend = "firecracker"
	boot.VM.Image = filepath.Join(t.TempDir(), "image")
	if err := boot.Save(); err != nil {
		t.Fatal(err)
	}
	dir, err := layout.FirecrackerInstanceDir(boot.Name)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	vm := firecracker.Config{Schema: 1, Name: boot.Name, UID: 1000, GID: 1000,
		Spec: vmapi.Spec{DiskID: boot.DiskID, CPUs: 2, Memory: "2GiB", Disk: "10GiB"}}
	if err := firecracker.WriteConfig(dir, vm); err != nil {
		t.Fatal(err)
	}
	_, _, err = currentFollowGrants(t.Context(), boot.Name)
	var stopped vmapi.SpaceStoppedError
	if !errors.As(err, &stopped) || string(stopped) != boot.Name {
		t.Fatalf("follow did not use the stopped Firecracker instance: %v", err)
	}
	target := controllerTarget{Space: boot.Name, DiskID: boot.DiskID}
	if got := observeStoppedSpace(t.Context(), target); got != stopped {
		t.Fatalf("read recovery reported %v, want %v", got, stopped)
	}
}
