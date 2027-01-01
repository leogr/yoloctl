//go:build libkrun && ((linux && (amd64 || arm64)) || (darwin && arm64))

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/leogr/yoloctl/internal/vmapi"
)

func TestSpaceSetSharedFileMemory(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	boot, applied := resourceSpaceFixture(t)
	root, err := layout.VMImagesDir("libkrun")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile("../../internal/libkrun/testdata/image.json")
	if err != nil {
		t.Fatal(err)
	}
	var image vmapi.LibkrunImage
	if err := json.Unmarshal(raw, &image); err != nil {
		t.Fatal(err)
	}
	record := func(schema int) {
		t.Helper()
		image.Schema, image.HostOS, image.HostArch, image.GuestArch = schema, runtime.GOOS, runtime.GOARCH, runtime.GOARCH
		boot.VM.Backend, boot.VM.Image = "libkrun", filepath.Join(root, image.ID())
		if err := boot.Save(); err != nil {
			t.Fatal(err)
		}
		dir, err := vmhost.InstanceDir(boot.Name)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		spec := vmapi.Spec{DiskID: boot.DiskID, Image: boot.VM.Image, CPUs: boot.VM.CPUs, Memory: boot.VM.Memory, Disk: boot.VM.Disk}
		data, err := json.Marshal(map[string]any{"schema": 1, "name": boot.Name, "spec": spec, "uid": boot.UID, "gid": boot.GID, "image": image})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "vm.json"), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	record(vmapi.LibkrunImageVersion)
	wire, _ := captureCLIRecords(t)
	for _, value := range []string{"refuse", "allow"} {
		for range 2 { // Only the first call changes the choice.
			if err := resourceCommand(t, "space", "set", "dev", "--shared-file-memory", value); err != nil {
				t.Fatal(err)
			}
		}
		if err := resourceCommand(t, "space", "set", "dev", "--memory", "8GiB"); err != nil {
			t.Fatal(err)
		}
		saved, err := readSpaceResourceSnapshot("dev")
		if err != nil || !bytes.Contains(saved.data, []byte("shared_file_memory: "+value)) {
			t.Fatalf("lost %s after setting memory: %v", value, err)
		}
		var messages []string
		for _, r := range readCLIRecords(t, wire) {
			if strings.Contains(r.Message, "--shared-file-memory") {
				messages = append(messages, r.Message)
			}
		}
		if len(messages) != 1 || messages[0] != "space dev: --shared-file-memory "+value+" saved for the next start" {
			t.Errorf("changed choice, repeated choice and unrelated edit: %q", messages)
		}
	}

	apply := applyVMResources
	failure := errors.New("apply failed")
	applyVMResources = func(context.Context, string, vmapi.Resources) error { return failure }
	err = resourceCommand(t, "space", "set", "dev", "--shared-file-memory", "refuse")
	applyVMResources = apply
	if !errors.Is(err, failure) || !strings.Contains(err.Error(), "--shared-file-memory refuse saved for the next start") {
		t.Errorf("adapter failure after save: %v", err)
	}
	err = resourceCommand(t, "space", "set", "dev", "--shared-file-memory", "allow", "--data-disk", "5GiB")
	if !IsUserError(err) || !strings.Contains(err.Error(), "--shared-file-memory allow saved for the next start") || !strings.Contains(err.Error(), "the data disk only grows") {
		t.Errorf("disk failure after save: %v", err)
	}
	if saved, err := spaceconfig.LoadBootstrap("dev"); err != nil || saved.VM.SharedFileMemory != "allow" {
		t.Fatalf("expected allow after disk failure: %v", err)
	}

	reject := func(value, reason string) {
		t.Helper()
		before, err := readSpaceResourceSnapshot("dev")
		if err != nil {
			t.Fatal(err)
		}
		n := len(*applied)
		err = resourceCommand(t, "space", "set", "dev", "--cpus", "6", "--shared-file-memory="+value)
		if err == nil || !strings.Contains(err.Error(), reason) {
			t.Fatalf("expected %q for %q, got %v", reason, value, err)
		}
		after, err := readSpaceResourceSnapshot("dev")
		if err != nil || !bytes.Equal(before.data, after.data) || len(*applied) != n {
			t.Fatalf("refusal changed settings: %v", err)
		}
	}
	reject("", "allow or refuse")
	reject("ALLOW", "allow or refuse")
	// A pending import permits a CPU-only edit. The flag must prevent it.
	boot.Import = &spaceconfig.ImportState{SHA256: strings.Repeat("a", 64), Size: 1}
	if err := boot.Save(); err != nil {
		t.Fatal(err)
	}
	reject("refuse", "finish pending")
	boot.Import = nil
	record(1)
	reject("refuse", "original build")
	lookupResourceSpace = func(context.Context, string) (vmapi.Instance, bool, error) {
		return vmapi.Instance{Status: "Running"}, true, nil
	}
	reject("refuse", "space stop dev")
	for _, backend := range []string{"lima", "firecracker"} {
		boot.VM.Backend, boot.VM.Image = backend, ""
		if backend == "firecracker" {
			boot.VM.Image = "/images/prepared"
		}
		if err := boot.Save(); err != nil {
			t.Fatal(err)
		}
		reject("allow", "To change other settings, omit this flag.")
		reject("refuse", "To change other settings, omit this flag.")
	}
}
