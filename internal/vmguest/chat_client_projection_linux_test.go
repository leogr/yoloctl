//go:build linux && (amd64 || arm64)

package vmguest

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestChatClientProjectionParentsWithControllerUmask(t *testing.T) {
	root := t.TempDir()
	old := unix.Umask(0o077)
	defer unix.Umask(old)

	for _, projection := range chatClientProjection {
		if projection.file {
			continue
		}
		target := filepath.Join(root, projection.path)
		if err := makeChatSandboxMountDirectory(target); err != nil {
			t.Fatal(err)
		}
		for dir := target; dir != root; dir = filepath.Dir(dir) {
			info, err := os.Stat(dir)
			if err != nil {
				t.Fatal(err)
			}
			if mode := info.Mode().Perm(); mode != 0o755 {
				t.Errorf("projection directory %s has mode %04o, want 0755 for the sandbox UID to traverse", dir, mode)
			}
		}
	}

	private := filepath.Join(root, "post-scaffold")
	if err := os.WriteFile(private, nil, 0o666); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(private)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("inherited umask was changed outside directory setup: got mode %04o", mode)
	}
}
