package openshell

import (
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

// Pure source-owner composition fixtures. Ordinary files stand in for fields;
// no proc/namespace/current-native identity, OFD or exemption is proved here.
func remainingDescriptorOwnersFixture(t *testing.T) (*nativeRemovalReadScope, *nativeContainerRetirement, *nativeNamespaceCleanup, *nativeRuntimeCleanup, func() *os.File) {
	t.Helper()
	root := t.TempDir()
	file := func() *os.File {
		f, err := os.CreateTemp(root, "owner-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = f.Close() })
		return f
	}
	inventory := func() *NativeContainerInventory {
		return &NativeContainerInventory{root: file(), tree: &reservationNode{file: file(), identity: unix.Stat_t{Mode: unix.S_IFDIR}}}
	}
	s := &nativeRemovalReadScope{kernel: &kernelInfrastructure{proc: file(), init: file(), mount: file(), network: file()}, control: file(), containers: file(), originalReadRoot: file(), ownership: &nativeContainerOwnership{view: inventory()}}
	r := &nativeContainerRetirement{scope: s, retired: true, full: inventory()}
	n := &nativeNamespaceCleanup{retirement: r}
	c := &nativeRuntimeCleanup{namespace: n, full: r.full, parent: s.containers, steps: []runtimeCleanupStep{{parent: r.full.tree.file}}}
	return s, r, n, c, file
}

func TestRemainingDescriptorAliasesNeverAcquireAnotherCloseOwner(t *testing.T) {
	s, _, _, _, file := remainingDescriptorOwnersFixture(t)
	borrowed := s.originalReadRoot
	if err := s.close(); err != nil {
		t.Fatal(err)
	}
	if _, err := borrowed.Stat(); err != nil {
		t.Fatal("scope alias double-closed lexical owner", err)
	}
	stale := &namespacePinFiles{directory: file()}
	calls := 0
	action := &nativePreparedObservationRetirement{originalStaleFiles: stale, release: func() error { calls++; return nil }}
	for range 2 {
		if err := action.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 1 || action.originalStaleFiles != nil {
		t.Fatal("stale borrowed source escaped original Close", calls)
	}
	pin := &nativePreparedPinRetirement{remainingNamespace: func() *os.File { return nil }, release: func() error { calls++; return nil }}
	for range 2 {
		if err := pin.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 2 || pin.remainingNamespace != nil {
		t.Fatal("namespace accessor acquired a second release or survived Close", calls)
	}
}
