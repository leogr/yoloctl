package openshell

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// sweepFixture is a space's runtime control folder with box folders in
// containers/ and namespace-pins/.
type sweepFixture struct {
	t       *testing.T
	control string
}

func newSweepFixture(t *testing.T) sweepFixture {
	t.Helper()
	control := t.TempDir()
	for _, folder := range []string{"containers", "namespace-pins"} {
		if err := os.Mkdir(filepath.Join(control, folder), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return sweepFixture{t, control}
}

func sweepIncarnation(n int) string { return fmt.Sprintf("%016x", n) }

// box makes one box folder: its runtime folder with an origin naming box
// (none when box is empty) and a generation, and its namespace folder.
func (f sweepFixture) box(name, box string, namespace bool) {
	f.t.Helper()
	root := filepath.Join(f.control, "containers", name)
	if err := os.MkdirAll(filepath.Join(root, "generations", "g"+strings.Repeat("1", 48), "status"), 0o700); err != nil {
		f.t.Fatal(err)
	}
	if box != "" {
		raw, _ := json.Marshal(containerOrigin{Space: "s", Box: box, Incarnation: name})
		if err := os.WriteFile(filepath.Join(root, "origin.json"), raw, 0o600); err != nil {
			f.t.Fatal(err)
		}
	}
	if namespace {
		if err := os.MkdirAll(filepath.Join(f.control, "namespace-pins", name, "pins", "g"+strings.Repeat("1", 48)), 0o700); err != nil {
			f.t.Fatal(err)
		}
	}
}

func (f sweepFixture) names(folder string) []string {
	f.t.Helper()
	entries, err := os.ReadDir(filepath.Join(f.control, folder))
	if err != nil {
		f.t.Fatal(err)
	}
	var out []string
	for _, entry := range entries {
		out = append(out, entry.Name())
	}
	return out
}

func (f sweepFixture) run(refs NativeIncarnationReferences, mounts *fakeMounts) []string {
	f.t.Helper()
	control, err := os.Open(f.control)
	if err != nil {
		f.t.Fatal(err)
	}
	defer func() { _ = control.Close() }()
	if mounts == nil {
		mounts = &fakeMounts{}
	}
	var warnings []string
	s := &incarnationSweep{control: control, controlPath: f.control, mounts: mounts.read, detach: mounts.detach,
		warn: func(text string) { warnings = append(warnings, text) }, owner: uint32(os.Geteuid())}
	s.run(f.t.Context(), refs)
	return warnings
}

// Rows 26, 39, 40 and 42: every box folder that no container references
// goes, whatever its origin says, with one warning naming it and its box;
// a folder referenced by a label or a bind source stays.
func TestSweepDeletesOnlyUnreferencedBoxFolders(t *testing.T) {
	f := newSweepFixture(t)
	labelled, bound, inside := sweepIncarnation(1), sweepIncarnation(2), sweepIncarnation(3)
	thisBox, otherBox, noOrigin, namespaceOnly := sweepIncarnation(4), sweepIncarnation(5), sweepIncarnation(6), sweepIncarnation(7)
	f.box(labelled, "kept", true)
	f.box(bound, "bound", true)
	f.box(inside, "inside", false)
	f.box(thisBox, "destroyed", true)
	f.box(otherBox, "other", false)
	f.box(noOrigin, "", false)
	if err := os.MkdirAll(filepath.Join(f.control, "namespace-pins", namespaceOnly, "origins"), 0o700); err != nil {
		t.Fatal(err)
	}
	// A destroy cut after its namespace folder: the origin is still there.
	cut := sweepIncarnation(8)
	if err := os.Mkdir(filepath.Join(f.control, "containers", cut), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.control, "containers", cut, "origin.json"), []byte(`{"box":"cut"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	refs := NativeIncarnationReferences{
		LabelledIncarnations: []string{labelled},
		BindSources: []string{
			filepath.Join(f.control, "containers", bound),
			filepath.Join(f.control, "containers", inside, "generations"),
			"/run/yoloctl/a-socket-folder-that-is-gone",
		},
	}
	warnings := f.run(refs, nil)
	if got := f.names("containers"); !slices.Equal(got, []string{labelled, bound, inside}) {
		t.Fatal("containers/ after the sweep", got)
	}
	if got := f.names("namespace-pins"); !slices.Equal(got, []string{labelled, bound}) {
		t.Fatal("namespace-pins/ after the sweep", got)
	}
	want := []string{
		fmt.Sprintf(`Removing runtime bookkeeping left by an earlier run of box "destroyed" (%q).`, filepath.Join(f.control, "containers", thisBox)),
		fmt.Sprintf(`Removing runtime bookkeeping left by an earlier run of box "other" (%q).`, filepath.Join(f.control, "containers", otherBox)),
		fmt.Sprintf(`Removing runtime bookkeeping left by an earlier box (%q).`, filepath.Join(f.control, "containers", noOrigin)),
		fmt.Sprintf(`Removing runtime bookkeeping left by an earlier box (%q).`, filepath.Join(f.control, "namespace-pins", namespaceOnly)),
		fmt.Sprintf(`Removing runtime bookkeeping left by an earlier run of box "cut" (%q).`, filepath.Join(f.control, "containers", cut)),
	}
	if !slices.Equal(warnings, want) {
		t.Fatalf("warnings = %q, want %q", warnings, want)
	}
}

// A source that contains every box folder protects them all; a source that
// does not exist protects only the folder its nearest existing folder lies
// in (archyFable's amendment: a stopped box whose socket folder is gone
// does not stop the sweep, and its own folder stays by its label and bind).
func TestSweepBindSourcesByIdentity(t *testing.T) {
	f := newSweepFixture(t)
	stopped, gone := sweepIncarnation(1), sweepIncarnation(2)
	f.box(stopped, "stopped", true)
	f.box(gone, "gone", false)
	warnings := f.run(NativeIncarnationReferences{BindSources: []string{filepath.Join(f.control, "containers", stopped, "generations", "missing", "deeper"), "/run/yoloctl/stopped"}}, nil)
	if got := f.names("containers"); !slices.Equal(got, []string{stopped}) || len(warnings) != 1 {
		t.Fatal("a missing source protected nothing or more than its nearest folder's box", got, warnings)
	}
	f.box(gone, "gone", false)
	// The disk alias: a second path to the same folders (here a symlink;
	// in the VM a bind mount) is matched by identity, not by text.
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(f.control, alias); err != nil {
		t.Fatal(err)
	}
	if warnings := f.run(NativeIncarnationReferences{BindSources: []string{filepath.Join(alias, "containers", gone)}}, nil); len(warnings) != 1 || !slices.Equal(f.names("containers"), []string{gone}) {
		t.Fatal("an alias source was not matched by identity", warnings, f.names("containers"))
	}
	f.box(stopped, "stopped", true)
	if warnings := f.run(NativeIncarnationReferences{BindSources: []string{f.control}}, nil); len(warnings) != 0 || len(f.names("containers")) != 2 {
		t.Fatal("a source containing every folder did not protect them", warnings)
	}
}

// Row 41: a source that exists and cannot be opened skips the whole sweep
// with one warning, and nothing is deleted.
func TestSweepSkipsWhenASourceCannotBeCompared(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores the directory permission this test uses")
	}
	f := newSweepFixture(t)
	f.box(sweepIncarnation(1), "a", true)
	locked := filepath.Join(t.TempDir(), "locked")
	if err := os.MkdirAll(filepath.Join(locked, "inner"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })
	warnings := f.run(NativeIncarnationReferences{BindSources: []string{filepath.Join(locked, "inner")}}, nil)
	if len(warnings) != 1 || !strings.Contains(warnings[0], "permission denied") || len(f.names("containers")) != 1 || len(f.names("namespace-pins")) != 1 {
		t.Fatal("an unreadable source did not skip the sweep", warnings)
	}
}

// containers/ is read to the end, without the old 4,096-entry stop, and a
// mount in a deleted folder is detached first.
func TestSweepReadsEveryFolderAndDetachesMounts(t *testing.T) {
	f := newSweepFixture(t)
	for n := range 4100 {
		if err := os.Mkdir(filepath.Join(f.control, "containers", sweepIncarnation(n+1)), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	f.box(sweepIncarnation(9999), "mounted", true)
	point := filepath.Join(f.control, "namespace-pins", sweepIncarnation(9999), "pins", "g"+strings.Repeat("1", 48))
	mounts := &fakeMounts{list: []nativePinMount{{id: 30, point: point, filesystem: "nsfs", source: "nsfs"}}}
	warnings := f.run(NativeIncarnationReferences{}, mounts)
	if len(f.names("containers")) != 0 || len(f.names("namespace-pins")) != 0 || !slices.Equal(mounts.detached, []string{point}) || len(warnings) != 4102 {
		t.Fatal("the sweep stopped early or deleted a folder before its mount", len(f.names("containers")), mounts.detached, len(warnings))
	}
}

// archyNino r1 (3), archyFable r1 (1): every box binds a file (its
// policy.yaml). A file source inside a box folder protects that folder,
// also through an alias; a file elsewhere protects nothing, and the sweep
// is not skipped. A source below a file does not exist either.
func TestSweepFileSources(t *testing.T) {
	f := newSweepFixture(t)
	kept, stale := sweepIncarnation(1), sweepIncarnation(2)
	f.box(kept, "kept", true)
	f.box(stale, "stale", true)
	policy := filepath.Join(f.control, "containers", kept, "generations", "g"+strings.Repeat("1", 48), "policy.yaml")
	if err := os.WriteFile(policy, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	unrelated := filepath.Join(t.TempDir(), "hostname")
	if err := os.WriteFile(unrelated, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	warnings := f.run(NativeIncarnationReferences{BindSources: []string{policy, unrelated, filepath.Join(unrelated, "below")}}, nil)
	if got := f.names("containers"); !slices.Equal(got, []string{kept}) || len(warnings) != 1 {
		t.Fatal("file sources skipped the sweep or protected the wrong folders", got, warnings)
	}
	f.box(stale, "stale", false)
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(f.control, alias); err != nil {
		t.Fatal(err)
	}
	aliased := filepath.Join(alias, "containers", stale, "generations", "g"+strings.Repeat("1", 48), "policy.yaml")
	if err := os.WriteFile(aliased, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if warnings := f.run(NativeIncarnationReferences{BindSources: []string{aliased}}, nil); len(warnings) != 1 || !slices.Equal(f.names("containers"), []string{stale}) {
		t.Fatal("a file source through an alias was not matched by identity", warnings, f.names("containers"))
	}
}

// archyFable r1 (2) and (4): a space without namespace-pins/ deletes the
// runtime folder all the same, and an entry of containers/ that is not a
// folder is deleted as it is, a link without its target.
func TestSweepWithoutNamespacePinsAndEntriesThatAreNotFolders(t *testing.T) {
	f := newSweepFixture(t)
	if err := os.Remove(filepath.Join(f.control, "namespace-pins")); err != nil {
		t.Fatal(err)
	}
	f.box(sweepIncarnation(1), "plain", false)
	target := t.TempDir()
	if err := os.Symlink(target, filepath.Join(f.control, "containers", sweepIncarnation(2))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.control, "containers", sweepIncarnation(3)), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	warnings := f.run(NativeIncarnationReferences{}, nil)
	if got := f.names("containers"); len(got) != 0 || len(warnings) != 3 {
		t.Fatal("an entry stayed", got, warnings)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatal("the link's target went", err)
	}
	control, err := os.Open(f.control)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = control.Close() }()
	f.box(sweepIncarnation(4), "plain", false)
	s := &incarnationSweep{control: control, controlPath: f.control, mounts: (&fakeMounts{}).read, detach: (&fakeMounts{}).detach, warn: func(string) {}}
	if err := s.removeIncarnation(t.Context(), sweepIncarnation(4), true, true); err != nil || len(f.names("containers")) != 0 {
		t.Fatal("the plain path's delete failed without namespace-pins/", err)
	}
}
