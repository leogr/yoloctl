package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

type invalidItemCase struct {
	kind    string
	newCmd  func() *cobra.Command
	builtin string
	path    func(string) (string, error)
}

func invalidItemCases() []invalidItemCase {
	return []invalidItemCase{
		{"feature", newFeatureCmd, "claude", featureCustomPath},
		{"capability", newCapabilityCmd, "network.github", capabilityCustomPath},
		{"agent", newAgentCmd, "claude", agentKind().customPath},
	}
}

// copyInvalidItem makes the custom item my-item, saves a mistake in it with
// edit, and returns its path, its valid content and the editor's next text.
func copyInvalidItem(t *testing.T, tc invalidItemCase) (path string, good []byte, editorSaves func(string)) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir := t.TempDir()
	source, script := filepath.Join(dir, "text"), filepath.Join(dir, "editor.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\ncat '"+source+"' > \"$1\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VISUAL", script)
	t.Setenv("EDITOR", script)
	editorSaves = func(text string) {
		t.Helper()
		if err := os.WriteFile(source, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := execCmd(t, tc.newCmd(), "", "copy", tc.builtin, "my-item"); err != nil {
		t.Fatal(err)
	}
	path, err := tc.path("my-item")
	if err != nil {
		t.Fatal(err)
	}
	if good, err = os.ReadFile(path); err != nil {
		t.Fatal(err)
	}
	editorSaves(string(good) + "\ndescription: [unterminated\n")
	if _, _, err := execCmd(t, tc.newCmd(), "", "edit", "my-item"); err == nil {
		t.Fatal("setup: the invalid edit was accepted")
	}
	return path, good, editorSaves
}

// edit keeps an invalid save, so the same command must be able to repair it.
func TestCatalogEditRepairsItsOwnInvalidSave(t *testing.T) {
	for _, tc := range invalidItemCases() {
		t.Run(tc.kind, func(t *testing.T) {
			path, good, editorSaves := copyInvalidItem(t, tc)
			fixed := string(good) + "\n# fixed\n"
			editorSaves(fixed)
			if _, _, err := execCmd(t, tc.newCmd(), "", "edit", "my-item"); err != nil {
				t.Fatalf("repair the invalid item: %v", err)
			}
			if got, err := os.ReadFile(path); err != nil || string(got) != fixed {
				t.Fatalf("the repair was not saved: %v\n%s", err, got)
			}
			if _, _, err := execCmd(t, tc.newCmd(), "", "show", "my-item"); err != nil {
				t.Fatalf("show after the repair: %v", err)
			}
		})
	}
}

func TestCatalogDestroyRemovesAnInvalidItem(t *testing.T) {
	for _, tc := range invalidItemCases() {
		t.Run(tc.kind, func(t *testing.T) {
			path, _, _ := copyInvalidItem(t, tc)
			if _, _, err := execCmd(t, tc.newCmd(), "", "destroy", "--force", "my-item"); err != nil {
				t.Fatalf("destroy the invalid item: %v", err)
			}
			if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("the invalid item is still there: %v", err)
			}
			if _, _, err := execCmd(t, tc.newCmd(), "", "ls"); err != nil {
				t.Fatalf("ls after the destroy: %v", err)
			}
		})
	}
}

// A name that leads out of the catalog never becomes a path.
func TestCatalogEditAndDestroyStayInTheCatalog(t *testing.T) {
	for _, tc := range invalidItemCases() {
		t.Run(tc.kind, func(t *testing.T) {
			path, _, _ := copyInvalidItem(t, tc)
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			outside := filepath.Join(filepath.Dir(filepath.Dir(path)), "outside.yaml")
			if err := os.WriteFile(outside, []byte("keep\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			for _, args := range [][]string{{"edit", "../outside"}, {"destroy", "--force", "../outside"}} {
				if _, _, err := execCmd(t, tc.newCmd(), "", args...); err == nil {
					t.Errorf("%v succeeded", args)
				}
			}
			if got, err := os.ReadFile(outside); err != nil || string(got) != "keep\n" {
				t.Fatalf("a file outside the catalog changed: %v %q", err, got)
			}
		})
	}
}

// Emacs keeps a dangling link beside a file with unsaved changes.
func TestCatalogIgnoresAnEditorsLockFile(t *testing.T) {
	for _, tc := range invalidItemCases() {
		t.Run(tc.kind, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			if _, _, err := execCmd(t, tc.newCmd(), "", "copy", tc.builtin, "my-item"); err != nil {
				t.Fatal(err)
			}
			path, err := tc.path("my-item")
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("person@host.1234:1700000000", filepath.Join(filepath.Dir(path), ".#my-item.yaml")); err != nil {
				t.Fatal(err)
			}
			for _, args := range [][]string{{"ls"}, {"show", tc.builtin}, {"show", "my-item"}} {
				if _, _, err := execCmd(t, tc.newCmd(), "", args...); err != nil {
					t.Errorf("%v: %v", args, err)
				}
			}
		})
	}
}

// Where MY-GH opens my-gh.yaml, as on macOS, the other spelling is still
// another name: destroy would remove an item that something else requires.
// Only such a folder shows the mistake. A folder named like an item is none.
func TestCatalogEditAndDestroyNeedTheExactFile(t *testing.T) {
	for _, tc := range []struct {
		kind, item, referrer string
		newCmd               func() *cobra.Command
		path                 func(string) (string, error)
	}{
		{"feature", refFeature, "agent " + refAgent, newFeatureCmd, featureCustomPath},
		{"capability", refCapability, "feature " + refFeature, newCapabilityCmd, capabilityCustomPath},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			t.Setenv("YOLOCTL_HOME", "")
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			seedRefCapability(t)
			seedRefFeature(t, refCapability)
			seedRefAgent(t, refFeature)
			path, err := tc.path(tc.item)
			if err != nil {
				t.Fatal(err)
			}
			folder, err := tc.path("my-folder")
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(folder, 0o700); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{strings.ToUpper(tc.item), "my-folder"} {
				for _, args := range [][]string{{"edit", name}, {"destroy", name}, {"destroy", "--force", name}} {
					if _, msg, err := execCmd(t, tc.newCmd(), "y\n", args...); err == nil || !strings.Contains(err.Error(), "unknown custom "+tc.kind) {
						t.Errorf("%v: %v %q", args, err, msg)
					}
				}
			}
			for _, kept := range []string{path, folder} {
				if _, err := os.Stat(kept); err != nil {
					t.Fatalf("removed: %v", err)
				}
			}
			if _, msg, err := execCmd(t, tc.newCmd(), "y\n", "destroy", tc.item); err == nil || !strings.Contains(msg, tc.referrer) {
				t.Errorf("the exact name: %v %q", err, msg)
			}
		})
	}
}
