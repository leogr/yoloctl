package browserbridge

import (
	"os"
	"path/filepath"
	"testing"
)

func TestInstallBrowserPairKeepsBothSelectionsAndReusesPublishedBytes(t *testing.T) {
	root, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	first := pair{identity: "selection-a", bridge: []byte("bridge A"), shim: []byte("shim A"), observe: []byte("reporter A"), record: []byte("receipt A")}
	second := pair{identity: "selection-b", bridge: []byte("bridge B"), shim: []byte("shim B"), observe: []byte("reporter B"), image: []byte("image paste B"), record: []byte("receipt B")}
	install := func(p pair) error {
		return installPair(t.Context(), root, p, uint32(os.Geteuid()), uint32(os.Getegid()))
	}
	if err := install(first); err != nil {
		t.Fatal(err)
	}
	shim := filepath.Join(root.Name(), first.identity, shimName)
	before, err := os.Stat(shim)
	if err != nil {
		t.Fatal(err)
	}
	if err := install(second); err != nil {
		t.Fatal(err)
	}
	if err := install(first); err != nil {
		t.Fatal(err)
	}
	receipt, err := os.ReadFile(filepath.Join(root.Name(), first.identity, "manifest.json"))
	if err != nil || string(receipt) != "receipt A" {
		t.Fatalf("new selection changed the original receipt: %q, %v", receipt, err)
	}
	after, err := os.Stat(shim)
	if err != nil || !os.SameFile(before, after) {
		t.Fatalf("verified selection was replaced: %v", err)
	}
	if err := os.Chmod(shim, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := install(first); err == nil {
		t.Fatal("reused a selected executable with an unexpected mode")
	}
	// The production controller leaves an invalid published pair in place.
	// Restore owner write permission so the fixture can remove its directory.
	t.Cleanup(func() {
		for _, p := range []pair{first, second} {
			_ = os.Chmod(filepath.Join(root.Name(), p.identity), 0o700)
		}
	})
}
