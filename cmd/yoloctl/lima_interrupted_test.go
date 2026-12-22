package main

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/account"
	"github.com/leogr/yoloctl/internal/aircrelease"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/lima"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/strictyaml"
	vmhost "github.com/leogr/yoloctl/internal/vm"
)

// limaDisks answers the disk commands like Lima 2.2.1 (cmd/limactl/disk.go): a
// disk is a folder with a datadisk file. Without that file, list prints
// nothing, delete ignores the disk, and both succeed; create refuses any folder.
const limaDisks = `#!/bin/sh
echo "$*" >> "$LIMA_CALLS"
case "$1 $2" in
"disk list") d="$LIMA_HOME/_disks/$4"; [ -f "$d/datadisk" ] || exit 0
  printf '{"name":"%s","size":1073741824,"format":"raw","dir":"%s","instance":""}\n' "$4" "$d" ;;
"disk delete") d="$LIMA_HOME/_disks/$3"
  [ -f "$d/datadisk" ] || { echo "Ignoring non-existent disk" >&2; exit 0; }
  rm -r "$d" ;;
"disk create") d="$LIMA_HOME/_disks/$3"
  [ ! -e "$d" ] || { echo "disk already exists" >&2; exit 1; }
  mkdir -p "$d" && dd if=/dev/zero of="$d/datadisk" bs=1024 count=64 2>/dev/null ;;
"list --format") ;;
create*) echo "reached the VM creation" >&2; exit 97 ;;
*) echo "unexpected limactl $*" >&2; exit 98 ;;
esac
`

func simulatedLima(t *testing.T, script string) string {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, lima.DefaultBinary), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	calls := filepath.Join(bin, "calls")
	t.Setenv("LIMA_CALLS", calls)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return calls
}

// cutLimaCreation is a space whose creation died inside "limactl disk create",
// between the disk's folder and its file.
func cutLimaCreation(t *testing.T) (*spaceconfig.Bootstrap, string) {
	t.Helper()
	shortYoloctlHome(t)
	stubOperatorClient(t, nil)
	workdir := t.TempDir()
	boot := &spaceconfig.Bootstrap{SchemaVersion: 3, Name: "work", DiskID: strings.Repeat("1", 32), UID: os.Getuid(), GID: os.Getgid(), Initializing: true,
		Mounts: []spaceconfig.Mount{{Source: workdir, Writable: true}},
		VM:     spaceconfig.VMSettings{Backend: "lima", CPUs: 2, Memory: "2GiB", Disk: "30GiB"}}
	identity, err := controller.ExecutableIdentity()
	if err != nil {
		t.Fatal(err)
	}
	boot.Bundle, boot.Generation = identity, "generation"
	raw, err := strictyaml.Marshal(account.New("work", "me"))
	if err != nil {
		t.Fatal(err)
	}
	seed := &controller.StoreBundle{Schema: 1, Settings: spaceconfig.Settings{SchemaVersion: 1, Name: "work", DefaultAccount: "me", DefaultWorkdir: workdir}, Accounts: map[string][]byte{"me": raw}, Boxes: map[string][]byte{}}
	if err := saveControllerSeed("work", seed); err != nil {
		t.Fatal(err)
	}
	if err := boot.Save(); err != nil {
		t.Fatal(err)
	}
	dir, err := vmhost.AccountDiskDir(boot.DiskID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return boot, dir
}

func runHostSpace(t *testing.T, args ...string) error {
	t.Helper()
	root := newClientRootCmd()
	root.SetArgs(append([]string{"space"}, args...))
	root.SetIn(strings.NewReader(""))
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	return root.ExecuteContext(t.Context())
}

// Another space whose folder can't be read may use the same disk, so destroy
// keeps the disk, says what to do, and finishes afterwards.
func TestSpaceDestroyKeepsADiskOfAnUnreadableSpace(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every folder")
	}
	_, disk := cutLimaCreation(t)
	simulatedLima(t, limaDisks)
	path, err := layout.SpaceConfigPath("two")
	if err != nil {
		t.Fatal(err)
	}
	folder := filepath.Dir(path)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(folder, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(folder, 0o700) })
	const want = "The data disk of space work was not deleted: the folder of space two can't be read (permission denied), and that space may use the same disk. Make the folder readable, then run yoloctl space destroy work again."
	if err := runHostSpace(t, "destroy", "work", "--force"); err == nil || err.Error() != want || !IsUserError(err) {
		t.Fatalf("destroy says\n%v\nwant\n%s", err, want)
	}
	if _, err := os.Lstat(disk); err != nil {
		t.Errorf("the disk: %v", err)
	}
	if err := os.Chmod(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := runHostSpace(t, "destroy", "work", "--force"); err != nil {
		t.Fatalf("destroy once the folder can be read: %v", err)
	}
	if _, err := os.Lstat(disk); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the disk folder remained: %v", err)
	}
}

func TestLimaSpaceCutInsideDiskCreation(t *testing.T) {
	t.Run("destroy", func(t *testing.T) {
		_, dir := cutLimaCreation(t)
		simulatedLima(t, limaDisks)
		if err := runHostSpace(t, "destroy", "work", "--force"); err != nil {
			t.Fatalf("destroy: %v", err)
		}
		if _, err := os.Lstat(dir); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("the disk folder remained: %v", err)
		}
		if exists, err := spaceconfig.Exists("work"); err != nil || exists {
			t.Errorf("the space remained: %t, %v", exists, err)
		}
	})
	t.Run("start", func(t *testing.T) {
		_, dir := cutLimaCreation(t)
		simulatedLima(t, limaDisks)
		// A folder in the chat archive's place ends the VM creation without a
		// download.
		cache, err := layout.CacheRoot()
		if err != nil {
			t.Fatal(err)
		}
		for _, asset := range aircrelease.Pinned().Assets {
			if err := os.MkdirAll(filepath.Join(cache, "lima-chat", asset.SHA256+".tar.gz"), 0o700); err != nil {
				t.Fatal(err)
			}
		}
		if err := runHostSpace(t, "start", "work"); err == nil || !strings.Contains(err.Error(), "invalid Lima chat cache entry") {
			t.Fatalf("start never reached the VM creation: %v", err)
		}
		if _, err := os.Lstat(filepath.Join(dir, "datadisk")); err != nil {
			t.Errorf("the data disk: %v", err)
		}
	})
}

// Anything in the folder keeps the refusal, and the folder.
func TestLimaDiskFolderWithUnknownFilesIsKept(t *testing.T) {
	for _, action := range [][]string{{"destroy", "work", "--force"}, {"start", "work"}} {
		_, dir := cutLimaCreation(t)
		simulatedLima(t, limaDisks)
		file := filepath.Join(dir, "unknown")
		if err := os.WriteFile(file, []byte("data"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := runHostSpace(t, action...); err == nil {
			t.Errorf("%s accepted an unknown disk folder", action[0])
		}
		if raw, err := os.ReadFile(file); err != nil || string(raw) != "data" {
			t.Errorf("%s changed the folder: %q, %v", action[0], raw, err)
		}
		if _, err := spaceconfig.LoadBootstrap("work"); err != nil {
			t.Errorf("%s removed the space: %v", action[0], err)
		}
	}
}
