package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/controller"
	"github.com/spf13/cobra"
)

// Run the actual local editor with a disposable edit directory. The caller
// supplies the bytes that the editor writes and its final status.
func writeFailingEditFixture(t *testing.T, data []byte, exit string, removeCopy bool) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	input := filepath.Join(t.TempDir(), "edited.yaml")
	if err := os.WriteFile(input, data, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TEST_EDITOR_INPUT", input)
	op := filepath.Join(t.TempDir(), "editor")
	script := "#!/bin/sh\ncat \"$TEST_EDITOR_INPUT\" > \"$1\" || exit 99\n"
	if removeCopy {
		script += "rm \"$1\" || exit 99\n"
	}
	if err := os.WriteFile(op, []byte(script+"exit "+exit+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EDITOR", op)
	return dir
}

func requireRetainedEdit(t *testing.T, dir string, wanted []byte) string {
	t.Helper()
	files, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 {
		t.Fatalf("edited copy missing: %d files in edit directory", len(files))
	}
	path := filepath.Join(dir, files[0].Name())
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, wanted) {
		t.Fatalf("edited bytes lost: read error %v", err)
	}
	return path
}

func TestControllerEditLocalFailureRecovery(t *testing.T) {
	const comment = "# changed YAML comment\n"
	oversized := append([]byte("name: ghost\n"), bytes.Repeat([]byte(comment), controller.MaxDocument/len(comment)+1)...)
	changed := []byte("name: ghost\nimage: new-image:1\n")
	tooLarge := fmt.Sprintf("file exceeds %d bytes", controller.MaxDocument)
	for _, tc := range []struct {
		name, method, editorExit, wantError string
		data                                []byte
		removeCopy, missingEditor, retain   bool
	}{
		{name: "box-editor-exits-nonzero-after-writing", method: "box.edit", editorExit: "7", wantError: "exit status 7", data: changed, retain: true},
		{name: "box-edited-copy-exceeds-document-limit", method: "box.edit", editorExit: "0", wantError: tooLarge, data: oversized, retain: true},
		{name: "box-editor-removes-copy-then-fails", method: "box.edit", editorExit: "7", wantError: "exit status 7", data: changed, removeCopy: true},
		{name: "box-editor-removes-copy-before-read", method: "box.edit", editorExit: "0", wantError: "no such file or directory", data: changed, removeCopy: true},
		{name: "box-editor-fails-without-a-change", method: "box.edit", editorExit: "1", wantError: "exit status 1", data: []byte("name: fixture\n")},
		{name: "box-editor-never-starts", method: "box.edit", editorExit: "0", wantError: "no such file or directory", missingEditor: true},
		{name: "account-editor-exits-nonzero-after-writing", method: "account.edit", editorExit: "7", wantError: "exit status 7", data: []byte("name: fixture\n")},
		{name: "account-edited-copy-exceeds-document-limit", method: "account.edit", editorExit: "0", wantError: tooLarge, data: oversized},
		{name: "account-editor-never-starts", method: "account.edit", editorExit: "0", wantError: "no such file or directory", missingEditor: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := writeFailingEditFixture(t, tc.data, tc.editorExit, tc.removeCopy)
			if tc.missingEditor {
				// A space in TMPDIR would make a missing absolute path a shell command.
				t.Chdir(t.TempDir())
				t.Setenv("EDITOR", "./nonexistent-editor")
			}
			cmd := &cobra.Command{}
			cmd.SetContext(t.Context())
			cmd.SetOut(io.Discard)
			cmd.SetErr(io.Discard)
			calls := 0
			target := controllerTarget{Space: "dev", Call: func(_ context.Context, req controller.Request, streams controller.ClientIO) error {
				calls++
				if req.Method != tc.method+".get" {
					t.Fatalf("failed local edit dispatched %s", req.Method)
				}
				// Use a secret-free account fixture. Neither editor applies it.
				return json.NewEncoder(streams.Out).Encode(editDocument{Revision: "original", Data: []byte("name: fixture\n")})
			}}
			err := editThroughController(cmd, target, tc.method, []string{"fixture"})
			if err == nil || calls != 1 {
				t.Fatalf("local failure returned %v after %d calls", err, calls)
			}
			if !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("expected local failure %q, got %v", tc.wantError, err)
			}
			if tc.retain {
				retained := requireRetainedEdit(t, dir, tc.data)
				if !strings.Contains(err.Error(), "edits kept at "+retained+": ") {
					t.Fatalf("recovery path missing from error: %v", err)
				}
				return
			}
			files, readErr := os.ReadDir(dir)
			if readErr != nil || len(files) != 0 {
				t.Fatalf("failed edit left a copy: %d files, read error %v", len(files), readErr)
			}
			if strings.Contains(err.Error(), "edits kept at ") {
				t.Fatalf("recovery path promised for removed file: %v", err)
			}
		})
	}
}
