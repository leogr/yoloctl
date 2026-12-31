//go:build linux && libkrun

package guest

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestSeedImageIDs(t *testing.T) {
	const boot = "yoloctl.microvm=1 yoloctl.virtiofs=1"
	const base = "{\"os\":\"linux\"}\n"
	const composed = `{"config":{"Labels":{"yoloctl.kind":"composed"}}}`
	archive := func(manifest string) string {
		t.Helper()
		name := filepath.Join(t.TempDir(), "images.tar")
		f, err := os.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		tw := tar.NewWriter(f)
		for _, file := range []struct{ name, data string }{
			{"./base.json", base}, {"layer.tar", "not a config"},
			{"manifest.json", manifest}, {"blobs/sha256/config", composed},
		} {
			if err := tw.WriteHeader(&tar.Header{Name: file.name, Size: int64(len(file.data)), Mode: 0600}); err != nil {
				t.Fatal(err)
			}
			if _, err := tw.Write([]byte(file.data)); err != nil {
				t.Fatal(err)
			}
		}
		if err := tw.Close(); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		return name
	}
	file := archive(`[{"Config":"base.json"},{"Config":"blobs/sha256/config","RepoTags":["local/old:tag"]}]`)
	for _, line := range []string{"yoloctl.microvm=1", "yoloctl.virtiofs=10"} {
		if ids, err := seedImageIDs(t.Context(), line, file); err != nil || ids != nil {
			t.Fatalf("unexpected references for %q: %v, %v", line, ids, err)
		}
	}
	want := []string{fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(base))), fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(composed)))}
	if ids, err := seedImageIDs(t.Context(), boot, file); err != nil || !slices.Equal(ids, want) {
		t.Fatalf("got %v, %v, want %v", ids, err, want)
	}
	broken := archive(`[{"Config":"base.json"},{"Config":"missing"}]`)
	if ids, err := seedImageIDs(t.Context(), boot, broken); err == nil || ids != nil {
		t.Fatalf("incomplete media returned %v, %v", ids, err)
	}
}

func TestSeedImageIDsRemedy(t *testing.T) {
	dir := t.TempDir()
	line, archive := filepath.Join(dir, "cmdline"), filepath.Join(dir, "missing.tar")
	if _, err := bootSeedImageIDs(t.Context(), "lab", line, archive); !errors.Is(err, os.ErrNotExist) || strings.Contains(err.Error(), "yoloctl space recreate ") {
		t.Fatalf("boot probe: %v", err)
	}
	if err := os.WriteFile(line, []byte("yoloctl.microvm=1 yoloctl.virtiofs=1"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err := bootSeedImageIDs(t.Context(), "lab", line, archive)
	const remedy = ". After saving any files kept only in the VM, run `yoloctl space recreate lab --vm-image DIR` on the host with DIR pointing to a different, verified VM image for this build."
	var cause *os.PathError
	if !errors.As(err, &cause) || cause.Path != archive || !errors.Is(err, os.ErrNotExist) || err.Error() != cause.Error()+remedy {
		t.Fatalf("archive error: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := bootSeedImageIDs(ctx, "lab", line, archive); !errors.Is(err, context.Canceled) || strings.Contains(err.Error(), "yoloctl space recreate ") {
		t.Fatalf("cancellation: %v", err)
	}
}
