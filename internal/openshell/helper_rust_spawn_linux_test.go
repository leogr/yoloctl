package openshell

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"syscall"
	"testing"
)

// The Rust fixture uses the private launch routine to exec its own ELF. The
// extra files are ordinary fixture files. Full sealed, root PID 1 startup
// requires the isolated runtime.
func TestRustPrivateSpawn(t *testing.T) {
	peer := os.Getenv("YOLOCTL_RUST_SPAWN_TEST")
	if peer == "" {
		t.Skip("requires the standalone Rust spawn test executable")
	}
	f := newMaterialFixture(t)
	launch := f.record.Launch.HelperLaunch()
	launch.Workdir = "/workdir/project A&B/é"
	fixed, err := launch.Args()
	if err != nil {
		t.Fatal(err)
	}
	for _, role := range []runtimeChildRole{runtimeSupervisor, runtimeBoundary, "runtime"} {
		layouts := []string{"direct", "reversed", "high", "stdin-source"}
		if role == "runtime" {
			layouts = []string{"direct"}
		}
		for _, layout := range layouts {
			t.Run(string(role)+"/"+layout, func(t *testing.T) {
				dir := t.TempDir()
				var sources []*os.File
				var ids [][2]uint64
				for _, name := range []string{"authority", "control", "run", "artifacts"} {
					path := filepath.Join(dir, name)
					if name == "authority" {
						if err := os.WriteFile(path, []byte("fixture payload"), 0600); err != nil {
							t.Fatal(err)
						}
					} else if err := os.Mkdir(path, 0700); err != nil {
						t.Fatal(err)
					}
					file, err := os.Open(path)
					if err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { _ = file.Close() })
					st, err := file.Stat()
					if err != nil {
						t.Fatal(err)
					}
					stat := st.Sys().(*syscall.Stat_t)
					ids = append(ids, [2]uint64{uint64(stat.Dev), stat.Ino})
					sources = append(sources, file)
				}
				if role == runtimeBoundary {
					ids[2] = ids[1]
				}
				cmd := exec.CommandContext(t.Context(), peer, append([]string{"--parent", string(role), layout}, fixed[3:]...)...)
				cmd.Dir = dir
				cmd.Env = []string{"FROM_IMAGE=boundary-only", "OPENSHELL_TEST=parent-only"}
				cmd.Stdin = bytes.NewBufferString("parent standard input")
				cmd.ExtraFiles = slices.Clone(sources)
				switch layout {
				case "stdin-source":
					cmd.Stdin = sources[0]
				case "reversed":
					slices.Reverse(cmd.ExtraFiles)
				case "high":
					cmd.ExtraFiles = append([]*os.File{sources[0], sources[0], sources[0], sources[0]}, cmd.ExtraFiles...)
				}
				var stdout, stderr bytes.Buffer
				cmd.Stdout, cmd.Stderr = &stdout, &stderr
				err = cmd.Run()
				if role == "runtime" {
					if err != nil || stdout.Len() != 0 || stderr.Len() != 0 {
						t.Fatalf("unexpected result for a refused role: %v, %q, %q", err, &stdout, &stderr)
					}
					return
				}
				var exit *exec.ExitError
				expectedExit := 23
				if role == runtimeBoundary {
					expectedExit = 37
				}
				if !errors.As(err, &exit) || exit.ExitCode() != expectedExit || stderr.String() != "child stderr\n" {
					t.Fatalf("private process result %v, stderr %q", err, &stderr)
				}
				var seen struct {
					Argv  []string
					Env   map[string]string
					Cwd   string
					Stdin string
					Files [][2]uint64
					Extra []int
				}
				if err := json.Unmarshal(stdout.Bytes(), &seen); err != nil {
					t.Fatal(err)
				}
				want := slices.Clone(fixed)
				want[0], want[2] = "/proc/self/exe", string(role)
				if !slices.Equal(seen.Argv, want) ||
					!reflect.DeepEqual(seen.Env, map[string]string{"LC_ALL": "C", "PATH": "/usr/bin:/bin"}) ||
					seen.Cwd != "/" || seen.Stdin != "/dev/null" || len(seen.Extra) != 0 ||
					!slices.Equal(seen.Files, ids) {
					t.Fatalf("unexpected re-exec observation %+v", seen)
				}
			})
		}
	}
}
