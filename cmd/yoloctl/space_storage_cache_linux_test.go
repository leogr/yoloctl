package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/boxcache"
	"golang.org/x/sys/unix"
)

func TestSpaceStorageCountsOverlayCacheFiles(t *testing.T) {
	root := t.TempDir()
	build := filepath.Join(root, "go", "build")
	foreign := filepath.Join(build, "nested-mount")
	if err := os.MkdirAll(foreign, 0o700); err != nil {
		t.Fatal(err)
	}
	blob := filepath.Join(build, "compile-cache")
	payload := bytes.Repeat([]byte("x"), 256<<10)
	if err := os.WriteFile(blob, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(build, "hardlink")
	if err := os.Link(blob, link); err != nil {
		t.Fatal(err)
	}
	foreignFile := filepath.Join(foreign, "unrelated")
	if err := os.WriteFile(foreignFile, payload[:32<<10], 0o600); err != nil {
		t.Fatal(err)
	}
	top, err := statDiskUsage(root)
	if err != nil {
		t.Fatal(err)
	}
	want := top.Blocks * 512
	for _, path := range []string{filepath.Dir(build), build, blob} {
		st, err := statDiskUsage(path)
		if err != nil {
			t.Fatal(err)
		}
		want += st.Blocks * 512
	}

	src := storageFixture()
	baseline := collectSpaceStorage(t.Context(), src, time.Now())
	if baseline.Other == nil || *baseline.Other <= want {
		t.Fatalf("unexpected baseline remainder: %+v", baseline)
	}
	dirUsage := src.dirUsage
	cachePath, err := boxcache.Path("opus")
	if err != nil {
		t.Fatal(err)
	}
	src.cacheBound = func(_ context.Context, box storageBox) (bool, error) { return box.Name == "opus", nil }
	src.dirUsage = func(ctx context.Context, path string) (uint64, error) {
		if path != cachePath {
			return dirUsage(ctx, path)
		}
		return diskUsageWithStat(ctx, root, func(path string) (unix.Statx_t, error) {
			st, err := statDiskUsage(path)
			switch path {
			case blob, link:
				// OverlayFS files can report the backing device while their
				// parent directories report the overlay device.
				st.Dev_major = top.Dev_major
				st.Dev_minor = top.Dev_minor ^ 1
			case foreign:
				// A bind can be a different mount on the same device.
				st.Mnt_id++
			case foreignFile:
				t.Error("walk descended into the nested mount")
			}
			return st, err
		})
	}
	report := collectSpaceStorage(t.Context(), src, time.Now())
	if len(report.Errors) != 0 || report.Other == nil {
		t.Fatalf("cache could not be measured: %+v", report.Errors)
	}
	for _, b := range report.Boxes {
		if b.Name != "opus" {
			continue
		}
		if b.Cache == nil || b.Cache.Bytes == nil || b.Cache.InLayer {
			t.Fatalf("cache row: %+v", b.Cache)
		}
		if got := *b.Cache.Bytes; got != want {
			t.Fatalf("cache = %d bytes, want %d", got, want)
		}
		if got := *report.Other; got != *baseline.Other-want {
			t.Fatalf("remainder = %d bytes, want %d", got, *baseline.Other-want)
		}
		return
	}
	t.Fatal("missing opus row")
}
