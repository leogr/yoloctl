package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	vmhost "github.com/leogr/yoloctl/internal/vm"
)

func TestFirecrackerImportRequiresInspectableLimaHomes(t *testing.T) {
	if _, err := vmhost.Driver("firecracker"); err != nil {
		t.Skip(err)
	}
	shortYoloctlHome(t)
	home := filepath.Join(t.TempDir(), "lima")
	cfg, err := spaceconfig.New("peer", t.TempDir(), "personal")
	if err != nil {
		t.Fatal(err)
	}
	cfg.AccountDiskUUID = "peer-uuid"
	peer, _, err := spaceconfig.Split(cfg, os.Getuid(), os.Getgid(), "generation")
	if err != nil {
		t.Fatal(err)
	}
	peer.VM.Backend, peer.VM.LimaHome = "lima", home
	if err := peer.Save(); err != nil {
		t.Fatal(err)
	}
	dest, err := layout.LimaInstanceDir(home, "dest")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dest, 0700); err != nil {
		t.Fatal(err)
	}
	empty, err := layout.SpaceBundleDir("empty")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(empty, 0700); err != nil {
		t.Fatal(err)
	}
	missingArchive := filepath.Join(t.TempDir(), "missing.tar")
	check := func(name string) error {
		return resourceCommand(t, "space", "import", name, missingArchive, "--backend", "firecracker")
	}
	if err := check("available"); !errors.Is(err, os.ErrNotExist) || !strings.Contains(err.Error(), missingArchive) {
		t.Fatalf("free name, got %v", err)
	}
	if err := check("dest"); err == nil || !strings.Contains(err.Error(), "conflicting lima VM metadata") {
		t.Fatalf("readable peer, got %v", err)
	}
	bundle, err := layout.SpaceBundleDir("peer")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(bundle, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(bundle, 0700); err != nil {
			t.Error(err)
		}
	})
	if _, err := spaceconfig.Exists("peer"); !errors.Is(err, os.ErrPermission) {
		t.Skipf("requires an unreadable peer bundle, got %v", err)
	}
	if err := check("dest"); !errors.Is(err, os.ErrPermission) || !strings.Contains(err.Error(), `check space "peer"`) {
		t.Fatalf("expected the peer bundle inspection error before archive open: %v", err)
	}
	if _, err := spaceconfig.LimaHomes(); err != nil {
		t.Fatalf("existing-space home inventory stopped tolerating unreadable peers: %v", err)
	}
}
