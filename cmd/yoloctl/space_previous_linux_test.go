//go:build libkrun && (amd64 || arm64)

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"

	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/spacearchive"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/vmapi"
	"github.com/leogr/yoloctl/internal/vmwire"
)

// The bootstrap and export came from the same space on 46756643c08e,
// before shared_file_memory existed. Only the destination uses trial media.
func TestSpacePreviousSharedFileMemory(t *testing.T) {
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	raw, err := os.ReadFile("testdata/space-46756643.yaml")
	check(err)
	path, err := layout.SpaceConfigPath("original")
	check(err)
	check(os.MkdirAll(filepath.Dir(path), 0700))
	check(os.WriteFile(path, raw, 0600))
	source, err := spaceconfig.LoadBootstrap("original")
	check(err)
	wantDefault := spaceconfig.DefaultSharedFileMemory == "refuse"
	if source.VM.SharedFileMemory != "" || source.VM.RefusesSharedFileMemory() != wantDefault {
		t.Fatal("previous bootstrap lost the default")
	}
	check(source.Save())
	again, err := os.ReadFile(path)
	check(err)
	if !bytes.Equal(again, raw) {
		t.Fatal("saving rewrote the previous bootstrap")
	}

	encoded, err := os.ReadFile("testdata/space-46756643.tar.gz.b64")
	check(err)
	state, err := os.CreateTemp(t.TempDir(), "state-")
	check(err)
	defer func() { _ = state.Close() }()
	m, seed, err := spacearchive.Read(t.Context(), base64.NewDecoder(base64.StdEncoding, bytes.NewReader(encoded)), state)
	check(err)
	if !reflect.DeepEqual(m.Bootstrap, *source) || len(seed.Accounts) != 0 || len(seed.Boxes) != 0 {
		t.Fatal("export and previous bootstrap differ or inventory is not empty")
	}

	// Supply a tiny valid image to the actual import path. Nothing executes it.
	payload := []byte("fixture")
	sum := fmt.Sprintf("%x", sha256.Sum256(payload))
	image := vmapi.LibkrunImage{Schema: vmapi.LibkrunImageVersion, Engine: "libkrun", Recipe: sum,
		HostOS: runtime.GOOS, HostArch: runtime.GOARCH, GuestArch: runtime.GOARCH,
		GuestProtocol: vmwire.Protocol, DataDiskGrow: vmapi.LibkrunDataDiskGrowVersion,
		KernelSHA256: sum, RootfsSHA256: sum, LauncherSHA256: sum, InitSHA256: sum}
	dir := filepath.Join(t.TempDir(), image.ID())
	check(os.Mkdir(dir, 0700))
	meta, err := json.Marshal(image)
	check(err)
	check(os.WriteFile(filepath.Join(dir, "image.json"), meta, 0600))
	for _, name := range []string{"kernel", "rootfs.ext4", "launcher"} {
		check(os.WriteFile(filepath.Join(dir, name), payload, 0600))
	}
	project, _, err := canonicalizeMountArg(t.TempDir())
	check(err)
	cmd := newSpaceImportCmd()
	cmd.SetContext(t.Context())
	check(cmd.Flags().Set("backend", image.Engine))
	check(cmd.Flags().Set("vm-image", dir))
	check(cmd.Flags().Set("workdir", project))
	wantSettings := seed.Settings
	wantSettings.Name, wantSettings.DefaultWorkdir = "copy", project
	check(checkImportMappings(cmd, m, seed))
	got, err := prepareImportedSpace(cmd, "copy", m, seed)
	check(err)
	store, err := layout.VMImagesDir(image.Engine)
	check(err)
	wantVM := source.VM
	wantVM.Backend, wantVM.Image = image.Engine, filepath.Join(store, image.ID())
	if got.VM != wantVM || got.VM.RefusesSharedFileMemory() != wantDefault || !reflect.DeepEqual(seed.Settings, wantSettings) {
		t.Fatal("import changed the previous settings or the default")
	}
	wantGrants := []spaceconfig.Mount{{Source: project, Writable: true}}
	if got.DiskID == source.DiskID || got.Name != "copy" || !reflect.DeepEqual(got.Mounts, wantGrants) {
		t.Fatal("expected a fresh disk and the remapped project grant")
	}
	disk := t.TempDir()
	check(os.Mkdir(filepath.Join(disk, "account-state"), 0700))
	_, err = state.Seek(0, io.SeekStart)
	check(err)
	check(spacearchive.RestoreState(t.Context(), state, disk, got, m.StateSHA256, m.StateSize))
}
