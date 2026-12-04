package openshell

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
)

// Use the same on-disk generations and installed pair that the controller's
// filesystem tests create. Both readers must agree on each selection.
func TestRustInstalledMaterial(t *testing.T) {
	peer := os.Getenv("YOLOCTL_RUST_LIBRARY_TEST")
	if peer == "" {
		t.Skip("requires the Rust library test executable")
	}
	for _, name := range []string{"complete", "immutable-record", "install-receipt", "binary-mode", "binary-digest", "extra-member"} {
		t.Run(name, func(t *testing.T) {
			f := newMaterialFixture(t)
			release, rego, archives := installFixture(t)
			root := installTestRoot(t, release)
			uid, gid := os.Geteuid(), os.Getegid()
			if err := installReleaseAt(t.Context(), root, release, runtime.GOARCH, rego, fixtureFetcher(archives), uid, gid); err != nil {
				t.Fatal(err)
			}
			runtimeDir := filepath.Join(root.Name(), "runtime")
			if err := os.Rename(filepath.Join(root.Name(), release.Identity()), runtimeDir); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(runtimeDir, 0700) })
			record, err := json.Marshal(f.record)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root.Name(), "expected-record.json"), record, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root.Name(), "expected-manifest.json"), release.manifest, 0600); err != nil {
				t.Fatal(err)
			}
			switch name {
			case "immutable-record":
				err = os.WriteFile(f.path("record.json"), append(record, '\n'), 0600)
			case "install-receipt", "binary-digest":
				path, mode := filepath.Join(runtimeDir, "install.json"), os.FileMode(0444)
				if name == "binary-digest" {
					path, mode = filepath.Join(runtimeDir, "openshell-supervisor"), 0555
				}
				raw, readErr := os.ReadFile(path)
				if readErr != nil {
					t.Fatal(readErr)
				}
				if err := os.Chmod(path, 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, append(raw, '\n'), 0600); err != nil {
					t.Fatal(err)
				}
				err = os.Chmod(path, mode)
			case "binary-mode":
				err = os.Chmod(filepath.Join(runtimeDir, "openshell-supervisor"), 0755)
			case "extra-member":
				if err := os.Chmod(runtimeDir, 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(runtimeDir, "unexpected"), []byte("fixture"), 0600); err != nil {
					t.Fatal(err)
				}
				err = os.Chmod(runtimeDir, 0555)
			}
			if err != nil {
				t.Fatal(err)
			}
			_, materialErr := readRuntimeMaterialAt(f.root, release, f.record.Launch.HelperLaunch(), f.owners)
			metadata, err := json.Marshal(installedRecord{release.Identity(), runtime.GOARCH, f.record.Artifacts, release.pins.RegoSHA256})
			if err != nil {
				t.Fatal(err)
			}
			pairErr := verifyInstalledAt(root, "runtime", metadata, f.record.Artifacts, runtime.GOARCH, rego, release.manifest, uid, gid)
			accepted := materialErr == nil && pairErr == nil
			if accepted != (name == "complete") {
				t.Fatal("unexpected reference result", materialErr, pairErr)
			}
			got := rustLibraryFixture(t, peer, root.Name(), "installed::tests::controller_material", "YOLOCTL_TEST_NATIVE="+f.root.Name())
			if got != strconv.FormatBool(accepted) {
				t.Fatalf("material acceptance: Rust %s, controller %t", got, accepted)
			}
		})
	}
}

// Inspect the host shell and the static helper test ELF without running the
// inspected program. The selected loader includes its library versions.
func TestRustELFLoaderContract(t *testing.T) {
	peer := os.Getenv("YOLOCTL_RUST_LIBRARY_TEST")
	if peer == "" {
		t.Skip("requires the Rust library test executable")
	}
	for _, path := range []string{peer, "/bin/sh"} {
		t.Run(filepath.Base(path), func(t *testing.T) {
			file, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = file.Close() }()
			expected, err := ELFContract(file, runtime.GOARCH)
			if err != nil {
				t.Fatal(err)
			}
			got := rustLibraryFixture(t, peer, t.TempDir(), "elf::tests::selected_loader", "YOLOCTL_TEST_ELF="+path)
			if got != expected {
				t.Fatalf("ELF loader: Rust %q, controller %q", got, expected)
			}
		})
	}
}

func rustLibraryFixture(t *testing.T, peer, dir, test, fixture string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), peer, "--exact", test, "--ignored")
	cmd.Dir = dir
	if fixture != "" {
		cmd.Env = append(os.Environ(), fixture)
	}
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Rust fixture: %v\n%s", err, output)
	}
	result, err := os.ReadFile(filepath.Join(dir, "rust-result"))
	if err != nil {
		t.Fatal(err)
	}
	return string(result)
}
