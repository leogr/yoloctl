//go:build linux && amd64

package firecracker

import (
	"archive/tar"
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/vmwire"
)

func TestPinnedAIRCImageFiles(t *testing.T) {
	daemon := tar.Header{Name: "bin/aircd", Mode: 0o6777, Uid: 500, Gid: 500, Size: 1, Typeflag: tar.TypeReg}
	client := daemon
	client.Name = "bin/airc"
	license := daemon
	license.Name = "LICENSE"
	link := daemon
	link.Typeflag, link.Size, link.Linkname = tar.TypeSymlink, 0, client.Name
	extra := daemon
	extra.Name = "bin/airc-codex"
	for _, tc := range []struct {
		name    string
		entries []tar.Header
		wantErr bool
	}{
		{"allowlisted entries", []tar.Header{daemon, client, license, extra}, false},
		{"missing daemon", []tar.Header{client, license}, true},
		{"symlink daemon", []tar.Header{link, client, license}, true},
		{"duplicate daemon", []tar.Header{daemon, daemon, client, license}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			archive := filepath.Join(dir, "airc.tgz")
			f, err := os.Create(archive)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = f.Close() }()
			gz := gzip.NewWriter(f)
			tw := tar.NewWriter(gz)
			for _, h := range tc.entries {
				if err := tw.WriteHeader(&h); err != nil {
					t.Fatal(err)
				}
				if h.Size != 0 {
					if _, err := tw.Write([]byte("x")); err != nil {
						t.Fatal(err)
					}
				}
			}
			if err := tw.Close(); err != nil {
				t.Fatal(err)
			}
			if err := gz.Close(); err != nil {
				t.Fatal(err)
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}

			tree := imageTree{}
			if err := tree.installAIRC(t.Context(), archive, dir); (err != nil) != tc.wantErr {
				t.Fatalf("installAIRC: %v, want error %v", err, tc.wantErr)
			}
			if tc.wantErr {
				if len(tree) != 0 {
					t.Fatal("invalid archive published a partial installation")
				}
				return
			}
			for _, target := range []struct {
				name string
				mode int64
			}{
				{vmwire.GuestAIRCServer, 0o755},
				{vmwire.GuestAIRCClient, 0o755},
				{"/usr/local/share/airc/LICENSE", 0o644},
			} {
				name := strings.TrimPrefix(target.name, "/")
				entry, ok := tree[name]
				if !ok || entry.header.Typeflag != tar.TypeReg || entry.header.Mode != target.mode || entry.header.Uid != 0 || entry.header.Gid != 0 {
					t.Fatalf("%s: invalid image entry %+v", name, entry.header)
				}
				if got := treeText(t, tree, name); got != "x" {
					t.Fatalf("%s: %q", name, got)
				}
			}
			for name := range tree {
				if strings.HasSuffix(name, "airc-codex") {
					t.Fatal("installed the unselected delivery binary")
				}
			}
		})
	}
}
