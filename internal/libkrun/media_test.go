//go:build libkrun

package libkrun

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/vmwire"
)

func fixtureManifest(t *testing.T) Image {
	t.Helper()
	raw, err := os.ReadFile("testdata/image.json")
	if err != nil {
		t.Fatal(err)
	}
	m, err := decodeImage(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestImageFixture(t *testing.T) {
	m := fixtureManifest(t)
	if err := m.Validate("linux", "amd64", vmwire.Protocol); err != nil {
		t.Fatal(err)
	}
	if got := m.ID(); got != "69861e2c811770dd16ae5af7a497553c637172f888e573be9b580fed8f841cba" {
		t.Fatalf("fixture ID %s", got)
	}
	for _, edit := range []func(*Image){
		func(x *Image) { x.Schema++ },
		func(x *Image) { x.Schema = 1 },
		func(x *Image) { x.HostOS = "darwin" },
		func(x *Image) { x.HostArch = "arm64" },
		func(x *Image) { x.GuestArch = "arm64" },
		func(x *Image) { x.Engine = "firecracker" },
		func(x *Image) { x.GuestProtocol++ },
		func(x *Image) { x.DataDiskGrow = 0 },
		func(x *Image) { x.Recipe = "" },
		func(x *Image) { x.InitSHA256 = strings.ToUpper(x.InitSHA256) },
		func(x *Image) { x.LauncherSHA256 = "abc" },
	} {
		bad := m
		edit(&bad)
		if bad.ID() == m.ID() || bad.Validate("linux", "amd64", vmwire.Protocol) == nil {
			t.Errorf("accepted incompatible image %+v", bad)
		}
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		"{}", string(raw) + "{}", string(raw[:len(raw)-1]),
		`{"schema":1,` + string(raw[1:]), `{"extra":1,` + string(raw[1:]),
		strings.Replace(string(raw), "schema", "Schema", 1),
	} {
		if _, err := decodeImage(strings.NewReader(bad)); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

// Each digest in the fixture names the corresponding file name plus LF.
// Its root is a stand-in for the ext4 produced by the guest builder.
func fixtureMedia(t *testing.T) string {
	t.Helper()
	m := fixtureManifest(t)
	m.HostOS, m.HostArch, m.GuestArch = runtime.GOOS, runtime.GOARCH, runtime.GOARCH
	dir := filepath.Join(t.TempDir(), m.ID())
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "image.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"kernel", "rootfs.ext4", "launcher"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestOpenImageRetainsVerifiedFiles(t *testing.T) {
	dir := fixtureMedia(t)
	files, err := OpenImage(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = files.Close() }()
	if err := os.Rename(filepath.Join(dir, "kernel"), filepath.Join(dir, "old")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("old", filepath.Join(dir, "kernel")); err != nil {
		t.Fatal(err)
	}
	if changed, err := OpenImage(dir); err == nil {
		_ = changed.Close()
		t.Fatal("followed kernel symlink")
	}
	for name, file := range map[string]*os.File{"kernel": files.Kernel, "rootfs.ext4": files.Rootfs, "launcher": files.Launcher} {
		raw, err := io.ReadAll(file)
		if err != nil || string(raw) != name+"\n" {
			t.Fatalf("retained %s: %q, %v", name, raw, err)
		}
	}
}

func TestOpenImageRejectsChangedSelection(t *testing.T) {
	for _, name := range []string{"kernel", "rootfs.ext4", "launcher", "image.json"} {
		dir := fixtureMedia(t)
		if err := os.WriteFile(filepath.Join(dir, name), []byte("wrong"), 0600); err != nil {
			t.Fatal(err)
		}
		if files, err := OpenImage(dir); err == nil {
			_ = files.Close()
			t.Errorf("accepted damaged %s", name)
		} else if !strings.Contains(err.Error(), filepath.Join(dir, name)) || !strings.Contains(err.Error(), "Restore") {
			t.Errorf("missing repair for %s: %v", name, err)
		}
	}
	dir := fixtureMedia(t)
	if f, err := openImage(t.Context(), dir, strings.Repeat("0", 64)); err == nil {
		_ = f.Close()
		t.Error("accepted a different saved identity")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := openImage(ctx, dir, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled open: %v", err)
	}
	absent := filepath.Join(dir, "absent")
	if _, err := OpenImage(absent); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("absent image: %v", err)
	}
	if _, err := os.Lstat(absent); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("read created %s", absent)
	}
}

func TestResolveImageRefusesBeforeWriting(t *testing.T) {
	home := filepath.Join(t.TempDir(), "unused")
	t.Setenv("YOLOCTL_HOME", home)
	src := fixtureMedia(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := ResolveImage(ctx, src); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled selection: %v", err)
	}
	wrong := filepath.Join(filepath.Dir(src), "other")
	if err := os.Rename(src, wrong); err != nil {
		t.Fatal(err)
	}
	damaged := fixtureMedia(t)
	if err := os.WriteFile(filepath.Join(damaged, "rootfs.ext4"), []byte("damaged"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, source := range []string{"", wrong, damaged} {
		if _, err := ResolveImage(t.Context(), source); err == nil {
			t.Errorf("accepted %q", source)
		}
	}
	if _, err := os.Lstat(home); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("invalid input touched image store: %v", err)
	}
}

func TestResolveImagePublishesOnce(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	src := fixtureMedia(t)
	if err := os.Chmod(filepath.Join(src, "launcher"), 0600); err != nil {
		t.Fatal(err)
	}
	root, err := layout.VMImagesDir("libkrun")
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(root, filepath.Base(src))
	type result struct {
		path string
		err  error
	}
	done := make(chan result, 2)
	for range 2 {
		go func() {
			path, err := ResolveImage(t.Context(), src)
			done <- result{path, err}
		}()
	}
	for range 2 {
		if got := <-done; got.path != want || got.err != nil {
			t.Errorf("selection %q, err %v, want %q", got.path, got.err, want)
		}
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() != filepath.Base(want) && entry.Name() != ".prepare.lock" {
			t.Errorf("unexpected default or incomplete media %s", entry.Name())
		}
	}
	launcher := filepath.Join(want, "launcher")
	before, err := os.Stat(launcher)
	if err != nil {
		t.Fatal(err)
	}
	if before.Mode().Perm() != 0500 {
		t.Fatalf("launcher mode %v", before.Mode())
	}
	if got, err := ResolveImage(t.Context(), want); err != nil || got != want {
		t.Fatalf("retry with saved selection: %s %v", got, err)
	}
	if err := os.Chmod(launcher, 0400); err != nil {
		t.Fatal(err)
	}
	if f, err := OpenImage(want); err == nil {
		_ = f.Close()
		t.Error("accepted a non-executable saved launcher")
	}
	if _, err := ResolveImage(t.Context(), src); err == nil ||
		!strings.Contains(err.Error(), "owner execute permission") || !strings.Contains(err.Error(), launcher) {
		t.Errorf("missing launcher remedy: %v", err)
	}
	after, err := os.Stat(launcher)
	if err != nil || !os.SameFile(before, after) || after.Mode().Perm() != 0400 {
		t.Fatalf("damaged selection changed: %v, %v", after, err)
	}
}

func TestInstallImageRechecksSourceBytes(t *testing.T) {
	src := fixtureMedia(t)
	files, err := OpenImage(src)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = files.Close() }()
	if err := os.WriteFile(filepath.Join(src, "kernel"), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := installImage(t.Context(), files, root, filepath.Join(root, files.Image.ID())); err == nil {
		t.Fatal("published changed bytes")
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
		t.Fatalf("failed install left %v: %v", entries, err)
	}
}

func TestResolveImageRetriesStoreSync(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	src := fixtureMedia(t)
	root, err := layout.VMImagesDir("libkrun")
	if err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(root, filepath.Base(src))
	failed := errors.New("store sync failed")
	failSync := func(dir string) error {
		if dir != root {
			t.Fatalf("synced %q, want %q", dir, root)
		}
		return failed
	}
	var first os.FileInfo
	for range 2 {
		if got, err := resolveImage(t.Context(), src, failSync); got != "" || !errors.Is(err, failed) {
			t.Fatalf("sync failure returned %q, %v", got, err)
		}
		info, err := os.Stat(filepath.Join(dest, "rootfs.ext4"))
		if err != nil {
			t.Fatal(err)
		}
		if first != nil && !os.SameFile(first, info) {
			t.Fatal("retry replaced the published root")
		}
		first = info
	}
	if got, err := ResolveImage(t.Context(), src); err != nil || got != dest {
		t.Fatalf("retry returned %q, %v", got, err)
	}
	if info, err := os.Stat(filepath.Join(dest, "rootfs.ext4")); err != nil || !os.SameFile(first, info) {
		t.Fatalf("successful retry changed the root: %v", err)
	}
}

func TestResolveImageNamesDamagedCopy(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	src := fixtureMedia(t)
	dest, err := ResolveImage(t.Context(), src)
	if err != nil {
		t.Fatal(err)
	}
	damaged := filepath.Join(dest, "rootfs.ext4")
	if err := os.Chmod(damaged, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(damaged, 1); err != nil {
		t.Fatal(err)
	}
	for _, source := range []string{src, dest} {
		if _, err := ResolveImage(t.Context(), source); !errors.Is(err, errImageChanged) || !strings.Contains(err.Error(), damaged) ||
			!strings.Contains(err.Error(), "Restore this file") || strings.Contains(err.Error(), "--vm-image") {
			t.Errorf("damaged installed copy via %q: %v", source, err)
		}
	}
	for path, want := range map[string]string{damaged: "r", filepath.Join(src, "rootfs.ext4"): "rootfs.ext4\n"} {
		if raw, err := os.ReadFile(path); err != nil || string(raw) != want {
			t.Errorf("%s changed: %q, %v", path, raw, err)
		}
	}
	if err := os.Rename(damaged, damaged+".old"); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveImage(t.Context(), dest); !errors.Is(err, os.ErrNotExist) || !strings.Contains(err.Error(), damaged) ||
		!strings.Contains(err.Error(), "Restore this file") || strings.Contains(err.Error(), "--vm-image") {
		t.Errorf("missing installed file: %v", err)
	}
	if err := os.Rename(dest, dest+".old"); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenImage(dest); !errors.Is(err, os.ErrNotExist) || !strings.Contains(err.Error(), dest) ||
		!strings.Contains(err.Error(), "Restore this directory") {
		t.Errorf("missing installed directory: %v", err)
	}
	wrong := filepath.Join(filepath.Dir(dest), "other")
	if err := os.Rename(src, wrong); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveImage(t.Context(), wrong); err == nil || !strings.Contains(err.Error(), "--vm-image DIR") ||
		!strings.Contains(err.Error(), filepath.Base(dest)) || strings.Contains(err.Error(), "Restore") {
		t.Errorf("misnamed source: %v", err)
	}
	if _, err := ResolveImage(t.Context(), src); !errors.Is(err, os.ErrNotExist) || !strings.Contains(err.Error(), "--vm-image DIR") ||
		strings.Contains(err.Error(), "Restore") {
		t.Errorf("missing external source: %v", err)
	}
}

func TestOpenImageReportsCompletedReads(t *testing.T) {
	dir := fixtureMedia(t)
	total := 0
	files, err := openImageReporting(t.Context(), dir, filepath.Base(dir), func(n int) {
		if n <= 0 {
			t.Errorf("reported %d bytes", n)
		}
		total += n
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = files.Close() }()
	if want := len("kernel\nrootfs.ext4\nlauncher\n"); total != want {
		t.Errorf("reported %d bytes, want %d", total, want)
	}
}
