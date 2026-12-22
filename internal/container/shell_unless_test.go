package container

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// Only the answer alone, from a command that ended well, counts as the answer.
func TestShellUnless(t *testing.T) {
	for _, tc := range []struct {
		name, script, stdout string
		answer, fails        bool
	}{
		{"answer", "echo busy", "", true, false},
		{"answer and failure", "echo busy; exit 1", "busy\n", false, true},
		{"answer among other output", "echo added; echo busy", "added\nbusy\n", false, false},
		{"other output", "echo added", "added\n", false, false},
		{"nothing", "true", "", false, false},
		{"failure", "echo half; exit 1", "half\n", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("YOLOCTL_HOME", t.TempDir())
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			if err := os.WriteFile(filepath.Join(dir, "limactl"), []byte("#!/bin/sh\necho note >&2\n"+tc.script+"\n"), 0o700); err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			answer, err := NewWithOutput("fixture", &stdout, &stderr).ShellUnless(t.Context(), "busy", "install")
			if answer != tc.answer || (err != nil) != tc.fails || stdout.String() != tc.stdout || stderr.String() != "note\n" {
				t.Fatalf("answer %v, %v, stdout %q, stderr %q", answer, err, stdout.String(), stderr.String())
			}
		})
	}
}
