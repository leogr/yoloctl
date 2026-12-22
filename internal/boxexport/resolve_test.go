package boxexport

import (
	"os"
	"path/filepath"
	"testing"
)

// Resolve names each effect Copy has, on the path Copy publishes: a missing
// destination or entry is created, an existing directory is merged into, a
// regular file is replaced only with Overwrite, and the rest refuse, a
// missing parent folder included.
func TestResolveNamesCopysEffect(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(file, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "out", "results"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "out", "report.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out")
	for _, tc := range []struct {
		dest  string
		o     Options
		child string
		kind  string
		path  string
	}{
		{filepath.Join(dir, "missing"), Options{}, "report.txt", "create", filepath.Join(dir, "missing")},
		{filepath.Join(dir, "missing") + "/", Options{}, "report.txt", "refuse", ""},
		{filepath.Join(dir, "no-folder", "report.txt"), Options{}, "report.txt", "refuse", ""},
		{out, Options{}, "new.txt", "create", filepath.Join(out, "new.txt")},
		{out, Options{Overwrite: true}, "results", "merge", filepath.Join(out, "results")},
		{out, Options{}, "report.txt", "refuse", ""},
		{out, Options{Overwrite: true}, "report.txt", "replace", filepath.Join(out, "report.txt")},
		{out, Options{Contents: true}, "", "merge", out},
		{file, Options{}, "x", "refuse", ""},
		{file, Options{Overwrite: true}, "x", "replace", file},
		{file + "/", Options{Overwrite: true}, "x", "refuse", ""},
		{out + "/", Options{}, "new.txt", "create", filepath.Join(out, "new.txt")},
		{file, Options{Contents: true, Overwrite: true}, "", "refuse", ""},
		{filepath.Join(dir, "link"), Options{Overwrite: true}, "x", "refuse", ""},
	} {
		e, err := Resolve(tc.dest, tc.o, tc.child)
		if err != nil || e.Kind != tc.kind || tc.path != "" && e.Path != tc.path {
			t.Errorf("%s %+v %s: %+v %v", tc.dest, tc.o, tc.child, e, err)
		}
	}
}
