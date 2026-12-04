package openshell

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

func TestRustChildView(t *testing.T) {
	peer := os.Getenv("YOLOCTL_RUST_LIBRARY_TEST")
	if peer == "" {
		t.Skip("requires the Rust library test executable")
	}
	f := newMaterialFixture(t)
	material, err := readRuntimeMaterialAt(f.root, f.release, f.record.Launch.HelperLaunch(), f.owners)
	if err != nil {
		t.Fatal(err)
	}
	for _, role := range []runtimeChildRole{runtimeSupervisor, runtimeBoundary} {
		for _, fault := range []string{"complete", "occupied", "changed", "missing", "control-refused"} {
			t.Run(string(role)+"/"+fault, func(t *testing.T) {
				dir := t.TempDir()
				for _, leaf := range []string{"artifacts", "control", "run", "view"} {
					if err := os.Mkdir(filepath.Join(dir, leaf), 0700); err != nil {
						t.Fatal(err)
					}
				}
				payload, err := material.childPayload(role)
				if err != nil {
					t.Fatal(err)
				}
				for name, obj := range map[string]any{"payload.json": payload, "record.json": f.record} {
					raw, err := json.Marshal(obj)
					if err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(dir, name), raw, 0600); err != nil {
						t.Fatal(err)
					}
				}
				raw := rustLibraryFixture(t, peer, dir, "views::tests::controller_view", "YOLOCTL_TEST_VIEW="+string(role)+"/"+fault)
				var result struct {
					Accepted bool
					Mounts   []struct {
						Path     string
						Bind     bool
						Dev, Ino uint64
						Flags    uint32
					}
				}
				if err := json.Unmarshal([]byte(raw), &result); err != nil {
					t.Fatal(err)
				}
				if result.Accepted != (fault == "complete") {
					t.Fatal("unexpected child view result", result.Accepted)
				}
				config, mode := "supervisor/config", uint32(0400)
				if role == runtimeBoundary {
					config, mode = "channel/sandbox", 0600
				}
				if !result.Accepted {
					if fault != "control-refused" {
						names, err := runtimeChildFiles(role)
						if err != nil {
							t.Fatal(err)
						}
						member := filepath.Join(dir, "view", config, filepath.Base(names[1]))
						if fault == "occupied" {
							got, err := os.ReadFile(member)
							if err != nil || string(got) != "keep" {
								t.Fatalf("occupied member changed: %s", member)
							}
						} else if _, err := os.Lstat(member); !errors.Is(err, fs.ErrNotExist) {
							t.Fatalf("expected refused member %s to be absent, got %v", member, err)
						}
					}
					return
				}
				base := uint32(unix.MS_NODEV | unix.MS_NOSUID)
				control := base | unix.MS_NOEXEC
				if role == runtimeBoundary {
					control |= unix.MS_RDONLY
				}
				type mount struct {
					from, to string
					flags    uint32
					bind     bool
				}
				mounts := []mount{
					{"artifacts", ArtifactProjection, base | unix.MS_RDONLY, false},
					{"control", filepath.Dir(controlSocket), control, false},
				}
				tree := map[string]fs.FileMode{
					"runtime": fs.ModeDir | 0700, "channel": fs.ModeDir | 0711,
					"channel/control": fs.ModeDir | 0711, "channel/control/supervisor": fs.ModeDir | 0700,
				}
				if role == runtimeSupervisor {
					mounts = append(mounts, mount{"run", "/.openshell/supervisor/run", base | unix.MS_NOEXEC, false})
					tree["supervisor"], tree[config], tree["supervisor/run"] = fs.ModeDir|0711, fs.ModeDir|0700, fs.ModeDir|0700
				} else {
					mounts = append(mounts, mount{"view/boundary-ca", boundaryCARoot, base | unix.MS_NOEXEC, true})
					tree[config], tree["boundary-ca"] = fs.ModeDir|0700, fs.ModeDir|0755
				}
				if len(result.Mounts) != len(mounts) {
					t.Fatalf("unexpected mount requests %+v", result.Mounts)
				}
				for i, expect := range mounts {
					s, err := os.Stat(filepath.Join(dir, expect.from))
					if err != nil {
						t.Fatal(err)
					}
					st := s.Sys().(*syscall.Stat_t)
					got := result.Mounts[i]
					if got.Path != expect.to || got.Bind != expect.bind || got.Flags != expect.flags || got.Dev != uint64(st.Dev) || got.Ino != st.Ino {
						t.Fatalf("mount request %d: %+v", i, got)
					}
				}
				compareChildViewFiles(t, dir, config, mode, payload, tree)
				checkChildViewInventory(t, filepath.Join(dir, "view"), tree)
			})
		}
	}
}

func compareChildViewFiles(t *testing.T, dir, config string, mode uint32, payload runtimeChildPayload, tree map[string]fs.FileMode) {
	t.Helper()
	reference, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reference.Close() }()
	uid, gid := os.Geteuid(), os.Getegid()
	if err := createViewPath(reference, "config", 0700, uid, gid); err != nil {
		t.Fatal(err)
	}
	if err := writeRuntimeViewFiles(reference, payload, string(payload.Role), "config", uid, gid, mode); err != nil {
		t.Fatal(err)
	}
	refConfig := filepath.Join(reference.Name(), "config")
	entries, err := os.ReadDir(refConfig)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(config, entry.Name())
		tree[path] = info.Mode()
		original, err := os.ReadFile(filepath.Join(refConfig, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(dir, "view", path))
		if err != nil || !bytes.Equal(got, original) {
			t.Fatalf("view member %s differs", path)
		}
	}
}

func checkChildViewInventory(t *testing.T, view string, tree map[string]fs.FileMode) {
	t.Helper()
	observed := map[string]fs.FileMode{}
	err := filepath.WalkDir(view, func(name string, entry fs.DirEntry, err error) error {
		if err != nil || name == view {
			return err
		}
		st, err := entry.Info()
		if err != nil {
			return err
		}
		stat := st.Sys().(*syscall.Stat_t)
		if stat.Uid != uint32(os.Geteuid()) || stat.Gid != uint32(os.Getegid()) {
			t.Fatalf("unexpected owner on %s", name)
		}
		rel, err := filepath.Rel(view, name)
		observed[rel] = st.Mode()
		return err
	})
	if err != nil || !reflect.DeepEqual(observed, tree) {
		t.Fatalf("view inventory %+v, want %+v: %v", observed, tree, err)
	}
}

func TestRustCAMountpoint(t *testing.T) {
	peer := os.Getenv("YOLOCTL_RUST_LIBRARY_TEST")
	if peer == "" {
		t.Skip("requires the Rust library test executable")
	}
	for _, kind := range []string{"fresh", "existing", "writable", "file", "symlink"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			for _, name := range []string{"rust-run", "go-run"} {
				run := filepath.Join(dir, name)
				if err := os.Mkdir(run, 0700); err != nil {
					t.Fatal(err)
				}
				leaf := filepath.Join(run, filepath.Base(boundaryCARoot))
				var err error
				switch kind {
				case "existing", "writable":
					if err = os.Mkdir(leaf, 0700); err == nil && kind == "writable" {
						err = os.Chmod(leaf, 0777)
					}
				case "file":
					err = os.WriteFile(leaf, []byte("keep"), 0600)
				case "symlink":
					err = os.Symlink(".", leaf)
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			run, err := os.Open(filepath.Join(dir, "go-run"))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = run.Close() }()
			ok := ensureBoundaryCAMountpoint(run, uint32(os.Geteuid()), uint32(os.Getegid())) == nil
			got := rustLibraryFixture(t, peer, dir, "views::tests::controller_ca_mountpoint", "")
			if got != strconv.FormatBool(ok) || ok != (kind == "existing" || kind == "fresh") {
				t.Fatal("CA mountpoint result", got, ok)
			}
			for _, path := range []string{"", filepath.Base(boundaryCARoot)} {
				want, err := os.Lstat(filepath.Join(dir, "go-run", path))
				if err != nil {
					t.Fatal(err)
				}
				seen, err := os.Lstat(filepath.Join(dir, "rust-run", path))
				if err != nil || seen.Mode() != want.Mode() {
					t.Fatal("CA directory or mountpoint changed", path, err)
				}
			}
		})
	}
}
