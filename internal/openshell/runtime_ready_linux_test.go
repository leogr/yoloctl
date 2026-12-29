package openshell

import (
	"crypto/rand"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestRuntimeReadinessDialFallsBackWhenLabelIsOccupied(t *testing.T) {
	dir := runtimeSocketFixture(t)
	// Use the open fixture directory so the test name cannot lengthen the address.
	path := fmt.Sprintf("/proc/self/fd/%d/server.sock", dir.Fd())
	server, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = server.Close() }()
	name := runtimeReadinessAddressPrefix + rand.Text()
	label, err := net.ListenUnix("unix", &net.UnixAddr{Name: name, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = label.Close() }()

	conn, err := dialRuntimeReadiness(t.Context(), server.Addr().String(), name)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	peer, err := server.AcceptUnix()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = peer.Close() }()
	if addr := peer.RemoteAddr().String(); addr != "@" && addr != "" {
		t.Fatalf("fallback has a named address %q", addr)
	}
}

func TestRuntimePrivateSocketRefusesSymlinkAndRegularFile(t *testing.T) {
	dir := runtimeSocketFixture(t)
	if err := os.WriteFile(filepath.Join(dir.Name(), "file"), []byte("not a socket"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("file", filepath.Join(dir.Name(), "alias")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"file", "alias", "../outside"} {
		if err := checkRuntimePrivateSocket(dir, name, os.Geteuid(), os.Getegid()); err == nil {
			t.Fatal("untrusted private endpoint accepted", name)
		}
	}
}
