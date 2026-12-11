package chatdownload

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestSaveKeepsExistingNames(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "notes.pdf"), []byte("keep me"), 0o600); err != nil {
		t.Fatal(err)
	}
	for index, data := range [][]byte{bytes.Repeat([]byte("abcd"), 1<<20), nil} {
		t.Run(fmt.Sprint(len(data)), func(t *testing.T) {
			results := make(chan struct {
				path string
				err  error
			}, 2)
			for range 2 {
				go func() {
					path, err := Save(t.Context(), dir, "..-notes.pdf", int64(len(data)), fmt.Sprintf("%x", sha256.Sum256(data)), func(out io.Writer) error {
						_, err := io.Copy(out, bytes.NewBuffer(data))
						return err
					})
					results <- struct {
						path string
						err  error
					}{path, err}
				}()
			}
			seen := map[string]bool{}
			for range 2 {
				res := <-results
				if res.err != nil || seen[res.path] {
					t.Fatalf("%q: %v; duplicate %v", res.path, res.err, seen[res.path])
				}
				seen[res.path] = true
				info, err := os.Stat(res.path)
				if err != nil {
					t.Fatal(err)
				}
				if got := info.Mode().Perm(); got != 0o600 {
					t.Fatal(got)
				}
				got, err := os.ReadFile(res.path)
				if err != nil || !bytes.Equal(got, data) {
					t.Fatalf("read %d bytes; want %d: %v", len(got), len(data), err)
				}
			}
			for _, n := range []int{index*2 + 2, index*2 + 3} {
				if !seen[filepath.Join(dir, fmt.Sprintf("notes (%d).pdf", n))] {
					t.Fatal(seen)
				}
			}
		})
	}
	got, err := os.ReadFile(filepath.Join(dir, "notes.pdf"))
	if err != nil || string(got) != "keep me" {
		t.Fatal(string(got), err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 5 {
		t.Fatal(entries, err)
	}
}

func TestSaveOnlyPublishesVerifiedCompletedBytes(t *testing.T) {
	const good = "abc"
	for _, tc := range []struct {
		name, data string
		upstream   error
		cancel     bool
		want       error
	}{
		{name: "short", data: "ab", want: ErrContents},
		{name: "extra", data: "abcd", want: ErrContents},
		{name: "bad hash", data: "xyz", want: ErrContents},
		{name: "stream failed after all bytes", data: good, upstream: io.ErrUnexpectedEOF, want: io.ErrUnexpectedEOF},
		{name: "canceled", data: good, cancel: true, want: context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			_, err := Save(ctx, dir, "a.txt", int64(len(good)), fmt.Sprintf("%x", sha256.Sum256([]byte(good))), func(out io.Writer) error {
				if _, err := io.WriteString(out, tc.data); err != nil {
					return err
				}
				if tc.cancel {
					cancel()
				}
				return tc.upstream
			})
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
				t.Fatal(entries, err)
			}
		})
	}
}

func TestSaveUsesFallbackNameAndKeepsSymlink(t *testing.T) {
	dir := t.TempDir()
	if err := os.Symlink("elsewhere", filepath.Join(dir, "file")); err != nil {
		t.Fatal(err)
	}
	path, err := Save(t.Context(), dir, "...", 0, fmt.Sprintf("%x", sha256.Sum256(nil)), func(io.Writer) error { return nil })
	if err != nil || filepath.Base(path) != "file (2)" {
		t.Fatal(path, err)
	}
	if to, err := os.Readlink(filepath.Join(dir, "file")); err != nil || to != "elsewhere" {
		t.Fatal(to, err)
	}
}

func TestDownloadDirectory(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	cfg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfg)
	const envPath = `/tmp/Receipts \$2026`
	for _, tc := range []struct {
		name, entry, env, want string
	}{
		{name: "spaces", entry: `"$HOME/Other Downloads"`, want: filepath.Join(home, "Other Downloads")},
		{name: "dollar", entry: `"$HOME/Receipts \$2026"`, want: filepath.Join(home, "Receipts $2026")},
		{name: "absolute escapes", entry: `"/tmp/Receipts \"2026\" \\backup"`, want: `/tmp/Receipts "2026" \backup`},
		{name: "backtick", entry: "\"$HOME/Receipts \\`2026\"", want: filepath.Join(home, "Receipts `2026")},
		{name: "literal environment", entry: `"$HOME/Other Downloads"`, env: envPath, want: envPath},
		{name: "relative environment", entry: `"$HOME/Other Downloads"`, env: "$HOME/ignored", want: filepath.Join(home, "Other Downloads")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("XDG_DOWNLOAD_DIR", tc.env)
			if err := os.WriteFile(filepath.Join(cfg, "user-dirs.dirs"), []byte("XDG_DOWNLOAD_DIR="+tc.entry+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			want := tc.want
			if runtime.GOOS != "linux" {
				want = filepath.Join(home, "Downloads")
			}
			if got, err := Directory(); err != nil || got != filepath.Join(want, "yoloctl") {
				t.Fatalf("Directory = %q, %v, want %q", got, err, filepath.Join(want, "yoloctl"))
			}
		})
	}
}
