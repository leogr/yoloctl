package openshell

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"syscall"
	"testing"
)

func TestRustSharedDirectories(t *testing.T) {
	peer := os.Getenv("YOLOCTL_RUST_LIBRARY_TEST")
	if peer == "" {
		t.Skip("requires the Rust library test executable")
	}
	for _, existing := range []string{"fresh", "runtime-control", "runtime-supervisor"} {
		t.Run(existing, func(t *testing.T) {
			var snapshots []map[string]os.FileMode
			for _, family := range []string{"go", "rust"} {
				dir := t.TempDir()
				status := filepath.Join(dir, "status")
				if err := os.Mkdir(status, 0700); err != nil {
					t.Fatal(err)
				}
				if existing != "fresh" {
					leaf := filepath.Join(status, existing)
					if err := os.Mkdir(leaf, 0700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(leaf, "retained"), []byte("keep"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				if family == "rust" {
					got := rustLibraryFixture(t, peer, dir, "handoff::tests::prepare_directories", "")
					if got != strconv.FormatBool(existing == "fresh") {
						t.Fatalf("unexpected preparation result %s", got)
					}
				} else {
					parent, err := os.Open(status)
					if err != nil {
						t.Fatal(err)
					}
					shared, err := prepareRuntimeSharedAt(parent, os.Geteuid(), os.Getegid())
					_ = parent.Close()
					if (err == nil) != (existing == "fresh") {
						t.Fatalf("unexpected reference result %v", err)
					}
					if err == nil {
						if err := shared.close(); err != nil {
							t.Fatal(err)
						}
					}
				}
				leaves := map[string]os.FileMode{}
				err := filepath.WalkDir(status, func(name string, entry fs.DirEntry, err error) error {
					if err != nil {
						return err
					}
					info, err := entry.Info()
					if err != nil {
						return err
					}
					stat := info.Sys().(*syscall.Stat_t)
					if stat.Uid != uint32(os.Geteuid()) || stat.Gid != uint32(os.Getegid()) {
						t.Fatal("unexpected leaf owner", name)
					}
					rel, err := filepath.Rel(status, name)
					leaves[rel] = info.Mode()
					return err
				})
				if err != nil {
					t.Fatal(err)
				}
				if existing != "fresh" {
					raw, err := os.ReadFile(filepath.Join(status, existing, "retained"))
					if err != nil || string(raw) != "keep" {
						t.Fatal("existing data changed", err)
					}
				}
				snapshots = append(snapshots, leaves)
			}
			if !reflect.DeepEqual(snapshots[0], snapshots[1]) {
				t.Fatalf("directory layouts differ: Go %v Rust %v", snapshots[0], snapshots[1])
			}
		})
	}
}

func TestRustChildSources(t *testing.T) {
	peer := os.Getenv("YOLOCTL_RUST_LIBRARY_TEST")
	if peer == "" {
		t.Skip("requires the Rust library test executable")
	}
	for _, tc := range []struct {
		name string
		role runtimeChildRole
		ok   bool
	}{
		{"supervisor", runtimeSupervisor, true},
		{"boundary", runtimeBoundary, true},
		{"boundary-with-run", runtimeBoundary, false},
		{"supervisor-without-run", runtimeSupervisor, false},
		{"replaced-control", runtimeSupervisor, false},
		{"symlink-control", runtimeBoundary, false},
		{"changed-run-mode", runtimeSupervisor, false},
		{"wrong-artifacts", runtimeBoundary, false},
		{"changed-artifact-mode", runtimeSupervisor, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			status := filepath.Join(dir, "status")
			artifacts := filepath.Join(dir, "artifacts")
			for _, path := range []string{status, artifacts} {
				if err := os.Mkdir(path, 0700); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Chmod(artifacts, 0555); err != nil {
				t.Fatal(err)
			}
			s, err := os.Open(status)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = s.Close() }()
			shared, err := prepareRuntimeSharedAt(s, os.Geteuid(), os.Getegid())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = shared.close() }()
			pair, err := os.Open(artifacts)
			if err != nil {
				t.Fatal(err)
			}
			defer func(f *os.File) { _ = f.Close() }(pair)
			ordinary, err := os.CreateTemp(dir, "ordinary")
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = ordinary.Close() }()

			run := shared.supervisorRun
			if tc.role == runtimeBoundary {
				run = shared.control
			}
			switch tc.name {
			case "boundary-with-run":
				run = shared.supervisorRun
			case "supervisor-without-run":
				run = shared.control
			case "replaced-control", "symlink-control":
				path := filepath.Join(status, "runtime-control")
				if err := os.Rename(path, path+".old"); err != nil {
					t.Fatal(err)
				}
				if tc.name == "symlink-control" {
					err = os.Symlink(path+".old", path)
				} else {
					if err := os.Mkdir(path, 0700); err != nil {
						t.Fatal(err)
					}
					err = os.Chmod(path, 0711)
				}
			case "changed-run-mode":
				err = shared.supervisorRun.Chmod(0755)
			case "wrong-artifacts":
				// An unrelated directory with the expected mode and owner.
				if err := os.Chmod(status, 0555); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(status, 0700) })
				pair = s
			case "changed-artifact-mode":
				err = pair.Chmod(0755)
			}
			if err != nil {
				t.Fatal(err)
			}

			cmd := exec.CommandContext(t.Context(), peer, "--exact", "handoff::tests::inherited_directories", "--ignored")
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "YOLOCTL_TEST_ROLE="+string(tc.role))
			cmd.ExtraFiles = []*os.File{ordinary, shared.control, run, pair}
			if raw, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("Rust receiver: %v\n%s", err, raw)
			}
			raw, err := os.ReadFile(filepath.Join(dir, "rust-result"))
			if err != nil || string(raw) != strconv.FormatBool(tc.ok) {
				t.Fatalf("receiver result %q: %v", raw, err)
			}
		})
	}
}
