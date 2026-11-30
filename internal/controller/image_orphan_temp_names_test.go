package controller

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Only the writer's exact temporary name is skipped: a regular file whose
// name merely contains it, before or after, is refused like any other stray
// entry.
func TestImageOrphansRefuseNamesAroundTheWritersTempName(t *testing.T) {
	receipts := Receipts{Dir: t.TempDir()}
	dir, err := PrivateDir(receipts.Dir, "image-orphans")
	if err != nil {
		t.Fatal(err)
	}
	const temp = ".yoloctl-00112233445566778899aabbccddeeff.tmp"
	for _, name := range []string{"x" + temp, temp + ".bak", temp + "x", strings.TrimSuffix(temp, ".tmp")} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := receipts.ImageOrphans(); err == nil || !strings.Contains(err.Error(), "unexpected image orphan entry") {
			t.Fatalf("%s was not refused: %v", name, err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
}
