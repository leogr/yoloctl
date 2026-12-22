//go:build linux && amd64

package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/leogr/yoloctl/internal/firecracker"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/leogr/yoloctl/internal/vmwire"
)

// Exercise real instance creation and lookup, stopping at the boot boundary.
type interruptedCreateVM struct {
	controllerDeploymentVM
	creates int
	atBoot  error
}

func (v *interruptedCreateVM) CreateWithSpec(ctx context.Context, name string, spec vmhost.Spec) error {
	v.creates++
	if v.creates == 1 {
		// The formatter is the first step of Create to check cancellation.
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		cancel()
	}
	spec.Disk = "256MiB" // small real ext4 fixture
	return v.controllerDeploymentVM.CreateWithSpec(ctx, name, spec)
}

func (v *interruptedCreateVM) Start(_ context.Context, name string) error {
	dir, err := vmhost.InstanceDir(name)
	if err != nil {
		return err
	}
	for _, key := range []string{"authorized_keys", "host_ed25519"} {
		if _, err := os.Stat(filepath.Join(dir, key)); err != nil {
			return err
		}
	}
	return v.atBoot
}

func TestImageUpdateResumesAfterInterruptedCreate(t *testing.T) {
	shortYoloctlHome(t)
	boot := imageUpdateFixture(t)
	target := t.TempDir()
	sum := fmt.Sprintf("%x", sha256.Sum256([]byte("image")))
	manifest, err := json.Marshal(firecracker.Image{
		Schema: firecracker.ImageVersion, Architecture: "amd64", GuestProtocol: vmwire.Protocol,
		KernelSHA256: sum, RootfsSHA256: sum, FirecrackerSHA256: sum,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "image.json"), manifest, 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"kernel", "rootfs.ext4", "firecracker"} {
		if err := os.WriteFile(filepath.Join(target, name), []byte("image"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	vm := &interruptedCreateVM{controllerDeploymentVM: vmhost.New(), atBoot: errors.New("reached boot")}
	if err := vm.CreateAccountDisk(t.Context(), boot.DiskID); err != nil {
		t.Fatal(err)
	}
	old := newDeploymentVM
	t.Cleanup(func() { newDeploymentVM = old })
	newDeploymentVM = func() controllerDeploymentVM { return vm }
	removed := 0
	op := imageUpdateOps{
		resolve: vmhost.ResolveImage,
		remove:  func(context.Context, string, io.Writer) error { removed++; return nil },
		start: func(ctx context.Context, b *spaceconfig.Bootstrap, errw io.Writer) error {
			return startControllerSpaceImpl(ctx, b, true, nil, errw)
		},
		save: (*spaceconfig.Bootstrap).Save,
	}
	if err := replaceSpaceImage(t.Context(), boot, target, false, "new", io.Discard, op); !errors.Is(err, context.Canceled) {
		t.Fatalf("first create: %v", err)
	}
	// The first retry must create the VM. The next must reuse it.
	for range 2 {
		pending, err := spaceconfig.LoadBootstrap(boot.Name)
		if err != nil {
			t.Fatal(err)
		}
		if err := replaceSpaceImage(t.Context(), pending, "", false, "new", io.Discard, op); !errors.Is(err, vm.atBoot) {
			t.Fatalf("resume: %v", err)
		}
		if removed != 1 || vm.creates != 2 {
			t.Fatalf("got %d removals and %d creates, want 1 and 2", removed, vm.creates)
		}
	}
}
