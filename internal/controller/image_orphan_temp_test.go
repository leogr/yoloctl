package controller

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A SaveImageOrphan killed between its create and its rename leaves the
// writer's temporary file among the orphan records. Listing and recovery
// skip it, as the receipt list skips its own; any other stray entry is still
// refused.
func TestImageOrphansSkipTheWritersLeftoverTempFile(t *testing.T) {
	receipts := Receipts{Dir: t.TempDir()}
	dir, err := PrivateDir(receipts.Dir, "image-orphans")
	if err != nil {
		t.Fatal(err)
	}
	leftover := filepath.Join(dir, ".yoloctl-00112233445566778899aabbccddeeff.tmp")
	if err := os.WriteFile(leftover, []byte(`{"disk_id":`), 0o600); err != nil {
		t.Fatal(err)
	}
	if facts, err := receipts.ImageOrphans(); err != nil || len(facts) != 0 {
		t.Fatalf("listing with a leftover temp file: %v %v", facts, err)
	}
	if _, err := receipts.Recover(); err != nil {
		t.Fatalf("recovery with a leftover temp file: %v", err)
	}
	if _, err := os.Stat(leftover); err != nil {
		t.Fatalf("the leftover is skipped, not removed: %v", err)
	}
	// The writer creates only regular files: a directory or a link with
	// such a name is refused as before.
	for _, make := range []func(string) error{
		func(path string) error { return os.Mkdir(path, 0o700) },
		func(path string) error { return os.Symlink(leftover, path) },
	} {
		path := filepath.Join(dir, ".yoloctl-ffeeddccbbaa99887766554433221100.tmp")
		if err := make(path); err != nil {
			t.Fatal(err)
		}
		if _, err := receipts.ImageOrphans(); err == nil || !strings.Contains(err.Error(), "unexpected image orphan entry") {
			t.Fatalf("a non-regular entry with a temp name was not refused: %v", err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	for _, stray := range []struct{ name, refusal string }{
		{"notes.txt", "unexpected image orphan entry"},
		{".yoloctl-0011.tmp", "unexpected image orphan entry"},
		// Distinct from leftover even on a case-insensitive filesystem.
		{".yoloctl-10112233445566778899AABBCCDDEEFF.tmp", "unexpected image orphan entry"},
		{"0123.json", "EOF"}, // an empty published record stays refused
	} {
		path := filepath.Join(dir, stray.name)
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := receipts.ImageOrphans(); err == nil || !strings.Contains(err.Error(), stray.refusal) {
			t.Fatalf("%s was not refused: %v", stray.name, err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
}

// A real orphan record beside the leftover is still listed.
func TestImageOrphanListedBesideALeftoverTempFile(t *testing.T) {
	m, b := newJobs(t, 1)
	b.ignoreCancellation = true
	defer func() { b.release <- struct{}{} }()
	ctx, cancel := context.WithCancel(t.Context())
	pending := acquire(m, ctx, recipe("orphan-beside-temp"))
	phase := take(t, b.started)
	cancel()
	take(t, pending)
	dir := filepath.Join(m.server.Receipts.Dir, "image-orphans")
	if err := os.WriteFile(filepath.Join(dir, ".yoloctl-ffeeddccbbaa99887766554433221100.tmp"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	facts, err := m.server.Receipts.ImageOrphans()
	if err != nil || len(facts) != 1 || facts[0].Phase.JobID != phase.JobID {
		t.Fatalf("orphan beside a leftover: %+v %v", facts, err)
	}
}
