//go:build libkrun

package vm

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/vmapi"
)

func TestTrialRegistrationAndSavedImage(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	mac := runtime.GOOS == "darwin" && runtime.GOARCH == "arm64"
	linked := mac || (runtime.GOOS == "linux" && (runtime.GOARCH == "amd64" || runtime.GOARCH == "arm64"))
	if mac {
		// Selection checks the socket parent before inspecting the media.
		tmp, err := os.MkdirTemp("/tmp", "ykr-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(tmp) })
		t.Setenv("TMPDIR", tmp)
	}
	if !vmapi.KnownBackend("libkrun") || slices.Contains(BackendNames(), "libkrun") != linked {
		t.Fatalf("trial drivers %v", BackendNames())
	}
	root, err := layout.VMImagesDir("libkrun")
	if err != nil {
		t.Fatal(err)
	}
	b := &spaceconfig.Bootstrap{SchemaVersion: 3, Name: "lab", DiskID: strings.Repeat("1", 32), DiskUUID: "disk",
		Bundle: "original", Generation: "gen", UID: 1000, GID: 1000,
		VM: spaceconfig.VMSettings{Backend: "libkrun", CPUs: 2, Memory: "1GiB", Disk: "30GiB", Image: filepath.Join(root, strings.Repeat("a", 64))}}
	if err := b.Save(); err != nil {
		t.Fatal(err)
	}
	d, err := ForSpace(b.Name)
	if linked != (err == nil) || linked && d.Kind() != "libkrun" {
		t.Fatalf("driver %v: %v", d, err)
	}
	if ok, err := ServicesUseVMInit(b.Name); !ok || err != nil || b.Context("/host").ServiceManager != "microvm" {
		t.Fatalf("VM init %v, %v", ok, err)
	}
	if systemd, err := WorkloadSystemd(b.Name); systemd || (err == nil) != linked {
		t.Fatalf("systemd %v, %v", systemd, err)
	}
	if _, err := ResolveImage(t.Context(), "libkrun", ""); err == nil || linked && !strings.Contains(err.Error(), "--vm-image DIR") {
		t.Fatalf("missing source: %v", err)
	}
	if err := CheckImageUpdate(b); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(RecreateArgs("lab", "libkrun"), "--update-vm-image") || !slices.Contains(RecreateArgs("lab", "firecracker"), "--update-vm-image") {
		t.Fatal("wrong automatic image choice")
	}
	if _, ok := DataDiskGrower("libkrun"); ok != linked {
		t.Fatal("wrong disk owner")
	}
	if err := (OpenShellProbe{}).BeforeStart(t.Context(), b); err != nil {
		t.Fatal(err)
	}
	if _, err := InspectImageUpdate(b, "", false, b.Bundle); err == nil {
		t.Fatal("selected a default")
	}
	if err := CheckRetainedImage(t.Context(), b, "other"); err == nil || !strings.Contains(err.Error(), "controller build differs") {
		t.Fatalf("verified media before checking the build: %v", err)
	}
	if UpdateControllerOnReplacement(b) || HasChatUpgradeTarget("libkrun") {
		t.Fatal("retained image selected a new build")
	}
	if linked {
		if limit, err := FolderLimit(b.VM.Backend); err != nil || limit == 0 {
			t.Fatalf("registered trial folder limit %d: %v", limit, err)
		}
		if err := CheckSharedFileMemory(b); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("missing VM record: %v", err)
		}
		err := CheckRetainedImage(t.Context(), b, b.Bundle)
		if !errors.Is(err, os.ErrNotExist) || !strings.Contains(err.Error(), b.VM.Image) || !strings.Contains(err.Error(), "Restore this directory") {
			t.Errorf("missing retained image: %v", err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if err := CheckRetainedImage(ctx, b, b.Bundle); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled image check: %v", err)
		}
	}
	s := ImageSources{} // any default, template or provisioner access panics
	if replace, problem := s.InstallPrerequisite(b); replace || problem != "" {
		t.Fatal(replace, problem)
	}
	if note, problem := s.InstallDifference(b); note != "" || problem != "" {
		t.Fatal(note, problem)
	}
	if reason, _, current := s.UpgradeDifference(b); reason != "" || current {
		t.Fatal(reason, current)
	}
	if err := CheckCommandImage(t.Context(), b, func(context.Context, string) (Instance, bool, error) {
		return Instance{Status: "Stopped"}, true, nil
	}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("image store created: %v", err)
	}
	u := &spaceconfig.VMImageUpdate{Previous: b.VM.Image, Target: filepath.Join(root, strings.Repeat("b", 64)), Bundle: "new", Phase: "prepared"}
	b.ImageUpdate = u
	for _, phase := range []string{"prepared", "selected"} {
		u.Phase = phase
		if phase == "selected" {
			b.VM.Image = u.Target
		}
		if err := b.Save(); err != nil {
			t.Fatal(err)
		}
		if _, err := InspectImageUpdate(b, "", false, "other"); err == nil {
			t.Fatal("different build accepted")
		}
		if _, err := InspectImageUpdate(b, u.Target, false, u.Bundle); err == nil {
			t.Fatal("explicit override of pending target")
		}
		for _, rollback := range []bool{false, true} {
			change, err := InspectImageUpdate(b, "", rollback, u.Bundle)
			if err != nil {
				t.Fatal(err)
			}
			want := u.Target
			if rollback {
				want = u.Previous
			}
			if change.Source != want {
				t.Fatalf("%s rollback=%v got %s", phase, rollback, change.Source)
			}
			if linked {
				if err := os.MkdirAll(want, 0700); err != nil {
					t.Fatal(err)
				}
				_, err := change.Prepare(t.Context(), ResolveImage)
				if !errors.Is(err, os.ErrNotExist) || !strings.Contains(err.Error(), filepath.Join(want, "image.json")) ||
					!strings.Contains(err.Error(), "Restore this file") || strings.Contains(err.Error(), "--vm-image") {
					t.Errorf("%s rollback=%v missing manifest: %v", phase, rollback, err)
				}
			}
			if !rollback {
				if _, err := change.Prepare(t.Context(), func(context.Context, string, string) (string, error) { return u.Previous, nil }); err == nil {
					t.Fatal("identity changed")
				}
			}
		}
		b.Mounts = []spaceconfig.Mount{{Source: root}}
		if err := b.Validate(); err == nil {
			t.Fatal("image root exposed")
		}
		b.Mounts = nil
		bad := *u
		b.ImageUpdate = &bad
		other := filepath.Join(t.TempDir(), "vm-images", "libkrun", strings.Repeat("e", 64))
		if phase == "prepared" {
			bad.Target = other
		} else {
			bad.Previous = other
		}
		if err := b.Save(); err == nil {
			t.Fatal("foreign store accepted")
		}
		b.ImageUpdate = u
	}
}

func TestTrialBootBounds(t *testing.T) {
	for _, r := range []Resources{{CPUs: 0, Memory: "1GiB"}, {CPUs: 256, Memory: "1GiB"}, {CPUs: 1, Memory: "1025KiB"}, {CPUs: 1, Memory: "4194304GiB"}} {
		if vmapi.ValidateResources("libkrun", r) == nil {
			t.Fatalf("accepted %+v", r)
		}
	}
	if err := vmapi.ValidateResources("libkrun", Resources{CPUs: 255, Memory: "4294967295MiB"}); err != nil {
		t.Fatal(err)
	}
	if err := ValidateNestedCreateRequest("on", "libkrun", vmapi.NestedHostFacts{OS: "darwin"}); err == nil {
		t.Fatal("managed nesting")
	}
	b := &spaceconfig.Bootstrap{VM: spaceconfig.VMSettings{Backend: "libkrun"}}
	if status := InspectNesting(b, Instance{}, nil); status.Configured != "not managed" {
		t.Fatal(status)
	}
	size := uint64(30 << 30)
	need := vmapi.HostStorageStartFree + vmapi.FormatAllocation("firecracker", size)
	if _, err := InspectDiskCapacity("libkrun", size, need-1, "/host", false); err == nil {
		t.Fatal("no format headroom")
	}
	if _, err := InspectDiskCapacity("libkrun", size, need, "/host", false); err != nil {
		t.Fatal(err)
	}
	if SharedFolderMode("libkrun") != 0755 {
		t.Fatal("folder mode")
	}
	for _, cause := range []error{os.ErrNotExist, os.ErrPermission} {
		err := trialBootError("lab", &os.PathError{Path: "/dev/kvm", Err: cause})
		if !errors.Is(err, cause) || !strings.Contains(err.Error(), "repeat your command with the same options") ||
			!strings.Contains(err.Error(), "space start --update-controller or space upgrade") ||
			!strings.Contains(err.Error(), "Otherwise, run yoloctl space start lab") {
			t.Fatal(err)
		}
	}
}
