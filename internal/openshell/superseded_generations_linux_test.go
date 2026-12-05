package openshell

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/safepath"
	"golang.org/x/sys/unix"
)

// A box keeps every generation it ever started until it is removed. These
// tests cover removal of a box started more often than the old shared
// 1,024-name inventory allowed (tasks/bug-superseded-generations-block-removal).

// addStartedRunMembers gives a generation the status members a run leaves:
// the shared runtime directories, runtime.json and one forward lock.
func addStartedRunMembers(t *testing.T, f materialFixture, generation string) {
	t.Helper()
	generations, err := runtimeDirectoryAt(f.root, "generations", f.owners.rootUID, f.owners.rootGID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = generations.Close() }()
	current, err := runtimeDirectoryAt(generations, generation, f.owners.rootUID, f.owners.rootGID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = current.Close() }()
	statusFD, err := unix.Openat(int(current.Fd()), "status", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	status := os.NewFile(uintptr(statusFD), "started-status")
	defer func() { _ = status.Close() }()
	shared, err := prepareRuntimeSharedAt(status, f.owners.supervisorUID, f.owners.supervisorGID)
	if err != nil {
		t.Fatal(err)
	}
	_ = shared.close()
	if err := safepath.WriteFileOwned(f.root.Name(), "generations/"+generation+"/status/runtime.json", []byte(`{"fixture":"ready"}`), 0600, os.Geteuid(), os.Getegid()); err != nil {
		t.Fatal(err)
	}
	forwards := filepath.Join(f.root.Name(), "generations", generation, "status", "forwards")
	if err := os.Mkdir(forwards, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(forwards, strings.Repeat("e", 32)+".lock"), nil, 0600); err != nil {
		t.Fatal(err)
	}
}

// startedGenerations prepares n started generations of one incarnation.
func startedGenerations(t *testing.T, n int) (materialFixture, *NativeGeneration, []RuntimeRecord) {
	t.Helper()
	f, g := generationFixture(t)
	effect := generationEffectFixture(t, g)
	records := []RuntimeRecord{cloneRuntimeRecord(g.current)}
	addStartedRunMembers(t, f, g.current.Generation)
	for i := 1; i < n; i++ {
		next, err := g.prepareNext(t.Context(), fmt.Sprintf("controller-%d", i), g.OriginalPolicy(), generationTarget(g), effect)
		if err != nil {
			t.Fatal(err)
		}
		records = append(records, cloneRuntimeRecord(next.Record))
		addStartedRunMembers(t, f, next.Record.Generation)
	}
	return f, g, records
}

func countTreeNames(t *testing.T, root string) int {
	t.Helper()
	n := 0
	if err := filepath.WalkDir(root, func(path string, _ os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path != root {
			n++
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestRemovalReadsAcceptManyStartedGenerations(t *testing.T) {
	const starts = 50
	f, g, records := startedGenerations(t, starts)
	if names := countTreeNames(t, f.root.Name()); names <= 1024 {
		t.Fatal("fixture does not pass the old shared bound", names)
	}
	ownership, err := captureNativeContainerOwnershipAt(t.Context(), f.root, g.current, f.release, f.owners)
	if err != nil {
		t.Fatal("ownership read refused a box started many times", err)
	}
	defer ownership.Close()
	if got := len(ownership.records()); got != starts {
		t.Fatal("ownership read lost generations", got)
	}
	full, err := inventoryNativeContainerAt(t.Context(), f.root, g.current, f.release, f.owners)
	if err != nil {
		t.Fatal("full read refused a box started many times", err)
	}
	defer func() { _ = full.Close() }()
	if err := full.Check(t.Context()); err != nil {
		t.Fatal("full read's check refused a box started many times", err)
	}
	if got := len(full.Records()); got != len(records) {
		t.Fatal("full read lost generations", got)
	}
}

// The whole removal, cleanup included, of a box past the old bound.
func TestRemovalCompletesForManyStartedGenerations(t *testing.T) {
	if testing.Short() {
		t.Skip("removes about 1,050 names with a full re-check before each")
	}
	f, g, records := startedGenerations(t, 50)
	parentPath := t.TempDir()
	if err := os.Chmod(parentPath, 0700); err != nil {
		t.Fatal(err)
	}
	rootPath := filepath.Join(parentPath, g.current.Launch.Binding.Incarnation)
	if err := os.Rename(f.root.Name(), rootPath); err != nil {
		t.Fatal(err)
	}
	root, err := os.Open(rootPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	ownership, err := captureNativeContainerOwnershipAt(t.Context(), root, g.current, f.release, f.owners)
	if err != nil {
		t.Fatal(err)
	}
	defer ownership.Close()
	full, err := inventoryNativeContainerAt(t.Context(), root, g.current, f.release, f.owners)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = full.Close() })
	if err := full.Check(t.Context()); err != nil {
		t.Fatal(err)
	}
	parent, err := os.Open(parentPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = parent.Close() })
	id, err := pinIdentity(int(parent.Fd()), f.owners.rootUID, f.owners.rootGID, true)
	if err != nil {
		t.Fatal(err)
	}
	scope := nativeContainerRemovalScope{cid: g.cid, currentGeneration: g.current.Generation, records: records}
	n := &nativeNamespaceCleanup{retirement: &nativeContainerRetirement{full: full, retired: true}, records: full.Records(), cid: scope.cid}
	p, err := snapshotRuntimeCleanupAt(t.Context(), n, parent, id, filepath.Base(rootPath))
	if err != nil {
		t.Fatal("cleanup snapshot refused a box started many times", err)
	}
	a, removes := runtimeCleanupActions(t, p, scope, func(context.Context) error { return nil })
	if err := completeNativeContainerRemoval(t.Context(), scope, a); err != nil {
		t.Fatal("removal of a box started many times failed", err)
	}
	if !p.completed || !p.rootRemoved || *removes != 1 {
		t.Fatal("removal did not complete", p.completed, p.rootRemoved, *removes)
	}
	if _, err := os.Lstat(rootPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("runtime folder remains", err)
	}
}

// Each generation's subtree has its own budget; the root and the
// generations listing share one. Budgets are lowered through the view.
func TestRemovalBudgetsArePerGeneration(t *testing.T) {
	f, _, _ := startedGenerations(t, 3)
	perGeneration := countTreeNames(t, filepath.Join(f.root.Name(), "generations")) / 3
	rootEntries, err := os.ReadDir(f.root.Name())
	if err != nil {
		t.Fatal(err)
	}
	shared := len(rootEntries) + 3 // the root listing plus the generations listing
	read := func(shared, generation int) error {
		remaining := shared
		view := reservationView{container: true, classify: true, generationBudget: generation}
		tree, err := inventoryReservationView(t.Context(), f.root, "", inventoryDevice(t, f.root), f.owners, &remaining, view)
		if tree != nil {
			tree.close()
		}
		return err
	}
	// The root and generations listings fit the shared budget exactly; the
	// three generations below hold far more than it.
	if err := read(shared, 64); err != nil {
		t.Fatal("per-generation budgets refused a tree whose every listing fits", err)
	}
	if err := read(shared-1, 64); err == nil {
		t.Fatal("the shared root and generations listing lost its bound")
	}
	if err := read(shared, perGeneration-4); err == nil {
		t.Fatal("one generation over its own budget was admitted")
	}
}

func inventoryDevice(t *testing.T, root *os.File) uint64 {
	t.Helper()
	var st unix.Stat_t
	if err := unix.Fstat(int(root.Fd()), &st); err != nil {
		t.Fatal(err)
	}
	return st.Dev
}

// pinnedGenerations is namespaceInventoryFixture with n pinned generations of
// an unconfined box. Each adds an origin, a pin folder and its three files.
func pinnedGenerations(t *testing.T, n int) (*namespacePinLock, []RuntimeRecord, string) {
	t.Helper()
	f := newMaterialFixture(t)
	f.record.Launch.UnconfinedNetwork = true
	f.writeRecords(t)
	origin, _ := json.Marshal(generationOrigin(f.record))
	if err := os.WriteFile(filepath.Join(f.root.Name(), "origin.json"), origin, 0600); err != nil {
		t.Fatal(err)
	}
	cid := strings.Repeat("a", 64)
	g, err := snapshotGenerationAt(f.root, f.record, f.release, cid, f.owners)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = g.Close() })
	records := []RuntimeRecord{cloneRuntimeRecord(g.current)}
	effect := generationEffectFixture(t, g)
	for i := 1; i < n; i++ {
		next, err := g.prepareNext(t.Context(), fmt.Sprintf("controller-%d", i), g.OriginalPolicy(), generationTarget(g), effect)
		if err != nil {
			t.Fatal(err)
		}
		records = append(records, cloneRuntimeRecord(next.Record))
	}
	root := t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	control, err := os.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = control.Close() })
	lock, err := lockNamespacePinsAt(t.Context(), control, records[0].Launch.Binding.Incarnation, os.Geteuid(), os.Getegid())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.Close() })
	boot := "11111111-2222-4333-8444-555555555555"
	mount := namespaceIdentity{Device: 7, Inode: 92}
	for n, record := range records {
		network := namespaceIdentity{Device: 7, Inode: uint64(100 + n)}
		target := ActivationTarget{ContainerID: cid, PID: 1_000_000_000 + n, StartedAt: time.Unix(1_800_000_000, 0)}
		scope, err := newNamespacePinScope(record, target, "12345", network, mount, boot)
		if err != nil {
			t.Fatal(err)
		}
		seed := EgressInputs{egressOwner(record), []netip.Addr{netip.MustParseAddr("192.168.127.1")}, []netip.Prefix{netip.MustParsePrefix("10.4.0.0/24")}}
		plan, err := newNativeEgressPlan(network, seed, []netip.Prefix{netip.MustParsePrefix("203.0.113.0/24")})
		if err != nil {
			t.Fatal(err)
		}
		reservation, err := lock.reserve(scope, record, cid, plan)
		if err != nil {
			t.Fatal(err)
		}
		_ = reservation.Close()
	}
	return lock, records, cid
}

// The old namespace budget was one total across every listing. 260 pinned
// generations exceed that total while each listing stays far below 1,024.
func TestNamespaceReadsAcceptManyPinnedGenerations(t *testing.T) {
	if testing.Short() {
		t.Skip("prepares 260 generations")
	}
	lock, records, cid := pinnedGenerations(t, 260)
	s, err := snapshotNamespaceGenerations(t.Context(), lock, records, cid)
	if err != nil {
		t.Fatal("namespace read refused a box started many times", err)
	}
	defer s.Close()
	if len(s.pins) != len(records) {
		t.Fatal("namespace read lost pins", len(s.pins))
	}
	for _, f := range s.pins {
		var state namespacePinRecord
		if err := json.Unmarshal(f.current, &state); err != nil {
			t.Fatal(err)
		}
		state.Phase, state.DirectoryMountID, state.PinMountID = pinDirectoryUnmounted, 122, 123
		if err := f.writeObservation(state); err != nil {
			t.Fatal(err)
		}
		if err := f.publishRetired(syntheticRetirementACKs()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := inventoryNamespaceCleanup(t.Context(), lock, records); err != nil {
		t.Fatal("namespace cleanup read refused a box started many times", err)
	}
}

// Every namespace listing keeps its own bound, whatever was read before it.
func TestNamespaceListingBoundIsPerListing(t *testing.T) {
	dir := t.TempDir()
	for i := range 5 {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("m%d", i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	directory, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = directory.Close() }()
	read := func(budget, before int) error {
		members := map[string]namespaceInventoryMember{}
		for i := range before {
			members[fmt.Sprintf("earlier/%d", i)] = namespaceInventoryMember{}
		}
		_, err := namespaceInventoryNamesBounded(t.Context(), directory, "listing/", members, budget)
		return err
	}
	if err := read(5, 2000); err != nil {
		t.Fatal("names read from other listings reduced this listing's bound", err)
	}
	if err := read(4, 0); err == nil {
		t.Fatal("a listing over its own bound was admitted")
	}
}
