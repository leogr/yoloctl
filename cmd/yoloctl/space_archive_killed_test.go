package main

import (
	"io/fs"
	"path/filepath"
	"testing"
)

// filesUnder lists the files a command killed at this moment would leave.
func filesUnder(t *testing.T, dir string) []string {
	t.Helper()
	var files []string
	if err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			files = append(files, path)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return files
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// The unpacked space data holds the sign-ins of its accounts.
func TestAKilledImportLeavesNoSpaceData(t *testing.T) {
	fakeLima(t)
	project, _, err := canonicalizeMountArg(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	archive := hostArchiveFixture(t, project)
	temp := t.TempDir()
	t.Setenv("TMPDIR", temp)
	printed := false
	cmd := newSpaceImportCmd()
	cmd.SetContext(t.Context())
	cmd.SetArgs([]string{"restored", archive, "--backend", "lima", "--preview", "--json"})
	cmd.SetOut(writerFunc(func(p []byte) (int, error) { // the archive is unpacked now
		printed = true
		if left := filesUnder(t, temp); len(left) != 0 {
			t.Errorf("a killed import leaves %v", left)
		}
		return len(p), nil
	}))
	if err := cmd.Execute(); err != nil || !printed {
		t.Fatalf("printed %v: %v", printed, err)
	}
}

func TestAKilledExportLeavesNoHostPart(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	temp := t.TempDir()
	t.Setenv("TMPDIR", temp)
	part, err := writeHostPart(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = part.Close() }()
	if info, err := part.Stat(); err != nil || info.Size() == 0 || info.Mode().Perm() != 0600 {
		t.Fatalf("part: %v %v", info, err)
	}
	if left := filesUnder(t, temp); len(left) != 0 {
		t.Errorf("a killed export leaves %v", left)
	}
}
