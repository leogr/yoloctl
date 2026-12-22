package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/layout"
)

func TestDestroyReportsManifestRemovalFailure(t *testing.T) {
	for _, valid := range []bool{true, false} {
		t.Run(fmt.Sprint(valid), func(t *testing.T) {
			if os.Geteuid() == 0 {
				t.Skip("root can unlink a file in a read-only directory")
			}
			t.Setenv("YOLOCTL_HOME", t.TempDir())
			manifest, err := layout.BoxPath("work", "coder")
			if err != nil {
				t.Fatal(err)
			}
			dir := filepath.Dir(manifest)
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			raw := "invalid: ["
			if valid {
				raw = fmt.Sprintf("schema_version: %d\nname: coder\nspace: work\n", agentbox.SchemaVersion)
			}
			if err := os.WriteFile(manifest, []byte(raw), 0600); err != nil {
				t.Fatal(err)
			}
			_, err = agentbox.Load("work", "coder")
			if (err == nil) != valid {
				t.Fatalf("unexpected fixture parsing result: %v", err)
			}
			old := removeSessionRecordFn
			t.Cleanup(func() { removeSessionRecordFn = old })
			recordsRemoved := 0
			removeSessionRecordFn = func(string, string) error {
				recordsRemoved++
				return nil
			}
			if err := os.Chmod(dir, 0500); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(dir, 0700) })
			err = removeAgentboxConfig("work", "coder")
			if err == nil || !strings.Contains(err.Error(), "removing box manifest coder") || !errors.Is(err, os.ErrPermission) {
				t.Fatalf("expected manifest removal refusal, got %v", err)
			}
			if recordsRemoved != 1 {
				t.Fatalf("conversation cleanup count %d", recordsRemoved)
			}
			if content, err := os.ReadFile(manifest); err != nil || string(content) != raw {
				t.Fatalf("declaration changed: %v", err)
			}
			if err := os.Chmod(dir, 0700); err != nil {
				t.Fatal(err)
			}
			// A repeated destroy must finish, and missing declarations stay
			// harmless on subsequent retries.
			for range 2 {
				if err := removeAgentboxConfig("work", "coder"); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := os.Stat(manifest); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("declaration remains after retry: %v", err)
			}
		})
	}
}
