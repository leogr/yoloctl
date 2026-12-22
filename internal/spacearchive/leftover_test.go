package spacearchive

import (
	"archive/tar"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const writerLeftover = ".yoloctl-00112233445566778899aabbccddeeff.tmp"

// A power cut while a declaration is saved leaves the writer's temporary file
// beside it. The export skips it and leaves it there; every other unknown entry
// is still refused.
func TestExportSkipsTheLeftoverOfACutSave(t *testing.T) {
	for _, kind := range []string{"accounts", "boxes"} {
		t.Run(kind, func(t *testing.T) {
			disk, boot := fixture(t)
			boot.UID, boot.GID = os.Getuid(), os.Getgid()
			clean, err := readDeclarations(disk, boot)
			if err != nil {
				t.Fatal(err)
			}
			leftover := filepath.Join(disk, "config", kind, writerLeftover)
			if err := os.WriteFile(leftover, []byte("cut: sho"), 0o600); err != nil {
				t.Fatal(err)
			}
			state := stateFile(t)
			if err := WriteState(t.Context(), state, disk, boot); err != nil {
				t.Fatalf("export beside a cut save: %v", err)
			}
			got, err := readDeclarations(disk, boot)
			if err != nil || len(got.Accounts) != len(clean.Accounts) || len(got.Boxes) != len(clean.Boxes) {
				t.Fatalf("declarations changed: %v", err)
			}
			if _, err := state.Seek(0, io.SeekStart); err != nil {
				t.Fatal(err)
			}
			for tr := tar.NewReader(state); ; {
				h, err := tr.Next()
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				raw, err := io.ReadAll(tr)
				if err != nil {
					t.Fatal(err)
				}
				if strings.Contains(h.Name, ".yoloctl-") || strings.Contains(string(raw), "cut: sho") {
					t.Errorf("the archive carries the leftover in %s", h.Name)
				}
			}
			if raw, err := os.ReadFile(leftover); err != nil || string(raw) != "cut: sho" {
				t.Errorf("the export touched the leftover: %q, %v", raw, err)
			}
			if err := os.Remove(leftover); err != nil {
				t.Fatal(err)
			}

			refused := map[string]func(string) error{
				writerLeftover: func(p string) error { return os.Symlink("trial.yaml", p) },
				".yoloctl-ffeeddccbbaa99887766554433221100.tmp": func(p string) error { return os.Mkdir(p, 0o700) },
				".yoloctl-0011.tmp":                             func(p string) error { return os.WriteFile(p, nil, 0o600) },
				strings.ToUpper(writerLeftover[:41]) + ".tmp":   func(p string) error { return os.WriteFile(p, nil, 0o600) },
				"broken.yaml": func(p string) error { return os.WriteFile(p, []byte("{"), 0o600) },
			}
			for name, create := range refused {
				p := filepath.Join(disk, "config", kind, name)
				if err := create(p); err != nil {
					t.Fatal(err)
				}
				if err := WriteState(t.Context(), stateFile(t), disk, boot); err == nil {
					t.Errorf("the export accepted %s", name)
				}
				if err := os.Remove(p); err != nil {
					t.Fatal(err)
				}
			}
			if err := WriteState(t.Context(), stateFile(t), disk, boot); err != nil {
				t.Errorf("after the damage is gone: %v", err)
			}
		})
	}
}
