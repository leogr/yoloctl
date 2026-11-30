package main

import (
	"os"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/layout"
	vmhost "github.com/leogr/yoloctl/internal/vm"
)

func TestSpaceStopIgnoresUnrelatedPartialFirecrackerVM(t *testing.T) {
	driver, err := vmhost.Driver("firecracker")
	if err != nil {
		t.Skip(err)
	}
	shortYoloctlHome(t)
	boot := imageUpdateFixture(t)
	// Simulate interruption immediately after mkdir and before config save.
	partial, err := layout.FirecrackerInstanceDir("other")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(partial, 0700); err != nil {
		t.Fatal(err)
	}
	// This declared target has no VM, so stop has nothing to do.
	if err := resourceCommand(t, "space", "stop", boot.Name); err != nil {
		t.Fatalf("stop of a different, absent VM failed: %v", err)
	}
	if _, _, err := vmhost.New().LookupBackend(t.Context(), "other", "firecracker"); err == nil || !strings.Contains(err.Error(), "vm.json") {
		t.Fatalf("targeted lookup accepted a partial VM: %v", err)
	}
	if _, err := driver.List(t.Context()); err == nil || !strings.Contains(err.Error(), "vm.json") {
		t.Fatalf("whole-adapter list accepted a partial VM: %v", err)
	}
}
