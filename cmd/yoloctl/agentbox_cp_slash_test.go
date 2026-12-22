package main

import (
	"archive/tar"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// `box cp coder:/tmp/a.txt backup/` copies into the folder backup, as cp does.
// Without that folder it neither creates a file named backup nor, with
// --overwrite, replaces one.
func TestBoxCPFinalSlashNamesAFolder(t *testing.T) {
	savedAllowed, savedStream := boxCPAllowed, boxCPStream
	t.Cleanup(func() { boxCPAllowed, boxCPStream = savedAllowed, savedStream })
	boxCPAllowed = func() error { return nil }
	boxCPStream = func(_ context.Context, _ string, _ boxFilesRequest, out, _ io.Writer) error {
		w := tar.NewWriter(out)
		if err := w.WriteHeader(&tar.Header{Name: "a.txt", Typeflag: tar.TypeReg, Mode: 0o644, Size: 3}); err != nil {
			return err
		}
		if _, err := io.WriteString(w, "new"); err != nil {
			return err
		}
		return w.Close()
	}
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv("HOME", root)
	backup := filepath.Join(root, "backup")
	copyTo := func(args ...string) error {
		cmd := newAgentboxCPCmd()
		cmd.SetArgs(append([]string{"coder:/tmp/a.txt", "--space", "test"}, args...))
		cmd.SetOut(io.Discard)
		cmd.SetErr(io.Discard)
		return cmd.ExecuteContext(t.Context())
	}
	spellings := []string{"backup/", "backup/.", "~/backup/", backup + "/"}
	refused := func(state, dest string, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "destination directory must already exist") {
			t.Errorf("%s, %s: %v", state, dest, err)
		}
	}
	for _, dest := range spellings {
		refused("nothing there", dest, copyTo(dest))
		if _, err := os.Lstat(backup); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s created something: %v", dest, err)
		}
	}
	if err := os.WriteFile(backup, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, dest := range spellings {
		refused("a file there", dest, copyTo(dest, "--overwrite"))
		if got, err := os.ReadFile(backup); err != nil || string(got) != "old" {
			t.Fatalf("%s changed the file: %q %v", dest, got, err)
		}
	}
	// Without the slash, --overwrite still replaces the file.
	if err := copyTo("backup", "--overwrite"); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(backup); err != nil || string(got) != "new" {
		t.Fatalf("backup: %q %v", got, err)
	}
	if err := os.Remove(backup); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(backup, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, dest := range spellings {
		if err := copyTo(dest, "--overwrite"); err != nil {
			t.Fatalf("into the folder, %s: %v", dest, err)
		}
	}
	if got, err := os.ReadFile(filepath.Join(backup, "a.txt")); err != nil || string(got) != "new" {
		t.Fatalf("the copy: %q %v", got, err)
	}
}
