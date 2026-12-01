package boxexport

import (
	"os"
	"path/filepath"
	"testing"
)

// Resolve names each effect Copy has: a missing destination is created, an
// existing directory receives the entry or the merge, a regular file is
// replaced only with Overwrite, and the rest refuse.
func TestResolveNamesCopysEffect(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(file, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		dest string
		o    Options
		kind string
	}{
		{filepath.Join(dir, "missing"), Options{}, "create"},
		{filepath.Join(dir, "missing") + "/", Options{}, "refuse"},
		{dir, Options{}, "into"},
		{dir, Options{Contents: true}, "merge"},
		{dir, Options{Contents: true, Overwrite: true}, "merge"},
		{file, Options{}, "refuse"},
		{file, Options{Overwrite: true}, "replace"},
		{file, Options{Contents: true, Overwrite: true}, "refuse"},
		{filepath.Join(dir, "link"), Options{Overwrite: true}, "refuse"},
	} {
		e, err := Resolve(tc.dest, tc.o)
		if err != nil || e.Kind != tc.kind {
			t.Errorf("%s %+v: %+v %v", tc.dest, tc.o, e, err)
		}
	}
}
