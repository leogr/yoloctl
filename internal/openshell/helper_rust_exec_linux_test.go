package openshell

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The Rust child execs an unprivileged observer with the qualified program's
// argv and environment. Mounts and credential changes need the isolated space.
func TestRustFinalExec(t *testing.T) {
	peer := os.Getenv("YOLOCTL_RUST_LIBRARY_TEST")
	if peer == "" || os.Getenv("YOLOCTL_RUST_SPAWN_TEST") == "" {
		t.Skip("requires the Rust library and process observation fixtures")
	}
	ref := newMaterialFixture(t).record.Launch
	for _, tc := range []struct {
		name                       string
		role                       runtimeChildRole
		main, readOnly, unconfined bool
		shell                      string
	}{
		{"idle", runtimeSupervisor, false, false, false, ""},
		{"idle-readonly", runtimeSupervisor, false, true, true, ""},
		{"main-first-bash", runtimeSupervisor, true, false, false, "all"},
		{"main-second-bash", runtimeSupervisor, true, true, false, "second"},
		{"main-sh", runtimeSupervisor, true, false, true, "sh"},
		{"main-symlink", runtimeSupervisor, true, true, true, "link"},
		{"main-missing-shell", runtimeSupervisor, true, false, false, ""},
		{"boundary-confined", runtimeBoundary, false, false, false, ""},
		{"boundary-unconfined", runtimeBoundary, true, true, true, ""},
		{"invalid-control-environment", runtimeBoundary, true, false, false, ""},
		{"invalid-workload-id", runtimeBoundary, false, false, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			image := filepath.Join(dir, "image")
			prepareExecShells(t, image, tc.shell)
			config := ref
			config.MainLauncher, config.WorkspaceReadOnly, config.UnconfinedNetwork = tc.main, tc.readOnly, tc.unconfined
			config.Workdir, config.UID, config.GID = "/workdir/Project A&B/é", 1042, 2042
			sealed := []string{"EMPTY=", "HOME=/home/image", "IMAGE_VALUE=one=two", "PATH=/image/bin"}
			if tc.name == "invalid-workload-id" {
				config.UID = 0
			}
			if tc.name == "invalid-control-environment" {
				sealed = []string{"OPENSHELL_TEST=unexpected"}
			}
			for name, obj := range map[string]any{"launch.json": config, "env.json": sealed} {
				raw, err := json.Marshal(obj)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, name), raw, 0600); err != nil {
					t.Fatal(err)
				}
			}
			var flags, environment, shell []string
			var err error
			binary := ArtifactProjection + "/openshell-supervisor"
			if tc.role == runtimeSupervisor {
				if config.MainLauncher {
					shell, err = launcherShell(func(name string) (os.FileInfo, error) {
						return os.Stat(filepath.Join(image, name))
					})
				}
				if err == nil {
					flags, err = config.SupervisorArgs(shell)
				}
				environment = SupervisorEnvironment()
			} else {
				binary = ArtifactProjection + "/openshell-sandbox"
				flags, err = config.BoundaryArgs()
				if err == nil {
					environment, err = runtimeBoundaryEnvironment(sealed)
				}
			}
			raw := rustLibraryFixture(t, peer, dir, "final_exec::tests::controller_exec", "YOLOCTL_TEST_ROLE="+string(tc.role))
			if err != nil {
				if raw != "null" {
					t.Fatalf("refused reference launch reached exec: %s", tc.name)
				}
				return
			}
			if raw == "null" {
				t.Fatal("valid launch refused")
			}
			var got struct {
				Argv  []string
				Env   map[string]string
				Cwd   string
				Extra []int
			}
			if err := json.Unmarshal([]byte(raw), &got); err != nil {
				t.Fatal(err)
			}
			wantEnv := make(map[string]string, len(environment))
			for _, entry := range environment {
				k, v, _ := strings.Cut(entry, "=")
				wantEnv[k] = v
			}
			if !slices.Equal(got.Argv, append([]string{binary}, flags...)) || !maps.Equal(got.Env, wantEnv) || got.Cwd != "/" || len(got.Extra) != 0 {
				t.Fatalf("unexpected final process argv, environment, cwd or descriptors for %s", tc.name)
			}
		})
	}
}

func prepareExecShells(t *testing.T, image, layout string) {
	t.Helper()
	for _, name := range []string{"bin", "usr/bin"} {
		if err := os.MkdirAll(filepath.Join(image, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	file := func(name string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(image, name), nil, mode); err != nil {
			t.Fatal(err)
		}
	}
	switch layout {
	case "all":
		file("bin/bash", 0700)
		file("usr/bin/bash", 0700)
		file("bin/sh", 0700)
	case "second":
		file("bin/bash", 0600)
		file("usr/bin/bash", 0700)
		file("bin/sh", 0700)
	case "sh":
		if err := os.Mkdir(filepath.Join(image, "bin/bash"), 0700); err != nil {
			t.Fatal(err)
		}
		file("bin/sh", 0700)
	case "link":
		file("usr/bin/bash", 0700)
		if err := os.Symlink("../usr/bin/bash", filepath.Join(image, "bin/bash")); err != nil {
			t.Fatal(err)
		}
	}
}
