package openshell

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// Ordinary private-directory fixtures model
// mapping/lifetime behavior; nil-error callbacks prove NO native UUID/VM grant.
func nativeOriginAncestryRootFixture(t *testing.T, count int, rootMode os.FileMode) string {
	t.Helper()
	root := t.TempDir()
	if err := os.Chmod(root, rootMode); err != nil {
		t.Fatal(err)
	}
	directory := root
	for index := 1; index <= count; index++ {
		name, _ := nativeOriginAncestryComponent(index)
		directory = filepath.Join(directory, name)
		if err := os.Mkdir(directory, 0700); err != nil {
			t.Fatal(err)
		}
	}
	return root
}
func nativeOriginAncestryCurrentFixture(context.Context) error { return nil }
