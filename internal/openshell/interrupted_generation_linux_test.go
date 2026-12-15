package openshell

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// A prepareNative that is killed (worker SIGKILL, VM crash, a cancelled worker
// escalated to SIGKILL) skips its own failure cleanup. Removal recovers what
// it leaves (bug-generation-tmp-blocks-box-removal, DIAG r3 §1–§2, S1).

const (
	interruptedName = "g" + "0123456789abcdef0123456789abcdef0123456789abcdef"
	writerTemporary = ".yoloctl-abababababababababababababababab.tmp"
)

func writeFixtureFile(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("partial"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func makeFixtureDirectory(t *testing.T, path string) {
	t.Helper()
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
}

// partialGeneration creates an unselected generation holding the first files
// of preparationFiles, after the generation and its three role directories.
func partialGeneration(t *testing.T, root string, files int) string {
	t.Helper()
	generation := filepath.Join(root, "generations", interruptedName)
	makeFixtureDirectory(t, generation)
	for _, directory := range []string{"boundary", "supervisor", "status"} {
		makeFixtureDirectory(t, filepath.Join(generation, directory))
	}
	for _, file := range preparationFiles[:files] {
		writeFixtureFile(t, filepath.Join(generation, file))
	}
	return generation
}

// bothReads runs removal's pre-stop ownership capture and its full inventory.
func bothReads(t *testing.T, f materialFixture, selected RuntimeRecord) (interrupted []string, ownership, full error) {
	t.Helper()
	view, ownership := captureNativeContainerOwnershipAt(t.Context(), f.root, selected, f.release, f.owners)
	if view != nil {
		view.Close()
	}
	inventory, full := inventoryNativeContainerAt(t.Context(), f.root, selected, f.release, f.owners)
	if inventory != nil {
		interrupted = slices.Clone(inventory.interrupted)
		_ = inventory.Close()
	}
	return interrupted, ownership, full
}

func TestRemovalAfterAnInterruptedPreparation(t *testing.T) {
	for _, tc := range []struct {
		name        string
		interrupted bool
		shape       func(t *testing.T, root string)
	}{
		{"killed during a boundary write", true, func(t *testing.T, root string) {
			writeFixtureFile(t, filepath.Join(partialGeneration(t, root, 1), "boundary", writerTemporary))
		}},
		{"killed during a supervisor write", true, func(t *testing.T, root string) {
			writeFixtureFile(t, filepath.Join(partialGeneration(t, root, 4), "supervisor", writerTemporary))
		}},
		{"killed between two writes", true, func(t *testing.T, root string) { partialGeneration(t, root, 2) }},
		{"killed during the activation key write", true, func(t *testing.T, root string) {
			writeFixtureFile(t, filepath.Join(partialGeneration(t, root, 7), "status", writerTemporary))
		}},
		{"killed during the record write", true, func(t *testing.T, root string) {
			writeFixtureFile(t, filepath.Join(partialGeneration(t, root, 8), writerTemporary))
		}},
		{"killed after the last material write", true, func(t *testing.T, root string) { partialGeneration(t, root, 8) }},
		{"killed after the generation directory", true, func(t *testing.T, root string) {
			makeFixtureDirectory(t, filepath.Join(root, "generations", interruptedName))
		}},
		{"killed between role directories", true, func(t *testing.T, root string) {
			generation := filepath.Join(root, "generations", interruptedName)
			makeFixtureDirectory(t, generation)
			makeFixtureDirectory(t, filepath.Join(generation, "boundary"))
		}},
		{"killed during the current.json write", false, func(t *testing.T, root string) {
			writeFixtureFile(t, filepath.Join(root, writerTemporary))
		}},
		{"killed during the origin offer", false, func(t *testing.T, root string) {
			writeFixtureFile(t, filepath.Join(root, ".issuer-"+strings.Repeat("12", 16)+".tmp"))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, g, _ := containerInventoryFixture(t)
			tc.shape(t, f.root.Name())
			interrupted, ownership, full := bothReads(t, f, g.current)
			if ownership != nil || full != nil {
				t.Fatalf("removal refused an interrupted preparation: ownership %v, full %v", ownership, full)
			}
			if got := slices.Equal(interrupted, []string{interruptedName}); got != tc.interrupted {
				t.Fatalf("interrupted generations %v", interrupted)
			}
		})
	}
}

// Classification of an unselected generation without its record, on both
// reads. The ownership read skips changing status files, so it must classify
// from the complete listing (archyAstra r2.1).
func TestRecordlessGenerationClassification(t *testing.T) {
	for _, tc := range []struct {
		name     string
		eligible bool
		reason   string // in the refusal, when refused
		shape    func(t *testing.T, root string, records []RuntimeRecord, current RuntimeRecord)
	}{
		{"a historical generation lost its record", true, "", func(t *testing.T, root string, records []RuntimeRecord, _ RuntimeRecord) {
			removeFixture(t, filepath.Join(root, "generations", records[0].Generation, "record.json"))
		}},
		{"a historical generation lost its record and activation key", true, "", func(t *testing.T, root string, records []RuntimeRecord, _ RuntimeRecord) {
			generation := filepath.Join(root, "generations", records[0].Generation)
			removeFixture(t, filepath.Join(generation, "record.json"))
			removeFixture(t, filepath.Join(generation, "status", "activation.key"))
		}},
		{"the activation key writer's temporary", true, "", func(t *testing.T, root string, _ []RuntimeRecord, _ RuntimeRecord) {
			writeFixtureFile(t, filepath.Join(partialGeneration(t, root, 7), "status", writerTemporary))
		}},
		{"a generation that ran lost its record", false, `"status/runtime.json"`, func(t *testing.T, root string, records []RuntimeRecord, _ RuntimeRecord) {
			generation := filepath.Join(root, "generations", records[0].Generation)
			writeFixtureFile(t, filepath.Join(generation, "status", "runtime.json"))
			removeFixture(t, filepath.Join(generation, "record.json"))
		}},
		{"a temporary beside a missing role directory", false, "role directories", func(t *testing.T, root string, _ []RuntimeRecord, _ RuntimeRecord) {
			generation := filepath.Join(root, "generations", interruptedName)
			makeFixtureDirectory(t, generation)
			makeFixtureDirectory(t, filepath.Join(generation, "boundary"))
			writeFixtureFile(t, filepath.Join(generation, "boundary", writerTemporary))
		}},
		{"two temporaries", false, "temporar", func(t *testing.T, root string, _ []RuntimeRecord, _ RuntimeRecord) {
			generation := partialGeneration(t, root, 1)
			writeFixtureFile(t, filepath.Join(generation, "boundary", writerTemporary))
			writeFixtureFile(t, filepath.Join(generation, "boundary", ".yoloctl-"+strings.Repeat("cd", 16)+".tmp"))
		}},
		{"a temporary in the wrong parent", false, "temporar", func(t *testing.T, root string, _ []RuntimeRecord, _ RuntimeRecord) {
			writeFixtureFile(t, filepath.Join(partialGeneration(t, root, 1), "supervisor", writerTemporary))
		}},
		{"a file after a gap", false, `"boundary/server.key"`, func(t *testing.T, root string, _ []RuntimeRecord, _ RuntimeRecord) {
			generation := partialGeneration(t, root, 1)
			writeFixtureFile(t, filepath.Join(generation, "boundary", "server.key"))
		}},
		{"a file before its role directories", false, "role directories", func(t *testing.T, root string, _ []RuntimeRecord, _ RuntimeRecord) {
			generation := filepath.Join(root, "generations", interruptedName)
			makeFixtureDirectory(t, generation)
			makeFixtureDirectory(t, filepath.Join(generation, "boundary"))
			writeFixtureFile(t, filepath.Join(generation, "boundary", "bootstrap.json"))
		}},
		{"the selected generation lost its record", false, "selected", func(t *testing.T, root string, _ []RuntimeRecord, current RuntimeRecord) {
			removeFixture(t, filepath.Join(root, "generations", current.Generation, "record.json"))
		}},
		{"a published generation holds a writer temporary", false, "published", func(t *testing.T, root string, records []RuntimeRecord, _ RuntimeRecord) {
			writeFixtureFile(t, filepath.Join(root, "generations", records[0].Generation, "boundary", writerTemporary))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, g, records := containerInventoryFixture(t)
			tc.shape(t, f.root.Name(), records, g.current)
			_, ownership, full := bothReads(t, f, g.current)
			for read, err := range map[string]error{"ownership": ownership, "full": full} {
				if tc.eligible {
					if err != nil {
						t.Fatalf("%s read refused an eligible generation: %v", read, err)
					}
					continue
				}
				var refusal *RuntimeFolderRefusal
				if !errors.As(err, &refusal) {
					t.Fatalf("%s read did not refuse with a runtime folder refusal: %v", read, err)
				}
				if !strings.Contains(err.Error(), tc.reason) || !strings.Contains(err.Error(), "no automatic action") {
					t.Fatalf("%s read refusal lacks its reason or plain limit: %v", read, err)
				}
			}
		})
	}
}

func removeFixture(t *testing.T, path string) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
}

// Root ownership needs chown, so these rules are checked on synthetic stats.
func TestPreparationRootOwnership(t *testing.T) {
	owners := runtimeOwners{rootUID: 0, rootGID: 0, boundaryUID: 1000, boundaryGID: 1000, supervisorUID: 2000, supervisorGID: 2000}
	directory := func(uid uint32) unix.Stat_t {
		return unix.Stat_t{Mode: unix.S_IFDIR | 0o700, Uid: uid, Gid: uid, Nlink: 2}
	}
	file := func(uid uint32) unix.Stat_t {
		return unix.Stat_t{Mode: unix.S_IFREG | 0o600, Uid: uid, Gid: uid, Nlink: 1}
	}
	generation := "generations/" + interruptedName
	for _, tc := range []struct {
		path string
		stat unix.Stat_t
		want bool
	}{
		{generation + "/boundary", directory(0), true},
		{generation + "/supervisor", directory(0), true},
		{generation + "/boundary/" + writerTemporary, file(0), true},
		{generation + "/supervisor/" + writerTemporary, file(0), true},
		{generation + "/boundary/bootstrap.json", file(0), false},
		{generation + "/supervisor/auth.json", file(0), false},
		{generation + "/boundary", directory(1000), false},
		{generation + "/boundary", unix.Stat_t{Mode: unix.S_IFDIR | 0o755, Nlink: 2}, false},
		{generation + "/boundary/" + writerTemporary, unix.Stat_t{Mode: unix.S_IFREG | 0o644, Nlink: 1}, false},
		{generation + "/boundary/" + writerTemporary, unix.Stat_t{Mode: unix.S_IFREG | 0o600, Nlink: 2}, false},
		{generation + "/status", directory(0), false},
	} {
		if got := preparationRootOwned(tc.path, tc.stat, owners); got != tc.want {
			t.Errorf("%s uid %d mode %o: root-owned preparation member %v, want %v", tc.path, tc.stat.Uid, tc.stat.Mode, got, tc.want)
		}
	}
	// Where a root-owned member may stand inside a recordless generation.
	node := func(name string, uid uint32, children ...*reservationNode) *reservationNode {
		n := &reservationNode{name: name, identity: directory(uid)}
		for _, child := range children {
			n.children = append(n.children, child)
			n.names = append(n.names, child.name)
		}
		return n
	}
	leaf := func(name string, uid uint32) *reservationNode {
		return &reservationNode{name: name, identity: file(uid)}
	}
	for _, tc := range []struct {
		name string
		tree *reservationNode
		want bool
	}{
		{"last role directory not yet chowned", node(interruptedName, 0, node("boundary", 1000), node("supervisor", 0)), true},
		{"first role directory not chowned after the next", node(interruptedName, 0, node("boundary", 0), node("supervisor", 2000)), false},
		{"role directory not chowned beside a file", node(interruptedName, 0, node("boundary", 0, leaf("bootstrap.json", 1000)), node("supervisor", 2000), node("status", 0)), false},
		{"temporary not yet chowned", node(interruptedName, 0, node("boundary", 1000, leaf(writerTemporary, 0)), node("supervisor", 2000), node("status", 0)), true},
	} {
		err := classifyRecordlessGeneration("generations/"+interruptedName, tc.tree, owners)
		if (err == nil) != tc.want {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
}

// Removal through the whole runtime cleanup protocol: inventory, planner, rm
// ACK and every unlink. The notice comes only after that generation is gone.
func TestRemovalProtocolRecoversInterruptedPreparations(t *testing.T) {
	for _, tc := range []struct {
		name     string
		prepared bool // a complete next generation exists but was never selected
		shape    func(t *testing.T, root string, records []RuntimeRecord)
		notice   bool
		fail     bool // the cleanup's verifier fails before any unlink
	}{
		{name: "baseline"},
		{name: "killed between the record and current.json", prepared: true},
		{name: "killed during the current.json write", prepared: true, shape: func(t *testing.T, root string, _ []RuntimeRecord) {
			writeFixtureFile(t, filepath.Join(root, writerTemporary))
		}},
		{name: "killed during the origin offer", shape: func(t *testing.T, root string, _ []RuntimeRecord) {
			writeFixtureFile(t, filepath.Join(root, ".issuer-"+strings.Repeat("34", 16)+".tmp"))
		}},
		{name: "killed during a boundary write", notice: true, shape: func(t *testing.T, root string, _ []RuntimeRecord) {
			writeFixtureFile(t, filepath.Join(partialGeneration(t, root, 1), "boundary", writerTemporary))
		}},
		{name: "killed between two writes", notice: true, shape: func(t *testing.T, root string, _ []RuntimeRecord) { partialGeneration(t, root, 3) }},
		{name: "killed during the record write", notice: true, shape: func(t *testing.T, root string, _ []RuntimeRecord) {
			writeFixtureFile(t, filepath.Join(partialGeneration(t, root, 8), writerTemporary))
		}},
		{name: "killed after the last material write", notice: true, shape: func(t *testing.T, root string, _ []RuntimeRecord) { partialGeneration(t, root, 8) }},
		{name: "a historical generation lost its record and activation key", notice: true, shape: func(t *testing.T, root string, records []RuntimeRecord) {
			generation := filepath.Join(root, "generations", records[0].Generation)
			removeFixture(t, filepath.Join(generation, "record.json"))
			removeFixture(t, filepath.Join(generation, "status", "activation.key"))
		}},
		{name: "cleanup failed before the generation", fail: true, shape: func(t *testing.T, root string, _ []RuntimeRecord) { partialGeneration(t, root, 3) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var notices []string
			original := nativeRemovedRecordlessGeneration
			t.Cleanup(func() { nativeRemovedRecordlessGeneration = original })
			nativeRemovedRecordlessGeneration = func(box, generation string) {
				notices = append(notices, recordlessGenerationNotice(box, generation))
			}
			f, g, _, scope := containerRefreshFixture(t)
			records := append([]RuntimeRecord(nil), scope.records...)
			selected := cloneRuntimeRecord(g.current)
			if tc.prepared {
				marker, err := os.ReadFile(filepath.Join(f.root.Name(), "current.json"))
				if err != nil {
					t.Fatal(err)
				}
				if _, err := g.prepareNext(t.Context(), "cut-controller", g.OriginalPolicy(), generationTarget(g), generationEffectFixture(t, g)); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(f.root.Name(), "current.json"), marker, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.shape != nil {
				tc.shape(t, f.root.Name(), records)
			}
			removed := ""
			if tc.notice || tc.fail {
				removed = interruptedName
				if tc.name == "a historical generation lost its record and activation key" {
					removed = records[0].Generation
				}
			}
			parentPath := t.TempDir()
			if err := os.Chmod(parentPath, 0o700); err != nil {
				t.Fatal(err)
			}
			rootPath := filepath.Join(parentPath, selected.Launch.Binding.Incarnation)
			if err := os.Rename(f.root.Name(), rootPath); err != nil {
				t.Fatal(err)
			}
			root, err := os.Open(rootPath)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = root.Close() }()
			full, err := inventoryNativeContainerAt(t.Context(), root, selected, f.release, f.owners)
			if err != nil {
				t.Fatalf("removal refused at its inventory: %v", err)
			}
			t.Cleanup(func() { _ = full.Close() })
			parent, err := os.Open(parentPath)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = parent.Close() })
			id, err := pinIdentity(int(parent.Fd()), f.owners.rootUID, f.owners.rootGID, true)
			if err != nil {
				t.Fatal(err)
			}
			n := &nativeNamespaceCleanup{retirement: &nativeContainerRetirement{full: full, retired: true}, records: full.Records(), cid: scope.cid}
			p, err := snapshotRuntimeCleanupAt(t.Context(), n, parent, id, filepath.Base(rootPath))
			if err != nil {
				t.Fatalf("removal refused at its cleanup plan: %v", err)
			}
			removal := nativeContainerRemovalScope{cid: scope.cid, currentGeneration: selected.Generation, records: full.Records()}
			current := func(context.Context) error { return nil }
			if tc.fail {
				current = func(context.Context) error { return errors.New("verifier refused") }
			}
			a, removes := runtimeCleanupActions(t, p, removal, current)
			err = completeNativeContainerRemoval(t.Context(), removal, a)
			_, statErr := os.Lstat(rootPath)
			if tc.fail {
				if _, e := os.Lstat(filepath.Join(rootPath, "generations", removed)); e != nil || len(notices) != 0 {
					t.Fatal("a retained generation was reported removed", e, notices)
				}
				return
			}
			if err != nil || !errors.Is(statErr, os.ErrNotExist) || *removes != 1 {
				t.Fatal("the incarnation was not removed whole", err, statErr, *removes)
			}
			want := []string(nil)
			if removed != "" {
				want = []string{"Box " + selected.Launch.Binding.Box + " removed unselected runtime generation " + removed + ". Its record was missing and its history is unknown."}
			}
			if !slices.Equal(notices, want) {
				t.Fatalf("notices %q, want %q", notices, want)
			}
		})
	}
}

// The classifier accepts what prepareNative really writes: a real next
// generation whose record is removed is a complete interrupted preparation.
func TestARealPreparationWithoutItsRecordIsInterrupted(t *testing.T) {
	f, g, _, scope := containerRefreshFixture(t)
	selected := cloneRuntimeRecord(g.current)
	marker, err := os.ReadFile(filepath.Join(f.root.Name(), "current.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := g.prepareNext(t.Context(), "cut-controller", g.OriginalPolicy(), generationTarget(g), generationEffectFixture(t, g)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.root.Name(), "current.json"), marker, 0o600); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Join(f.root.Name(), "generations"))
	if err != nil {
		t.Fatal(err)
	}
	prepared := ""
	for _, entry := range entries {
		if !slices.ContainsFunc(scope.records, func(r RuntimeRecord) bool { return r.Generation == entry.Name() }) {
			prepared = entry.Name()
		}
	}
	generation := filepath.Join(f.root.Name(), "generations", prepared)
	for _, file := range preparationFiles {
		if _, err := os.Lstat(filepath.Join(generation, file)); err != nil {
			t.Fatalf("preparationFiles names %s, which a real preparation did not write: %v", file, err)
		}
	}
	removeFixture(t, filepath.Join(generation, "record.json"))
	interrupted, ownership, full := bothReads(t, f, selected)
	if ownership != nil || full != nil || !slices.Equal(interrupted, []string{prepared}) {
		t.Fatal(interrupted, ownership, full)
	}
}

// A refusal renders a box-chosen name safely and offers no command.
func TestRuntimeFolderRefusalRendersAHostileNameSafely(t *testing.T) {
	f, g, records := containerInventoryFixture(t)
	hostile := "x\x1b[2J$(touch pwned);'\" \n"
	writeFixtureFile(t, filepath.Join(f.root.Name(), "generations", records[0].Generation, "boundary", hostile))
	_, ownership, full := bothReads(t, f, g.current)
	for _, err := range []error{ownership, full} {
		var refusal *RuntimeFolderRefusal
		if !errors.As(err, &refusal) {
			t.Fatalf("no runtime folder refusal: %v", err)
		}
		text := err.Error()
		if !strings.Contains(text, strconv.Quote("generations/"+records[0].Generation+"/boundary/"+hostile)) ||
			strings.ContainsAny(text, "\x1b\n") || strings.Contains(text, "yoloctl space") || !strings.Contains(text, "box "+g.current.Launch.Binding.Box+": ") ||
			strings.Contains(text, "nothing was deleted") || strings.Contains(text, "not removed") {
			t.Fatalf("unsafe or incomplete refusal: %q", text)
		}
	}
}

// A refusal after the container's removal and an acknowledged unlink names
// the box and the entry, and claims nothing about earlier deletions; the
// cleanup's own outcome stays intact (archyAstra's late-refusal control).
func TestRuntimeFolderRefusalAfterAnUnlink(t *testing.T) {
	root, plan, scope := runtimeCleanupFixture(t)
	first := filepath.Join(root, plan.steps[0].key)
	// The entry goes beside the first unlink, whose directory size the
	// cleanup already expects to change. Added to the root, it changes the
	// root's size on tmpfs (not on ext4) and fails the root check first.
	unlisted := plan.steps[0].parentKey + "/unlisted\x1b"
	added := false
	actions, removes := runtimeCleanupActions(t, plan, scope, func(context.Context) error {
		if added {
			return nil
		}
		if _, err := os.Lstat(first); !errors.Is(err, os.ErrNotExist) {
			return err
		}
		added = true
		return os.WriteFile(filepath.Join(root, unlisted), []byte("fixture"), 0o600)
	})
	err := completeNativeContainerRemoval(t.Context(), scope, actions)
	if !added || *removes != 1 {
		t.Fatalf("cleanup did not reach its first unlink after rm: added %v, rm %d, %v", added, *removes, err)
	}
	if _, e := os.Lstat(filepath.Join(root, unlisted)); e != nil {
		t.Fatal("the unlisted entry was not left in place", e)
	}
	var uncertain *NativeEffectsUncertain
	var refusal *RuntimeFolderRefusal
	if !errors.As(plan.failure, &uncertain) || !errors.As(plan.failure, &refusal) {
		t.Fatalf("cleanup outcome lost its type or its refusal: %v", plan.failure)
	}
	text := refusal.Error()
	if !strings.Contains(text, "box "+scope.records[0].Launch.Binding.Box+": ") || !strings.Contains(text, strconv.Quote(unlisted)) ||
		strings.Contains(text, "\x1b") || strings.Contains(text, "nothing was deleted") || strings.Contains(text, "not removed") {
		t.Fatalf("late refusal: %q", text)
	}
}

// A mounted directory refuses at its open (a same-filesystem bind keeps
// st_dev); the refusal keeps the cause and names the box and the directory.
func TestRuntimeFolderRefusalKeepsAMountCause(t *testing.T) {
	f, g, _ := containerInventoryFixture(t)
	t.Cleanup(func() { openRuntimeFolderDirectoryForTest = nil })
	openRuntimeFolderDirectoryForTest = func(fd int, name string) (int, error) {
		if name == "boundary" {
			return -1, unix.EXDEV
		}
		return unix.Openat2(fd, name, &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC, Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_XDEV})
	}
	_, ownership, full := bothReads(t, f, g.current)
	for read, err := range map[string]error{"ownership": ownership, "full": full} {
		var refusal *RuntimeFolderRefusal
		if !errors.As(err, &refusal) || !errors.Is(err, unix.EXDEV) {
			t.Fatalf("%s read: %v", read, err)
		}
		text := err.Error()
		if !generationPath(strings.TrimSuffix(refusal.Member, "/boundary")) || !strings.Contains(text, "box "+g.current.Launch.Binding.Box+": ") ||
			!strings.Contains(text, strconv.Quote(refusal.Member)+" is on another mount") || !strings.Contains(text, "cross-device") {
			t.Fatalf("%s read: %q", read, text)
		}
	}
}

// The same with real bind mounts, a directory and a file. It needs root and a
// private mount namespace, so it skips elsewhere.
func TestRuntimeFolderRefusalNamesAMountedMember(t *testing.T) {
	const childMarker = "YOLOCTL_TEST_RUNTIME_FOLDER_MOUNT_CHILD"
	if os.Getenv(childMarker) != "1" {
		if os.Geteuid() != 0 {
			t.Skip("mounted runtime folder regression requires root CAP_SYS_ADMIN")
		}
		cmd := exec.Command(os.Args[0], "-test.run=^TestRuntimeFolderRefusalNamesAMountedMember$", "-test.v")
		cmd.Env = append(os.Environ(), childMarker+"=1")
		cmd.SysProcAttr = &syscall.SysProcAttr{Cloneflags: unix.CLONE_NEWNS}
		output, err := cmd.CombinedOutput()
		if errors.Is(err, unix.EPERM) {
			t.Skip("executor cannot create the isolated mount namespace")
		}
		if err != nil {
			t.Fatalf("isolated mount regression: %v\n%s", err, output)
		}
		return
	}
	// Already in a private mount namespace; never unlock this thread.
	runtime.LockOSThread()
	if err := unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, ""); err != nil {
		t.Fatal(err)
	}
	source := t.TempDir()
	if err := os.Chmod(source, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFixtureFile(t, filepath.Join(source, "file"))
	for _, tc := range []struct{ member, source string }{{"boundary", source}, {"boundary/bootstrap.json", filepath.Join(source, "file")}} {
		f, g, _ := containerInventoryFixture(t)
		member := "generations/" + g.current.Generation + "/" + tc.member
		target := filepath.Join(f.root.Name(), member)
		if err := unix.Mount(tc.source, target, "", unix.MS_BIND, ""); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = unix.Unmount(target, unix.MNT_DETACH) })
		_, ownership, full := bothReads(t, f, g.current)
		for read, err := range map[string]error{"ownership": ownership, "full": full} {
			var refusal *RuntimeFolderRefusal
			if !errors.As(err, &refusal) || refusal.Member != member || !strings.Contains(err.Error(), "is on another mount") || !strings.Contains(err.Error(), "box "+g.current.Launch.Binding.Box+": ") {
				t.Fatalf("%s read of a mounted %s: %v", read, tc.member, err)
			}
		}
	}
}

// A namespace orphan names the generation and the evidence it found.
func TestNamespaceOrphanRefusalNamesItsEvidence(t *testing.T) {
	root, lock, records, cid := namespaceInventoryFixture(t)
	orphan := "g" + strings.Repeat("f", 48)
	if err := os.Mkdir(filepath.Join(root, "namespace-pins", lock.incarnation, "pins", orphan), 0o700); err != nil {
		t.Fatal(err)
	}
	s, err := snapshotNamespaceGenerations(t.Context(), lock, records, cid)
	if s != nil {
		s.Close()
	}
	if err == nil || !strings.Contains(err.Error(), orphan) || !strings.Contains(err.Error(), "pin folder") || !strings.Contains(err.Error(), "no automatic action") {
		t.Fatalf("orphan refusal lacks its generation, evidence or plain limit: %v", err)
	}
}

// After the Stop, removal's fresh read must classify the same generations from
// the same listings. A status temporary is a changing observation the anchor
// comparison skips, so only the listing comparison sees it go.
func TestStatusRefreshKeepsTheInterruptedClassification(t *testing.T) {
	f, g, _ := containerInventoryFixture(t)
	temporary := filepath.Join(partialGeneration(t, f.root.Name(), 7), "status", writerTemporary)
	writeFixtureFile(t, temporary)
	read := func() *NativeContainerInventory {
		i, err := inventoryNativeContainerAt(t.Context(), f.root, g.current, f.release, f.owners)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = i.Close() })
		return i
	}
	original := read()
	if err := compareRuntimeInventories(original, read()); err != nil {
		t.Fatalf("an unchanged folder was refused: %v", err)
	}
	removeFixture(t, temporary)
	if err := compareRuntimeInventories(original, read()); err == nil {
		t.Fatal("a changed interrupted generation was accepted")
	}
}

// Control: a status writer's temporary in a published generation was admitted
// before this change and still is, on both reads.
func TestRemovalAdmitsAStatusWriterTemporary(t *testing.T) {
	f, g, _ := containerInventoryFixture(t)
	writeFixtureFile(t, filepath.Join(f.root.Name(), "generations", g.current.Generation, "status", ".yoloctl-"+strings.Repeat("cd", 16)+".tmp"))
	if interrupted, ownership, full := bothReads(t, f, g.current); ownership != nil || full != nil || len(interrupted) != 0 {
		t.Fatal(ownership, full, interrupted)
	}
}

// The next start after a killed preparation, for comparison with removal.
func TestStartAfterAnInterruptedPreparation(t *testing.T) {
	f, g := generationFixture(t)
	writeFixtureFile(t, filepath.Join(partialGeneration(t, f.root.Name(), 4), "supervisor", writerTemporary))
	effect := generationEffectFixture(t, g)
	if _, err := g.prepareNext(t.Context(), "next-controller", g.OriginalPolicy(), generationTarget(g), effect); err != nil {
		t.Errorf("the next start refused: %v", err)
	}
}
