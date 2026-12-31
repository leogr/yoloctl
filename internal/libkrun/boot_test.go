//go:build libkrun && (linux || darwin)

package libkrun

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/leogr/yoloctl/internal/guestbinary"
	"github.com/leogr/yoloctl/internal/vmwire"
)

func TestInterruptedBootScratch(t *testing.T) {
	dir := t.TempDir()
	raw := []byte("stand-in")
	for _, name := range []string{"host_ed25519", "authorized_keys", "guest", bootScratch} {
		if err := os.WriteFile(filepath.Join(dir, name), raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	tmp := filepath.Join(dir, bootScratch)
	guest := guestbinary.Artifact{Path: filepath.Join(dir, "guest"), Sum: fmt.Sprintf("%x", sha256.Sum256(raw))}
	f, err := bootDisk(t.Context(), dir, vmwire.Boot{}, guest)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if _, err := os.Lstat(tmp); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("scratch remains: %v", err)
	}
	var magic [2]byte
	if _, err := f.ReadAt(magic[:], 1024+56); err != nil || magic != [2]byte{0x53, 0xef} {
		t.Fatalf("unlinked volume: %x %v", magic, err)
	}
	if _, err := f.WriteAt(raw, 0); err == nil {
		t.Fatal("boot handle is writable")
	}
	if err := os.Symlink(guest.Path, tmp); err != nil {
		t.Fatal(err)
	}
	if _, err := bootDisk(t.Context(), dir, vmwire.Boot{}, guest); err == nil {
		t.Fatal("accepted a link")
	}
	if target, err := os.Readlink(tmp); err != nil || target != guest.Path {
		t.Fatalf("link changed: %q %v", target, err)
	}
}
