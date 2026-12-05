package openshell

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// retireFixture is a box's runtime folder with count published generations,
// the last one selected, as a start finds it after its stop.
func retireFixture(t *testing.T, count int, unconfined bool) (materialFixture, *NativeGeneration) {
	t.Helper()
	f := newMaterialFixture(t)
	f.record.Launch.UnconfinedNetwork = unconfined
	f.writeRecords(t)
	raw, _ := json.Marshal(generationOrigin(f.record))
	if err := os.WriteFile(filepath.Join(f.root.Name(), "origin.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	g, err := snapshotGenerationAt(f.root, f.record, f.release, strings.Repeat("a", 64), f.owners)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = g.Close() })
	effect := generationEffectFixture(t, g)
	for n := 1; n < count; n++ {
		if _, err := g.prepareNext(t.Context(), "current-controller", g.OriginalPolicy(), generationTarget(g), effect); err != nil {
			t.Fatal(err)
		}
	}
	return f, g
}

// fakeMounts is a synthetic mount inventory: detach takes the topmost entry
// at a point away, as the kernel does.
type fakeMounts struct {
	list     []nativePinMount
	detached []string
	reads    int
	fail     map[string]error
}

func (m *fakeMounts) read(context.Context) ([]nativePinMount, error) {
	m.reads++
	return slices.Clone(m.list), nil
}

func (m *fakeMounts) detach(base *os.File, basePath, point string, found map[uint64]bool) error {
	if err := m.fail[point]; err != nil {
		return err
	}
	for n := len(m.list) - 1; n >= 0; n-- {
		if m.list[n].point == point && found[m.list[n].id] {
			// The unit must still be there: the delete comes after.
			if _, err := os.Lstat(point); err != nil {
				return err
			}
			m.detached = append(m.detached, point)
			m.list = slices.Delete(m.list, n, n+1)
			return nil
		}
	}
	return unix.EINVAL
}

func testRetirer(f materialFixture, g *NativeGeneration, mounts *fakeMounts, warnings *[]string) *generationRetirer {
	return &generationRetirer{
		root: f.root, rootPath: f.root.Name(), selected: g.current, release: g.release, cid: g.cid, owners: g.owners,
		mounts: mounts.read, detach: mounts.detach,
		warn: func(text string) { *warnings = append(*warnings, text) },
	}
}

func generationNames(t *testing.T, f materialFixture) []string {
	t.Helper()
	names, err := listDirectoryAt(f.root, "generations")
	if err != nil {
		t.Fatal(err)
	}
	return names
}

func requireOnlySelected(t *testing.T, f materialFixture, g *NativeGeneration) {
	t.Helper()
	if names := generationNames(t, f); !slices.Equal(names, []string{g.current.Generation}) {
		t.Fatalf("generations/ holds %v, want only the selected %s", names, g.current.Generation)
	}
	if _, err := os.Lstat(filepath.Join(f.root.Name(), retiredFolder)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("retired/ stayed after the cleanup", err)
	}
	if err := verifyGenerationSelection(f.root, g.current, g.owners); err != nil {
		t.Fatal("the cleanup changed the selection", err)
	}
}

// Rows 1, 7 and 28: a start retires every generation but the selected one,
// whatever their number, with one read of the mount inventory and no warning.
func TestRetireSupersededLeavesOnlyTheSelectedGeneration(t *testing.T) {
	for _, count := range []int{1, 2, 12} {
		f, g := retireFixture(t, count, false)
		mounts := &fakeMounts{}
		var warnings []string
		testRetirer(f, g, mounts, &warnings).run(t.Context())
		requireOnlySelected(t, f, g)
		if len(warnings) != 0 || mounts.reads > 1 {
			t.Fatal("an ordinary cleanup warned or reread the mount inventory", warnings, mounts.reads)
		}
	}
}

// Rows 9, 13, 14 and 15: what a cut start or a cut preparation leaves is
// expected and goes without a warning.
func TestRetireSupersededFinishesWhatACutStartLeft(t *testing.T) {
	f, g := retireFixture(t, 3, false)
	root := f.root.Name()
	older := generationNames(t, f)
	// A cut start: one generation already in retired/, half deleted.
	if err := os.Mkdir(filepath.Join(root, retiredFolder), 0o700); err != nil {
		t.Fatal(err)
	}
	moved := older[0]
	if moved == g.current.Generation {
		moved = older[1]
	}
	if err := os.Rename(filepath.Join(root, "generations", moved), filepath.Join(root, retiredFolder, moved)); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, retiredFolder, moved, "record.json")); err != nil {
		t.Fatal(err)
	}
	// A cut preparation: the first role directory only, no record.
	cut := "g" + strings.Repeat("c", 48)
	if err := os.MkdirAll(filepath.Join(root, "generations", cut, "boundary"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(root, "generations", cut), 0o700); err != nil {
		t.Fatal(err)
	}
	var warnings []string
	testRetirer(f, g, &fakeMounts{}, &warnings).run(t.Context())
	requireOnlySelected(t, f, g)
	if len(warnings) != 0 {
		t.Fatal("expected leftovers of a cut start were warned about", warnings)
	}
}

// Row 29: anything unexpected gets one warning that names it and is cleaned
// all the same.
func TestRetireSupersededWarnsOnceAndCleansWhatIsUnexpected(t *testing.T) {
	f, g := retireFixture(t, 3, false)
	root := f.root.Name()
	var old []string
	for _, name := range generationNames(t, f) {
		if name != g.current.Generation {
			old = append(old, name)
		}
	}
	// A foreign file and a foreign folder in an old generation, an unreadable
	// record in the other, and a foreign entry in generations/.
	if err := os.WriteFile(filepath.Join(root, "generations", old[0], "foreign"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "generations", old[0], "status", "foreign", "deeper"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "generations", old[1], "record.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "generations", "stray"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	var warnings []string
	testRetirer(f, g, &fakeMounts{}, &warnings).run(t.Context())
	requireOnlySelected(t, f, g)
	if len(warnings) != 3 {
		t.Fatalf("want one warning per unexpected unit, got %d: %q", len(warnings), warnings)
	}
	for n, want := range []string{"generations/" + old[0], "generations/" + old[1] + "/record.json", "generations/stray"} {
		if !strings.Contains(strings.Join(warnings, "\n"), "\""+want) {
			t.Fatal("warning does not name", want, n, warnings)
		}
	}
}

// Row 37: every mount at or below a unit is named, detached deepest first
// and reread until none is left, before the unit is deleted; a mount
// elsewhere is never touched.
func TestRetireSupersededDetachesMountsBeforeDeleting(t *testing.T) {
	f, g := retireFixture(t, 3, false)
	root := f.root.Name()
	var old string
	for _, name := range generationNames(t, f) {
		if name != g.current.Generation {
			old = name
			break
		}
	}
	retiredMount := filepath.Join(root, retiredFolder, "x")
	if err := os.MkdirAll(retiredMount, 0o700); err != nil {
		t.Fatal(err)
	}
	inner := filepath.Join(root, "generations", old, "status")
	deep := filepath.Join(inner, "forwards")
	if err := os.MkdirAll(deep, 0o700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(root, "generations", g.current.Generation, "status")
	mounts := &fakeMounts{list: []nativePinMount{
		{id: 10, point: retiredMount, filesystem: "tmpfs", source: "tmpfs"},
		{id: 11, point: inner, filesystem: "ext4", source: "/dev/vdb"},
		{id: 12, point: inner, filesystem: "tmpfs", source: "stacked"},
		{id: 13, point: deep, filesystem: "tmpfs", source: "deep"},
		{id: 14, point: outside, filesystem: "tmpfs", source: "selected"},
		{id: 15, point: root + "-other/" + retiredFolder, filesystem: "tmpfs", source: "sibling"},
	}}
	var warnings []string
	testRetirer(f, g, mounts, &warnings).run(t.Context())
	requireOnlySelected(t, f, g)
	if !slices.Equal(mounts.detached, []string{retiredMount, deep, inner, inner}) {
		t.Fatal("mounts were not detached deepest first, once per stacked mount", mounts.detached)
	}
	if len(mounts.list) != 2 || len(warnings) != 4 {
		t.Fatal("a mount outside the units was touched, or a mount was not named once", mounts.list, warnings)
	}
}

// A mount that cannot be detached leaves its unit in place with one warning;
// the start goes on and the next start tries again.
func TestRetireSupersededLeavesAUnitWhoseMountStays(t *testing.T) {
	f, g := retireFixture(t, 2, false)
	var old string
	for _, name := range generationNames(t, f) {
		if name != g.current.Generation {
			old = name
		}
	}
	point := filepath.Join(f.root.Name(), "generations", old, "status")
	mounts := &fakeMounts{list: []nativePinMount{{id: 20, point: point, filesystem: "tmpfs", source: "busy"}}, fail: map[string]error{point: errors.New("umount2 MNT_DETACH: operation not permitted")}}
	var warnings []string
	r := testRetirer(f, g, mounts, &warnings)
	r.run(t.Context())
	if names := generationNames(t, f); len(names) != 2 || len(warnings) != 2 || !strings.Contains(warnings[1], "operation not permitted") {
		t.Fatal("a unit with a mount that stays was deleted, or the failure was not named", names, warnings)
	}
	mounts.fail = nil
	warnings = nil
	testRetirer(f, g, mounts, &warnings).run(t.Context())
	requireOnlySelected(t, f, g)
}

// Row 30: a delete that fails gets one warning with the call, the path and
// the error; the start goes on, and a later start drains the backlog.
func TestRetireSupersededNamesAFailedDeleteAndDrainsLater(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores the directory permission this test uses")
	}
	f, g := retireFixture(t, 3, false)
	root := f.root.Name()
	if err := os.MkdirAll(filepath.Join(root, retiredFolder, "stuck", "inner"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, retiredFolder, "stuck", "inner", "file"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	locked := filepath.Join(root, retiredFolder, "stuck", "inner")
	if err := os.Chmod(locked, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })
	var warnings []string
	testRetirer(f, g, &fakeMounts{}, &warnings).run(t.Context())
	if len(warnings) == 0 || !strings.Contains(warnings[0], "unlink "+filepath.Join(locked, "file")) || !strings.Contains(warnings[0], "permission denied") {
		t.Fatal("a failed delete was not named with its call, path and error", warnings)
	}
	if err := os.Chmod(locked, 0o700); err != nil {
		t.Fatal(err)
	}
	warnings = nil
	testRetirer(f, g, &fakeMounts{}, &warnings).run(t.Context())
	requireOnlySelected(t, f, g)
	if len(warnings) != 0 {
		t.Fatal(warnings)
	}
}

// Row 31: a cancelled start ends inside the cleanup without a warning and
// without anything new.
func TestRetireSupersededStopsWhenCancelled(t *testing.T) {
	f, g := retireFixture(t, 3, false)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var warnings []string
	testRetirer(f, g, &fakeMounts{}, &warnings).run(ctx)
	if names := generationNames(t, f); len(names) != 3 || len(warnings) != 0 {
		t.Fatal("a cancelled cleanup went on or warned", names, warnings)
	}
	if err := RetireSupersededGenerations(ctx, g, NativeNamespaceStop{}); !errors.Is(err, context.Canceled) {
		t.Fatal("a cancelled start did not end", err)
	}
}

// namespaceFixture adds the namespace folder of an unconfined box: the lock,
// and for each old generation the entries a test asks for.
func namespaceRetireFixture(t *testing.T, g *NativeGeneration) *namespacePinLock {
	t.Helper()
	root := t.TempDir()
	if err := os.Chmod(root, 0o700); err != nil {
		t.Fatal(err)
	}
	lock := namespaceLockAt(t, g, root)
	if err := os.Mkdir(filepath.Join(root, "namespace-pins", g.current.Launch.Binding.Incarnation, noInitializationDirectory), 0o700); err != nil {
		t.Fatal(err)
	}
	return lock
}

// namespaceLockAt takes the namespace lock of g's incarnation under root, as
// each start does; the cleanup releases it.
func namespaceLockAt(t *testing.T, g *NativeGeneration, root string) *namespacePinLock {
	t.Helper()
	control, err := os.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = control.Close() })
	lock, err := lockNamespacePinsAt(t.Context(), control, g.current.Launch.Binding.Incarnation, os.Geteuid(), os.Getegid())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.Close() })
	namespaceControl[lock] = root
	return lock
}

// namespaceControl maps a test lock to its control folder's path.
var namespaceControl = map[*namespacePinLock]string{}

func namespacePath(lock *namespacePinLock) string {
	return filepath.Join(namespaceControl[lock], "namespace-pins", lock.incarnation)
}

func writeNamespaceEntries(t *testing.T, lock *namespacePinLock, g string, pin, retired, marker bool) {
	t.Helper()
	base := namespacePath(lock)
	if err := os.WriteFile(filepath.Join(base, "origins", g+".json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if pin {
		if err := os.Mkdir(filepath.Join(base, "pins", g), 0o700); err != nil {
			t.Fatal(err)
		}
		files := []string{"namespace", "state.json"}
		if retired {
			files = append(files, "retired.json")
		}
		for _, name := range files {
			if err := os.WriteFile(filepath.Join(base, "pins", g, name), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	if marker {
		if err := os.WriteFile(filepath.Join(base, noInitializationDirectory, g+".json"), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func namespaceNames(t *testing.T, lock *namespacePinLock) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	for _, folder := range []string{"origins", "pins", noInitializationDirectory} {
		entries, err := os.ReadDir(filepath.Join(namespacePath(lock), folder))
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			out[folder] = append(out[folder], entry.Name())
		}
	}
	return out
}

// Rows 2, 3, 10, 29 and 34 on an unconfined box: every old generation's
// entries go in the chain's order before its folder moves; a pin of this
// boot without its marker is settled first; an entry that belongs to no
// generation and a writer's temporary go too; the selected generation's
// entries stay.
func TestRetireSupersededCleansTheNamespaceEntriesOfOldGenerations(t *testing.T) {
	f, g := retireFixture(t, 4, true)
	lock := namespaceRetireFixture(t, g)
	var old []string
	for _, name := range generationNames(t, f) {
		if name != g.current.Generation {
			old = append(old, name)
		}
	}
	writeNamespaceEntries(t, lock, g.current.Generation, true, false, false)
	writeNamespaceEntries(t, lock, old[0], true, true, false)  // settled earlier
	writeNamespaceEntries(t, lock, old[1], true, false, false) // cut before its marker
	writeNamespaceEntries(t, lock, old[2], false, false, true) // never initialized
	// A foreign file in an old pin, an orphan of each kind, temporaries.
	base := namespacePath(lock)
	if err := os.WriteFile(filepath.Join(base, "pins", old[0], "foreign"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	orphan := "g" + strings.Repeat("d", 48)
	writeNamespaceEntries(t, lock, orphan, true, true, true)
	for _, temporary := range []string{"origins/.pin-" + strings.Repeat("1", 32), noInitializationDirectory + "/.pin-" + strings.Repeat("2", 32)} {
		if err := os.WriteFile(filepath.Join(base, temporary), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var warnings []string
	r := testRetirer(f, g, &fakeMounts{}, &warnings)
	var settled []string
	r.namespace = &namespaceRetirer{retirer: r, lock: lock, control: namespaceControl[lock],
		judge: func(_ context.Context, record RuntimeRecord) error {
			if record.Generation == old[0] {
				return errors.New("namespace cleanup found unknown pin member")
			}
			return nil
		},
		settleOld: func(_ context.Context, record RuntimeRecord) error {
			settled = append(settled, record.Generation)
			if _, err := os.Lstat(filepath.Join(base, "pins", record.Generation, "state.json")); err != nil {
				t.Fatal("the settle did not come first", err)
			}
			return nil
		},
	}
	r.run(t.Context())
	requireOnlySelected(t, f, g)
	names := namespaceNames(t, lock)
	if !slices.Equal(names["origins"], []string{g.current.Generation + ".json"}) || !slices.Equal(names["pins"], []string{g.current.Generation}) || len(names[noInitializationDirectory]) != 0 {
		t.Fatal("old or orphan namespace entries stayed, or the selected ones went", names)
	}
	if selected, err := os.ReadDir(filepath.Join(base, "pins", g.current.Generation)); err != nil || len(selected) != 2 || selected[0].Name() != "namespace" || selected[1].Name() != "state.json" {
		t.Fatal("the selected generation's pin was touched", selected, err)
	}
	if !slices.Equal(settled, []string{old[1]}) {
		t.Fatal("only the pin without its marker is settled", settled)
	}
	// One warning for the foreign pin member, one per orphan entry.
	if len(warnings) != 4 {
		t.Fatalf("want 4 warnings, got %q", warnings)
	}
}

// A settle that fails is one warning, and the generation is cleaned all the
// same; a generation whose entries cannot all go is not moved.
func TestRetireSupersededCleansAfterAFailedSettle(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores the directory permission this test uses")
	}
	f, g := retireFixture(t, 3, true)
	lock := namespaceRetireFixture(t, g)
	var old []string
	for _, name := range generationNames(t, f) {
		if name != g.current.Generation {
			old = append(old, name)
		}
	}
	writeNamespaceEntries(t, lock, old[0], true, false, false)
	writeNamespaceEntries(t, lock, old[1], true, true, false)
	stuck := filepath.Join(namespacePath(lock), "pins", old[1])
	if err := os.Chmod(stuck, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(stuck, 0o700) })
	var warnings []string
	r := testRetirer(f, g, &fakeMounts{}, &warnings)
	r.namespace = &namespaceRetirer{retirer: r, lock: lock, control: namespaceControl[lock],
		judge:     func(context.Context, RuntimeRecord) error { return nil },
		settleOld: func(context.Context, RuntimeRecord) error { return errors.New("policy retirement failed") },
	}
	r.run(t.Context())
	names := generationNames(t, f)
	if slices.Contains(names, old[0]) || !slices.Contains(names, old[1]) {
		t.Fatal("the failed settle stopped the cleanup, or a generation with entries left was moved", names)
	}
	if len(warnings) != 2 || !strings.Contains(warnings[0], "policy retirement failed") || !strings.Contains(warnings[1], "unlink "+filepath.Join(stuck, "retired.json")) {
		t.Fatalf("want the settle's and the delete's warnings, got %q", warnings)
	}
	if err := os.Chmod(stuck, 0o700); err != nil {
		t.Fatal(err)
	}
	warnings = nil
	lock = namespaceLockAt(t, g, namespaceControl[lock])
	r = testRetirer(f, g, &fakeMounts{}, &warnings)
	r.namespace = &namespaceRetirer{retirer: r, lock: lock, control: namespaceControl[lock],
		judge:     func(context.Context, RuntimeRecord) error { return nil },
		settleOld: func(context.Context, RuntimeRecord) error { return nil },
	}
	r.run(t.Context())
	requireOnlySelected(t, f, g)
	if names := namespaceNames(t, lock); len(names["origins"])+len(names["pins"])+len(names[noInitializationDirectory]) != 0 || len(warnings) != 0 {
		t.Fatal("the next start did not drain the backlog", names, warnings)
	}
}

// archyNino r1: a round in which every detach found its mount already gone
// reads the inventory again before it calls the unit stuck; a mount that
// the fresh read no longer shows leaves nothing in the way.
func TestRetireSupersededReadsMountsAgainAfterAnIdleRound(t *testing.T) {
	f, g := retireFixture(t, 2, false)
	var old string
	for _, name := range generationNames(t, f) {
		if name != g.current.Generation {
			old = name
		}
	}
	point := filepath.Join(f.root.Name(), "generations", old, "status")
	mounts := &fakeMounts{list: []nativePinMount{{id: 21, point: point, filesystem: "tmpfs", source: "gone"}}, fail: map[string]error{point: unix.ENOENT}}
	var warnings []string
	r := testRetirer(f, g, mounts, &warnings)
	r.mounts = func(ctx context.Context) ([]nativePinMount, error) {
		list, err := mounts.read(ctx)
		if mounts.reads > 1 {
			mounts.list, list = nil, nil // gone by the second read
		}
		return list, err
	}
	r.run(t.Context())
	requireOnlySelected(t, f, g)
	if len(warnings) != 1 || !strings.Contains(warnings[0], "is detached") {
		t.Fatalf("want only the mount's warning, got %q", warnings)
	}
}

// archyFable r1 (4): a pin that is a link is removed as a link, and what it
// points to is not touched; a pin that is a file goes whole, and the chain
// still reaches the generation's folder.
func TestRetireSupersededPinsThatAreNotFolders(t *testing.T) {
	f, g := retireFixture(t, 3, true)
	lock := namespaceRetireFixture(t, g)
	var old []string
	for _, name := range generationNames(t, f) {
		if name != g.current.Generation {
			old = append(old, name)
		}
	}
	base := namespacePath(lock)
	elsewhere := t.TempDir()
	for _, name := range []string{"retired.json", "state.json", "namespace"} {
		if err := os.WriteFile(filepath.Join(elsewhere, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeNamespaceEntries(t, lock, old[0], false, false, false)
	writeNamespaceEntries(t, lock, old[1], false, false, false)
	if err := os.Symlink(elsewhere, filepath.Join(base, "pins", old[0])); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "pins", old[1]), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var warnings []string
	r := testRetirer(f, g, &fakeMounts{}, &warnings)
	r.namespace = &namespaceRetirer{retirer: r, lock: lock, control: namespaceControl[lock],
		judge:     func(context.Context, RuntimeRecord) error { return nil },
		settleOld: func(context.Context, RuntimeRecord) error { return nil },
	}
	r.run(t.Context())
	requireOnlySelected(t, f, g)
	if names := namespaceNames(t, lock); len(names["origins"])+len(names["pins"]) != 0 {
		t.Fatal("a pin that is not a folder stayed", names, warnings)
	}
	if entries, err := os.ReadDir(elsewhere); err != nil || len(entries) != 3 {
		t.Fatal("the chain followed a link", entries, err)
	}
}

// yolo-cla r3 (b): an origins/, pins/ or no-init/ of the namespace folder
// that is not a folder is deleted with one warning, under the incarnation's
// lock, and the lock is then taken again with origins/ and pins/ recreated.
// (open() wires these with VM root's owner; the parts run here.)
func TestRetireSupersededDeletesNamespaceRootsThatAreNotFolders(t *testing.T) {
	_, g := retireFixture(t, 2, true)
	root := t.TempDir()
	if err := os.Chmod(root, 0o700); err != nil {
		t.Fatal(err)
	}
	control, err := os.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = control.Close() }()
	inc := g.current.Launch.Binding.Incarnation
	lock, err := lockNamespacePinsAt(t.Context(), control, inc, os.Geteuid(), os.Getegid())
	if err != nil {
		t.Fatal(err)
	}
	_ = lock.Close()
	folder := filepath.Join(root, "namespace-pins", inc)
	if err := os.Remove(filepath.Join(folder, "origins")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "origins"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(folder, noInitializationDirectory)); err != nil {
		t.Fatal(err)
	}
	if _, err := lockExistingNamespacePinsAt(t.Context(), control, inc, os.Geteuid(), os.Getegid()); err == nil {
		t.Fatal("the fixture's origins/ did not block the lock")
	}
	var warnings []string
	n := &namespaceRetirer{retirer: &generationRetirer{warn: func(text string) { warnings = append(warnings, text) }}, folder: folder}
	if !n.repairRoots(t.Context(), control, inc) {
		t.Fatal("origins/ that is a file was not deleted", warnings)
	}
	lock, err = lockNamespacePinsAt(t.Context(), control, inc, os.Geteuid(), os.Getegid())
	if err != nil {
		t.Fatal("the lock was not taken again", err)
	}
	if !n.removeNonFolder(lock.directories[2].file, folder, noInitializationDirectory) {
		t.Fatal("no-init/ that is a link was not deleted")
	}
	if info, err := os.Stat(filepath.Join(folder, "origins")); err != nil || !info.IsDir() || len(warnings) != 2 {
		t.Fatal("origins/ was not recreated, or not one warning each", err, warnings)
	}
	_ = lock.Close()

	// archyFable r3: origins/ missing and pins/ a file. The existing lock
	// answers "missing", and the repair still runs.
	if err := os.Remove(filepath.Join(folder, "origins")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(folder, "pins")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "pins"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := lockExistingNamespacePinsAt(t.Context(), control, inc, os.Geteuid(), os.Getegid()); !errors.Is(err, unix.ENOENT) {
		t.Fatal("the fixture's lock did not answer missing", err)
	}
	warnings = nil
	if !n.repairRoots(t.Context(), control, inc) || len(warnings) != 1 {
		t.Fatal("pins/ that is a file beside a missing origins/ was not deleted", warnings)
	}
	lock, err = lockNamespacePinsAt(t.Context(), control, inc, os.Geteuid(), os.Getegid())
	if err != nil {
		t.Fatal("the lock was not taken again", err)
	}
	_ = lock.Close()
	for _, name := range []string{"origins", "pins"} {
		if info, err := os.Stat(filepath.Join(folder, name)); err != nil || !info.IsDir() {
			t.Fatal(name, "was not recreated", err)
		}
	}
	// No incarnation folder: nothing to repair.
	if n.repairRoots(t.Context(), control, "ffffffffffffffff") {
		t.Fatal("a repair ran without an incarnation folder")
	}
}
