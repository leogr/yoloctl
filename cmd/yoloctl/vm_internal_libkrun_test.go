//go:build libkrun && ((linux && (amd64 || arm64)) || (darwin && arm64))

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spacearchive"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/leogr/yoloctl/internal/vmapi"
	"github.com/leogr/yoloctl/internal/vmwire"
)

func TestTrialCreateRequiresImageBeforeSaving(t *testing.T) {
	stubOperatorClient(t, nil)
	shortYoloctlHome(t)
	if runtime.GOOS == "darwin" {
		t.Setenv("TMPDIR", shortSocketDir(t))
	}
	old := measureSpaceBacking
	t.Cleanup(func() { measureSpaceBacking = old })
	measureSpaceBacking = func(string, string) (uint64, string, error) { return 40 * diskGiB, "/host", nil }
	workdir := filepath.Join(canonicalTempDir(t), "project")
	for _, source := range []string{"", t.TempDir()} {
		args := []string{"space", "create", "lab", "--workdir", workdir, "--account", "tester", "--backend", "libkrun", "--memory", "4GiB", "--cpus", "2"}
		if source != "" {
			args = append(args, "--vm-image", source)
		}
		if err := resourceCommand(t, args...); err == nil || !strings.Contains(err.Error(), "--vm-image DIR") {
			t.Fatalf("missing media %q: %v", source, err)
		}
		if exists, err := spaceconfig.Exists("lab"); err != nil || exists {
			t.Fatalf("saved a space: %v %v", exists, err)
		}
		if _, err := os.Stat(workdir); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("created a project: %v", err)
		}
	}
}

func TestTrialRecreateChecksSavedImageBeforeRemoval(t *testing.T) {
	stubOperatorClient(t, nil)
	shortYoloctlHome(t)
	if runtime.GOOS == "darwin" {
		t.Setenv("TMPDIR", shortSocketDir(t))
	}
	boot := imageUpdateFixture(t)
	boot.VM.Backend = "libkrun"
	var err error
	boot.Bundle, err = controller.ExecutableIdentity()
	if err != nil {
		t.Fatal(err)
	}
	write := func(dir, name string, data []byte) {
		t.Helper()
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	media := func(payload string) (string, vmapi.LibkrunImage) {
		t.Helper()
		sum := fmt.Sprintf("%x", sha256.Sum256([]byte(payload)))
		m := vmapi.LibkrunImage{Schema: vmapi.LibkrunImageVersion, Engine: "libkrun", Recipe: sum,
			HostOS: runtime.GOOS, HostArch: runtime.GOARCH, GuestArch: runtime.GOARCH,
			GuestProtocol: vmwire.Protocol, DataDiskGrow: vmapi.LibkrunDataDiskGrowVersion,
			KernelSHA256: sum, RootfsSHA256: sum, LauncherSHA256: sum, InitSHA256: sum}
		dir := filepath.Join(t.TempDir(), m.ID())
		raw, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		write(dir, "image.json", raw)
		for _, name := range []string{"kernel", "rootfs.ext4", "launcher"} {
			write(dir, name, []byte(payload))
		}
		return dir, m
	}
	source, image := media("original")
	boot.VM.Image, err = vmhost.ResolveImage(t.Context(), boot.VM.Backend, source)
	if err != nil {
		t.Fatal(err)
	}
	if err := boot.Save(); err != nil {
		t.Fatal(err)
	}
	if err := vmhost.CheckRetainedImage(t.Context(), boot, boot.Bundle); err != nil {
		t.Fatal(err)
	}

	// Give the real lookup a stopped instance and two small stand-in disks.
	dir, err := vmhost.InstanceDir(boot.Name)
	if err != nil {
		t.Fatal(err)
	}
	data, err := vmhost.AccountDiskDir(boot.DiskID)
	if err != nil {
		t.Fatal(err)
	}
	spec := vmapi.Spec{DiskID: boot.DiskID, Image: boot.VM.Image, CPUs: boot.VM.CPUs, Memory: boot.VM.Memory, Disk: boot.VM.Disk}
	raw, err := json.Marshal(map[string]any{"schema": 1, "name": boot.Name, "spec": spec, "uid": boot.UID, "gid": boot.GID, "image": image})
	if err != nil {
		t.Fatal(err)
	}
	write(dir, "vm.json", raw)
	write(dir, "system.ext4", []byte("work"))
	write(data, "data.ext4", []byte("accounts"))
	launcher := filepath.Join(boot.VM.Image, "launcher")
	if err := os.Chmod(launcher, 0400); err != nil {
		t.Fatal(err)
	}
	remove := spaceDestroyDelete
	t.Cleanup(func() { spaceDestroyDelete = remove })
	calls := 0
	reached := errors.New("reached VM removal")
	spaceDestroyDelete = func(context.Context, string, bool) error {
		calls++
		return reached
	}
	err = resourceCommand(t, "space", "recreate", boot.Name, "--force")
	if err == nil || !strings.Contains(err.Error(), "restore owner execute permission on the installed libkrun launcher "+launcher) || calls != 0 {
		t.Fatalf("removals %d, error %v", calls, err)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "system.ext4")); err != nil || string(got) != "work" {
		t.Fatalf("old VM changed: %q, %v", got, err)
	}
	if saved, err := spaceconfig.LoadBootstrap(boot.Name); err != nil || saved.VM != boot.VM || saved.ImageUpdate != nil {
		t.Fatalf("refusal changed the saved selection: %+v, %v", saved, err)
	}
	if err := resourceCommand(t, "space", "stop", boot.Name); err != nil {
		t.Fatal(err)
	}
	if err := resourceCommand(t, "space", "destroy", boot.Name, "--force"); !errors.Is(err, reached) || calls != 1 {
		t.Fatalf("destroy blocked: removals %d, error %v", calls, err)
	}
	good, _ := media("replacement")
	if err := resourceCommand(t, "space", "recreate", boot.Name, "--vm-image", good, "--force"); !errors.Is(err, reached) || calls != 2 {
		t.Fatalf("explicit replacement blocked: removals %d, error %v", calls, err)
	}
}

func TestTrialCommands(t *testing.T) {
	create := newSpaceCreateCmd()
	if !strings.Contains(create.Long, "Shared files can be damaged") || !strings.Contains(create.Long, "--backend libkrun --vm-image DIR") {
		t.Fatal(create.Long)
	}
	for _, mode := range []string{"pipe", "tty", "other"} {
		argv := []string{"libkrun-ssh", "lab", "/x y", mode, "echo", "a b", "--"}
		called := false
		result := errors.New("transport")
		err := runVMSSH(t.Context(), argv, func(_ context.Context, name, dir string, args []string, tty bool) error {
			called = true
			if name != "lab" || dir != "/x y" || tty != (mode == "tty") || !slices.Equal(args, argv[4:]) {
				t.Fatalf("wrong arguments %q", args)
			}
			return result
		})
		if mode == "other" {
			if called || err == nil {
				t.Fatal("invalid transport accepted")
			}
		} else if !called || err != result {
			t.Fatal(err)
		}
	}
	if err := runVMInternal(t.Context(), []string{"libkrun-ssh", "lab", "/", "other"}); err == nil || !strings.Contains(err.Error(), "SSH transport mode") {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := printInstances(&out, []vmhost.Instance{{Name: "lab", Status: "Paused", StatusDetail: "reason", VMType: "libkrun"}}, nil); err != nil || !strings.Contains(out.String(), "VM type: libkrun (trial)") || !strings.Contains(out.String(), "reason") {
		t.Fatal(err, out.String())
	}
}

func TestTrialFolderAdmission(t *testing.T) {
	home := t.TempDir()
	t.Setenv("YOLOCTL_HOME", home)
	limit, err := vmhost.FolderLimit("libkrun")
	want := 56
	if runtime.GOOS == "darwin" {
		want = 120
	} else if runtime.GOARCH == "amd64" {
		want = 12
	}
	if err != nil || limit != want || len(controllerCatalogues) != 5 {
		t.Fatalf("limit %d catalogues %v: %v", limit, controllerCatalogues, err)
	}
	boot := &spaceconfig.Bootstrap{Name: "lab", VM: spaceconfig.VMSettings{Backend: "libkrun"}}
	project := canonicalTempDir(t)
	boot.Mounts = []spaceconfig.Mount{{Source: project, Writable: true}}
	for i := 1; i <= limit-len(controllerCatalogues); i++ {
		child := filepath.Join(project, fmt.Sprint(i))
		if err := os.Mkdir(child, 0700); err != nil {
			t.Fatal(err)
		}
		boot.Mounts = append(boot.Mounts, spaceconfig.Mount{Source: child})
	}
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	maxFolders := limit - len(controllerCatalogues)
	withoutLima := fmt.Sprintf("These %d shared folders exceed the trial limit of %d. Use fewer folders if possible. "+
		"For a backup, remove unused shares in the original space and export again. "+
		"If you can set up Lima here, retry with --backend lima instead of --backend libkrun and omit --vm-image DIR.", len(boot.Mounts), maxFolders)
	for _, action := range []string{"create", "import"} {
		if err := checkFolderSlots(boot, action, ""); err == nil || err.Error() != withoutLima {
			t.Fatalf("%s without limactl: %v", action, err)
		}
	}
	if err := os.WriteFile(filepath.Join(bin, "limactl"), []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	withLima := fmt.Sprintf("These %d shared folders exceed the trial limit of %d. If Lima works on this computer, retry with --backend lima instead of --backend libkrun and omit --vm-image DIR.", len(boot.Mounts), maxFolders)
	for _, action := range []string{"create", "import"} {
		if err := checkFolderSlots(boot, action, project); err == nil || err.Error() != withLima {
			t.Fatalf("%s with limactl: %v", action, err)
		}
	}
	for _, action := range []string{"add", "start", "recreate"} {
		err := checkFolderSlots(boot, action, project)
		if err == nil || !strings.Contains(err.Error(), fmt.Sprint(limit+1)) || !strings.Contains(err.Error(), fmt.Sprint(limit)) {
			t.Fatalf("%s: %v", action, err)
		}
	}
	if os.Getuid() != 0 && os.Getgid() != 0 {
		seed := &controller.StoreBundle{Schema: 1, Settings: spaceconfig.Settings{SchemaVersion: 1, DefaultAccount: "tester", DefaultWorkdir: project}}
		cmd := newSpaceImportCmd()
		cmd.SetContext(t.Context())
		if err := cmd.Flags().Set("backend", "libkrun"); err != nil {
			t.Fatal(err)
		}
		_, err := prepareImportedSpaceWith(cmd, "copy", spacearchive.Manifest{Bootstrap: *boot}, seed, importPreparation{
			checkCatalog: func(*spaceconfig.Config) error { t.Fatal("import reached host definitions"); return nil },
		})
		if err == nil || err.Error() != withLima {
			t.Fatal(err)
		}
	}
	boot.Mounts[len(boot.Mounts)-1] = boot.Mounts[0]
	if err := checkFolderSlots(boot, "add", project); err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(home); err != nil || len(entries) != 0 {
		t.Fatalf("count changed home: %v %v", entries, err)
	}
	mounts := make([]vmhost.Mount, limit)
	for i := range mounts {
		mounts[i].Location = project
	}
	if err := vmhost.CheckBootFolders("libkrun", mounts); err != nil {
		t.Fatal(err)
	}
	if err := vmhost.CheckBootFolders("libkrun", append(mounts, mounts[0])); err == nil {
		t.Fatal("boot accepted too many slots")
	}
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(project, alias); err != nil {
		t.Fatal(err)
	}
	mounts[0].Location = alias
	if err := vmhost.CheckBootFolders("libkrun", mounts); err == nil {
		t.Fatal("followed symlink")
	}
}

func TestTrialUpgradeRoomKeepsSelection(t *testing.T) {
	for _, name := range []string{"invites", "predecessor", "disabled", "unprepared", "absent"} {
		t.Run(name, func(t *testing.T) {
			boot := retainedUpgradeFixture(t, "libkrun", false)
			root, err := layout.VMImagesDir("libkrun")
			if err != nil {
				t.Fatal(err)
			}
			boot.VM.Backend = "libkrun"
			boot.VM.Image = filepath.Join(root, strings.Repeat("a", 64))
			if err := boot.Save(); err != nil {
				t.Fatal(err)
			}
			stopped := name == "predecessor"
			status := "Running"
			if stopped {
				status = "Stopped"
			}
			lookup := func(context.Context, string) (vmhost.Instance, bool, error) {
				return vmhost.Instance{Status: status}, true, nil
			}
			controllerSpaceLookup, lookupDeploymentVM = lookup, lookup
			snapshot := upgradeRoomSnapshot(boot, managedchat.ServerBackendVM, !stopped, "invites")
			switch name {
			case "absent":
				snapshot.Room = nil
			case "unprepared":
				snapshot.Room.Prepared = false
			case "disabled":
				snapshot.Room.Enabled = false
			case "predecessor":
				snapshot.Room.Distribution = "predecessor"
			}
			readRetainedChatInventory = func(_ context.Context, _ *retainedChatReader, _ *spaceconfig.Bootstrap, _ bool, _ chatDataUpgradePlan, _ io.Writer) (chatUpgradeInventory, error) {
				return snapshot, nil
			}
			probe := errors.New("controller update")
			newDeploymentVM = func() controllerDeploymentVM {
				if status == "Running" {
					return upgradeDeploymentProbe{require: func(string) error { return probe }}
				}
				return retainedUpgradeVM{t: t, boot: boot, record: func(string) {}, start: func() error { status = "Running"; return nil }}
			}
			deployControllerInfrastructure = func(_ context.Context, _, _ string, input any, _, _ io.Writer) error {
				if input.(controllerDeployment).Context.Bundle != boot.Bundle {
					t.Fatal("changed selected controller")
				}
				return nil
			}
			pingDeployedController = func(context.Context, *spaceconfig.Bootstrap, string, io.Writer) error { return nil }
			var out bytes.Buffer
			err = runRetainedUpgrade(t.Context(), boot.Name, strings.NewReader(""), &out)
			if name != "invites" && !stopped {
				if !errors.Is(err, probe) {
					t.Fatalf("expected ordinary update: %v", err)
				}
				return
			}
			if err == nil || !IsUserError(err) || !strings.Contains(err.Error(), boot.Name) || !strings.Contains(err.Error(), boot.Bundle) ||
				strings.Contains(err.Error(), "recreate") || strings.Contains(err.Error(), keptStarted) != stopped || strings.Contains(out.String(), "[y/N]") {
				t.Fatalf("room %s: %v %s", name, err, out.String())
			}
			saved, err := spaceconfig.LoadBootstrap(boot.Name)
			if err != nil || saved.VM != boot.VM || saved.Bundle != boot.Bundle || saved.Generation != boot.Generation {
				t.Fatalf("selection changed: %+v %v", saved, err)
			}
		})
	}
}
