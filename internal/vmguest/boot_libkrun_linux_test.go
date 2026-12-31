//go:build linux && libkrun

package vmguest

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/vmapi"
	"github.com/leogr/yoloctl/internal/vmwire"
	"golang.org/x/sys/unix"
)

func TestTrialLaunchGuest(t *testing.T) {
	raw, err := os.ReadFile("../libkrun/testdata/launch.json")
	if err != nil {
		t.Fatal(err)
	}
	var launch struct {
		Cmdline string
		Disks   []struct {
			Role     string
			Writable bool
		}
		Shares []struct {
			Tag      string
			ReadOnly bool `json:"read_only"`
		}
	}
	if err = json.Unmarshal(raw, &launch); err != nil {
		t.Fatal(err)
	}
	if len(launch.Disks) != 4 || len(launch.Shares) != 6 {
		t.Fatal("expected four disks and six shares")
	}
	roles := []string{"root", "data", "system", "boot"}
	paths := []string{"/dev/vda", dataDiskDevice, systemDiskDevice, bootDiskDevice}
	reads := map[string]string{}
	for i, d := range launch.Disks {
		if d.Role != roles[i] || paths[i] != fmt.Sprintf("/dev/vd%c", 'a'+i) {
			t.Fatalf("slot %d: %s %s", i, d.Role, paths[i])
		}
		ro := "1\n"
		if d.Writable {
			ro = "0\n"
		}
		reads["/sys/class/block/"+filepath.Base(paths[i])+"/ro"] = ro
	}
	lookup := func(p string) ([]byte, error) {
		v, ok := reads[p]
		if !ok {
			return nil, os.ErrNotExist
		}
		return []byte(v), nil
	}
	const data = "11111111-1111-4111-8111-111111111111"
	const system = "22222222-2222-4222-8222-222222222222"
	disks := map[string]string{"/dev/vdb": data, "/dev/vdc": system}
	uuid := func(path string) (string, error) {
		if id, ok := disks[path]; ok {
			return id, nil
		}
		return "", os.ErrNotExist
	}
	media, err := detectMedia(launch.Cmdline, lookup, uuid)
	if err != nil || !media.virtio {
		t.Fatalf("selection: %v %v", media, err)
	}
	for path, want := range reads {
		delete(reads, path)
		if _, err := detectMedia(launch.Cmdline, lookup, uuid); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("missing %s: %v", path, err)
		}
		reads[path] = map[string]string{"0\n": "1\n", "1\n": "0\n"}[want]
		if _, err := detectMedia(launch.Cmdline, lookup, uuid); err == nil {
			t.Fatalf("wrong access on %s", path)
		}
		reads[path] = want
	}
	// Keep every access flag unchanged, including both writable drives.
	disks["/dev/vdb"], disks["/dev/vdc"] = system, data
	if _, err := detectMedia(launch.Cmdline, lookup, uuid); err == nil {
		t.Fatal("accepted exchanged data and system disks")
	}
	disks["/dev/vdb"], disks["/dev/vdc"] = data, system
	for path, id := range disks {
		delete(disks, path)
		if _, err := detectMedia(launch.Cmdline, lookup, uuid); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unreadable %s: %v", path, err)
		}
		disks[path] = "33333333-3333-4333-8333-333333333333"
		if _, err := detectMedia(launch.Cmdline, lookup, uuid); err == nil {
			t.Fatalf("accepted a different filesystem on %s", path)
		}
		disks[path] = id
	}
	for _, arg := range []string{"yoloctl.data_uuid=" + data, "yoloctl.system_uuid=" + system} {
		for _, bad := range []string{strings.Replace(launch.Cmdline, arg, "", 1), launch.Cmdline + " " + arg} {
			if _, err := detectMedia(bad, lookup, uuid); err == nil {
				t.Fatalf("accepted missing or duplicate %s", arg)
			}
		}
	}
	// Even matching reads cannot identify a pair with a zero or repeated UUID.
	for _, invalid := range []string{"00000000-0000-0000-0000-000000000000", data} {
		disks["/dev/vdc"] = invalid
		line := strings.Replace(launch.Cmdline, system, invalid, 1)
		if _, err := detectMedia(line, lookup, uuid); err == nil {
			t.Fatalf("accepted invalid system UUID %s", invalid)
		}
	}
	disks["/dev/vdc"] = system
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var mounts []vmapi.Mount
	for i, name := range []string{"project", "agents", "features", "capabilities", "templates", "recipes"} {
		mounts = append(mounts, vmapi.Mount{Location: "/unrelated/host/path", MountPoint: filepath.Join(dir, name), Writable: i == 0})
	}
	missing := errors.New("missing device")
	for failAt := len(mounts); failAt >= 0; failAt-- {
		count := 0
		err := mountVirtioFS(mounts, func(tag, dest, kind string, flags uintptr, opts string) error {
			i := count
			count++
			share := launch.Shares[i]
			want := uintptr(unix.MS_NODEV | unix.MS_NOSUID)
			if share.ReadOnly {
				want |= unix.MS_RDONLY
			}
			got, err := os.Readlink(dest)
			if err != nil || got != mounts[i].MountPoint || share.Tag != tag || flags != want || kind != "virtiofs" || opts != "" {
				t.Fatalf("slot %d: %q %q %q %x %q, %v", i, tag, got, kind, flags, opts, err)
			}
			if i == failAt {
				return missing
			}
			return nil
		})
		if failAt == len(mounts) {
			if err != nil || count != len(mounts) {
				t.Fatalf("mounts %d: %v", count, err)
			}
		} else if !errors.Is(err, missing) || count != failAt+1 {
			t.Fatalf("failure at %d, mounted %d: %v", failAt, count, err)
		}
	}
}

func TestTrialSelectionIsExplicit(t *testing.T) {
	noRead := func(string) ([]byte, error) { t.Fatal("unexpected disk probe"); return nil, nil }
	noUUID := func(string) (string, error) { t.Fatal("unexpected UUID probe"); return "", nil }
	m, err := detectMedia("console=ttyS0 yoloctl.microvm=1", noRead, noUUID)
	if err != nil || m.virtio {
		t.Fatalf("SSHFS selection: %v %v", m, err)
	}
	for _, line := range []string{"yoloctl.virtiofs=0", "yoloctl.virtiofs=1 yoloctl.virtiofs=1"} {
		if _, err := detectMedia(line, noRead, noUUID); err == nil {
			t.Fatalf("accepted %q", line)
		}
	}
}

func TestTrialNestedPlaceMustExist(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	child := filepath.Join(dir, "project")
	if err := os.Mkdir(child, 0755); err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(child, "vendor")
	mounts := []vmapi.Mount{{MountPoint: dir}, {MountPoint: child}, {MountPoint: nested}}
	calls := 0
	attach := func(string, string, string, uintptr, string) error { calls++; return nil }
	if err := mountVirtioFS(mounts, attach); !errors.Is(err, os.ErrNotExist) || calls != 2 {
		t.Fatalf("missing nested place: %v after %d", err, calls)
	}
	if _, err := os.Lstat(nested); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("nested folder created: %v", err)
	}
	if err := os.Mkdir(nested, 0755); err != nil {
		t.Fatal(err)
	}
	calls = 0
	if err := mountVirtioFS(mounts, attach); err != nil || calls != 3 {
		t.Fatalf("nested: %v after %d", err, calls)
	}
	for _, bad := range [][]vmapi.Mount{{mounts[1], mounts[0]}, {mounts[0], mounts[0]}, {{Location: dir}}} {
		if err := mountVirtioFS(bad, attach); err == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
}

func TestTrialOfflineImagesRequireStore(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing", "seeded")
	var console strings.Builder
	err := seedBoxImages(missing, &console, func(*exec.Cmd) error {
		t.Fatal("loading images before opening the store")
		return nil
	})
	if !errors.Is(err, os.ErrNotExist) || console.String() != "yoloctl: containerd probe succeeded\n" {
		t.Fatalf("missing store: %q, %v", console.String(), err)
	}
}

func TestTrialOfflineImagesOnFreshSystemOnly(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "seeded")
	fail := errors.New("load failed")
	const probe = "yoloctl: containerd probe succeeded\n"
	const loading = probe + "yoloctl: loading offline box images\n"
	const returned = loading + "yoloctl: nerdctl load returned\n"
	var console strings.Builder
	calls := 0
	load := func(cmd *exec.Cmd) error {
		calls++
		if console.String() != loading {
			t.Fatalf("before load: %q", console.String())
		}
		if !slices.Equal(cmd.Args, []string{"nerdctl", "load", "--input", vmwire.OfflineImages}) {
			t.Fatalf("load arguments: %q", cmd.Args)
		}
		if cmd.Stdout != os.Stdout || cmd.Stderr != os.Stderr {
			t.Fatal("load output must go directly to the guest console")
		}
		if calls == 1 {
			return fail
		}
		return nil
	}
	flushes := 0
	flush := func(fd int) error {
		var store, opened unix.Stat_t
		if unix.Stat(filepath.Dir(marker), &store) != nil || unix.Fstat(fd, &opened) != nil || store.Dev != opened.Dev || store.Ino != opened.Ino {
			t.Fatal("flush must use the containerd directory")
		}
		flushes++
		if calls != flushes+1 || console.String() != returned {
			t.Fatalf("flush %d after %d loads: %q", flushes, calls, console.String())
		}
		if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("marker before flush: %v", err)
		}
		if flushes == 1 {
			return unix.EIO
		}
		return nil
	}
	seed := func() error { return seedBoxImagesWithSync(marker, &console, load, flush) }
	if err := seed(); !errors.Is(err, fail) || console.String() != returned {
		t.Fatalf("failed load: %q, %v", console.String(), err)
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("marked on failure: %v", err)
	}
	console.Reset()
	if err := seed(); !errors.Is(err, unix.EIO) || console.String() != returned {
		t.Fatalf("failed flush: %q, %v", console.String(), err)
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("marked on flush failure: %v", err)
	}
	for _, want := range []string{
		returned + "yoloctl: offline box images seeded\n",
		probe + "yoloctl: skipping offline box image load (marker present)\n",
	} {
		console.Reset()
		if err := seed(); err != nil || console.String() != want {
			t.Fatalf("got %q, %v, want %q", console.String(), err, want)
		}
	}
	if calls != 3 || flushes != 2 {
		t.Fatalf("loads: %d, flushes: %d", calls, flushes)
	}
}
