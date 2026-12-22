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
	"reflect"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/firecracker"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/leogr/yoloctl/internal/vmapi"
	"github.com/leogr/yoloctl/internal/vmshare"
	"github.com/leogr/yoloctl/internal/vmwire"
)

var errReachedBoot = errors.New("every share is open, the VM boots")

// missingFolderVM stops at the boot. Its Start opens the shares as the VM
// helper does first (internal/firecracker/helper_linux.go).
type missingFolderVM struct {
	controllerDeploymentVM
	mounts []vmhost.Mount
	boots  int
}

func (v *missingFolderVM) CreateWithSpec(_ context.Context, _ string, spec vmhost.Spec) error {
	v.mounts = spec.Mounts
	return nil
}

func (v *missingFolderVM) SetResources(context.Context, string, vmapi.Resources) error { return nil }

func (v *missingFolderVM) Start(context.Context, string) error {
	v.boots++
	for _, m := range v.mounts {
		share, err := vmshare.Open(m.Location, m.Writable)
		if err != nil {
			return err
		}
		_ = share.Close()
	}
	return errReachedBoot
}

// missingFolderSpace is a stopped space whose only project folder is gone:
// deleted, or on a disk that isn't connected.
type missingFolderSpace struct {
	boot    *spaceconfig.Bootstrap
	folder  string
	image   string
	vm      *missingFolderVM
	deleted int
}

func newMissingFolderSpace(t *testing.T) *missingFolderSpace {
	t.Helper()
	shortYoloctlHome(t)
	s := &missingFolderSpace{boot: imageUpdateFixture(t), folder: filepath.Join(t.TempDir(), "old-project"), image: t.TempDir(), vm: &missingFolderVM{controllerDeploymentVM: vmhost.New()}}
	sum := fmt.Sprintf("%x", sha256.Sum256([]byte("image")))
	manifest, err := json.Marshal(firecracker.Image{Schema: firecracker.ImageVersion, Architecture: "amd64", GuestProtocol: vmwire.Protocol, KernelSHA256: sum, RootfsSHA256: sum, FirecrackerSHA256: sum})
	if err != nil {
		t.Fatal(err)
	}
	for name, raw := range map[string][]byte{"image.json": manifest, "kernel": []byte("image"), "rootfs.ext4": []byte("image"), "firecracker": []byte("image")} {
		if err := os.WriteFile(filepath.Join(s.image, name), raw, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	s.boot.Bundle, err = controller.ExecutableIdentity()
	if err != nil {
		t.Fatal(err)
	}
	s.boot.VM.Image = s.image
	s.boot.Mounts = []spaceconfig.Mount{{Source: s.folder, Writable: true}}
	if err := s.boot.Save(); err != nil {
		t.Fatal(err)
	}
	if err := s.vm.CreateAccountDisk(t.Context(), s.boot.DiskID); err != nil {
		t.Fatal(err)
	}
	lookup := func(context.Context, string) (vmapi.Instance, bool, error) {
		return vmapi.Instance{Name: s.boot.Name, Status: "Stopped"}, s.deleted == 0, nil
	}
	oldVM, oldDeploy, oldSpace, oldFind, oldDelete := newDeploymentVM, lookupDeploymentVM, controllerSpaceLookup, spaceDestroyFindInstance, spaceDestroyDelete
	t.Cleanup(func() {
		newDeploymentVM, lookupDeploymentVM, controllerSpaceLookup, spaceDestroyFindInstance, spaceDestroyDelete = oldVM, oldDeploy, oldSpace, oldFind, oldDelete
	})
	newDeploymentVM = func() controllerDeploymentVM { return s.vm }
	lookupDeploymentVM, controllerSpaceLookup, spaceDestroyFindInstance = lookup, lookup, lookup
	spaceDestroyDelete = func(context.Context, string, bool) error { s.deleted++; return nil }
	return s
}

// selectUpdate leaves an image update whose old VM is already deleted.
func (s *missingFolderSpace) selectUpdate(t *testing.T) {
	t.Helper()
	target, err := vmhost.ResolveImage(t.Context(), "firecracker", s.image)
	if err != nil {
		t.Fatal(err)
	}
	s.boot.VM.Image = target
	s.boot.ImageUpdate = &spaceconfig.VMImageUpdate{Previous: s.image, Target: target, Bundle: s.boot.Bundle, Phase: "selected"}
	if err := s.boot.Save(); err != nil {
		t.Fatal(err)
	}
}

func (s *missingFolderSpace) run(t *testing.T, args ...string) error {
	t.Helper()
	cmd := newClientRootCmd()
	cmd.SetArgs(append([]string{"space", args[0], s.boot.Name}, args[1:]...))
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	return cmd.ExecuteContext(t.Context())
}

func (s *missingFolderSpace) saved(t *testing.T) *spaceconfig.Bootstrap {
	t.Helper()
	boot, err := spaceconfig.LoadBootstrap(s.boot.Name)
	if err != nil {
		t.Fatal(err)
	}
	return boot
}

// Without the folder the new VM couldn't boot, so the old one stays.
func TestSpaceRecreateKeepsTheVMWithoutAFolder(t *testing.T) {
	for _, flag := range []string{"", "--vm-image", "--rollback-vm-image"} {
		t.Run("recreate "+flag, func(t *testing.T) {
			s := newMissingFolderSpace(t)
			args := []string{"recreate", "--force"}
			switch flag {
			case "--vm-image":
				args = append(args, flag, s.image)
			case "--rollback-vm-image":
				args = append(args, flag)
				s.selectUpdate(t)
			}
			before := s.saved(t)
			err := s.run(t, args...)
			if err == nil || !strings.Contains(err.Error(), s.folder) || s.deleted != 0 || s.vm.boots != 0 {
				t.Fatalf("without the folder: VM deleted %d times, new VM started %d times: %v", s.deleted, s.vm.boots, err)
			}
			if after := s.saved(t); !reflect.DeepEqual(before, after) {
				t.Fatalf("the refusal changed the space: %+v, before %+v", after, before)
			}
			if err := os.Mkdir(s.folder, 0o755); err != nil {
				t.Fatal(err)
			}
			err = s.run(t, args...)
			if !errors.Is(err, errReachedBoot) || s.deleted != 1 || s.vm.boots != 1 {
				t.Fatalf("with the folder: VM deleted %d times, new VM started %d times: %v", s.deleted, s.vm.boots, err)
			}
		})
	}
}

// The new VM may already run and only the update's last save is missing. The
// retry deletes nothing, so a folder renamed since then doesn't stop it.
func TestImageUpdateResumesWithoutAFolder(t *testing.T) {
	s := newMissingFolderSpace(t)
	s.selectUpdate(t)
	reached := errors.New("the retry reached the VM")
	lookupDeploymentVM = func(context.Context, string) (vmapi.Instance, bool, error) {
		return vmapi.Instance{}, false, reached
	}
	if err := s.run(t, "recreate", "--force", "--update-vm-image"); !errors.Is(err, reached) || s.deleted != 0 {
		t.Fatalf("VM deleted %d times: %v", s.deleted, err)
	}
}
