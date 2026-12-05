package openshell

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/atomicfile"
)

const testGeneration = "g" + "0123456789abcdef01234567" + "89abcdef0123456789abcdef"

func testGenerationEntries() (directories, files []generationEntry) {
	uid, gid := os.Getuid(), os.Getgid()
	directories = []generationEntry{{name: "boundary", uid: uid, gid: gid}, {name: "supervisor", uid: uid, gid: gid}, {name: "status", uid: uid, gid: gid}}
	for _, name := range []string{"boundary/bootstrap.json", "boundary/server.crt", "boundary/server.key", "supervisor/runtime-descriptor.json", "supervisor/auth.json", "supervisor/policy.yaml", "supervisor/sandbox-policy.rego", "status/activation.key"} {
		files = append(files, generationEntry{name: name, body: []byte(name), uid: uid, gid: gid})
	}
	return directories, files
}

// recordingGenerationIO runs the given seam and logs each call; paths are
// relative to the container root, with the generation's name shown as G.
// fail injects an error for one logged call.
func recordingGenerationIO(base generationIO, containerRoot string, log *[]string, fail map[string]error) generationIO {
	name := func(path string) string {
		rel, err := filepath.Rel(containerRoot, path)
		if err != nil {
			return path
		}
		return strings.Replace(rel, testGeneration, "G", 1)
	}
	note := func(entry string) error {
		*log = append(*log, entry)
		return fail[entry]
	}
	write := func(kind string, next func(root, rel string, body []byte, perm fs.FileMode, uid, gid int) error) func(root, rel string, body []byte, perm fs.FileMode, uid, gid int) error {
		return func(root, rel string, body []byte, perm fs.FileMode, uid, gid int) error {
			if err := note(kind + " " + name(filepath.Join(root, rel))); err != nil {
				return err
			}
			return next(root, rel, body, perm, uid, gid)
		}
	}
	return generationIO{
		directory: func(root, rel string, uid, gid int) error {
			if err := note("dir " + name(filepath.Join(root, rel))); err != nil {
				return err
			}
			return base.directory(root, rel, uid, gid)
		},
		file:    write("file", base.file),
		record:  write("record", base.record),
		current: write("current", base.current),
		syncDir: func(path string) error {
			if err := note("sync " + name(path)); err != nil {
				return err
			}
			return base.syncDir(path)
		},
	}
}

type generationRun struct {
	log           []string
	containerRoot string
	root          string
	err           error
}

// runTestGeneration drives selectFreshGeneration from the fresh directory
// through current.json, as the current user, through the production seam
// wrapped by recordingGenerationIO.
func runTestGeneration(t *testing.T, ctx context.Context, fail map[string]error) generationRun {
	t.Helper()
	containerRoot := t.TempDir()
	if err := os.Mkdir(filepath.Join(containerRoot, "generations"), 0o700); err != nil {
		t.Fatal(err)
	}
	directories, files := testGenerationEntries()
	run := generationRun{containerRoot: containerRoot, root: filepath.Join(containerRoot, "generations", testGeneration)}
	io := recordingGenerationIO(nativeGenerationIO(), containerRoot, &run.log, fail)
	_, run.err = selectFreshGeneration(ctx, io, containerRoot, testGeneration, directories, files, os.Getuid(), os.Getgid(), func() ([]byte, error) {
		run.log = append(run.log, "record contents")
		return []byte(`{"record":true}`), nil
	})
	return run
}

func (r generationRun) exists(t *testing.T, rel string) bool {
	t.Helper()
	_, err := os.Lstat(filepath.Join(r.containerRoot, rel))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return err == nil
}

func expectedGenerationSteps() []string {
	want := []string{"dir generations/G/boundary", "dir generations/G/supervisor", "dir generations/G/status"}
	_, files := testGenerationEntries()
	for _, file := range files {
		want = append(want, "file generations/G/"+file.name)
	}
	// Every material name and its directory chain are durable before the
	// record that describes them is created; current.json comes last.
	return append(want, "sync generations/G/boundary", "sync generations/G/supervisor", "sync generations/G/status", "sync generations/G", "sync generations",
		"record contents", "record generations/G/record.json", "sync generations/G", "current current.json")
}

func TestGenerationRecordAfterMaterialChain(t *testing.T) {
	run := runTestGeneration(t, context.Background(), nil)
	if run.err != nil {
		t.Fatal(run.err)
	}
	if want := expectedGenerationSteps(); !slices.Equal(run.log, want) {
		t.Fatalf("generation steps = %q,\nwant %q", run.log, want)
	}
	_, files := testGenerationEntries()
	for _, file := range files {
		info, err := os.Stat(filepath.Join(run.root, file.name))
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("%s: %v, %v", file.name, info, err)
		}
	}
	for _, rel := range []string{"generations/" + testGeneration + "/record.json", "current.json"} {
		if raw, err := os.ReadFile(filepath.Join(run.containerRoot, rel)); err != nil || string(raw) != `{"record":true}` {
			t.Fatalf("%s = %q, %v", rel, raw, err)
		}
	}
}

// The production seam syncs each material file before its rename and never
// its directory; the chain, the record, the final directory sync and
// current.json bring the fsyncs from the fresh directory through the
// publication to 8 + 5 + 2 + 1 + 2 = 18 (16 before current.json).
func TestGenerationProductionWiringSyncCount(t *testing.T) {
	var deferred []string
	generationDeferHook = func(op, rel string) error {
		deferred = append(deferred, op+" "+rel)
		return nil
	}
	t.Cleanup(func() { generationDeferHook = nil })
	run := runTestGeneration(t, context.Background(), nil)
	if run.err != nil {
		t.Fatal(run.err)
	}
	want := []string{"directory boundary", "directory supervisor", "directory status"}
	_, files := testGenerationEntries()
	for _, file := range files {
		want = append(want, "sync "+file.name, "close "+file.name, "rename "+file.name)
	}
	if !slices.Equal(deferred, want) {
		t.Fatalf("deferred steps = %q,\nwant %q", deferred, want)
	}
	fileSyncs, directorySyncs, fullWrites := 0, 0, 0
	for _, step := range deferred {
		if strings.HasPrefix(step, "sync ") {
			fileSyncs++
		}
	}
	for _, entry := range run.log {
		switch {
		case strings.HasPrefix(entry, "sync "):
			directorySyncs++
		case strings.HasPrefix(entry, "record generations/"), strings.HasPrefix(entry, "current "):
			fullWrites++ // WriteFileOwned: the file and its parent
		}
	}
	if total := fileSyncs + directorySyncs + 2*fullWrites; fileSyncs != 8 || directorySyncs != 6 || fullWrites != 2 || total != 18 {
		t.Fatalf("fsyncs = %d (files %d, directories %d, full writes %d), want 18", total, fileSyncs, directorySyncs, fullWrites)
	}
}

func TestGenerationFailuresBeforeSelectionRemoveTheGeneration(t *testing.T) {
	for _, step := range []string{"file generations/G/boundary/server.key", "sync generations/G/supervisor", "record generations/G/record.json", "current current.json"} {
		t.Run(step, func(t *testing.T) {
			run := runTestGeneration(t, context.Background(), map[string]error{step: errors.New("injected")})
			if run.err == nil {
				t.Fatalf("failure at %s reported success: %q", step, run.log)
			}
			if run.exists(t, "generations/"+testGeneration) || run.exists(t, "current.json") {
				t.Fatalf("failure at %s left the generation or a selection", step)
			}
			if run.log[len(run.log)-1] != "sync generations" {
				t.Fatalf("rollback did not sync generations last: %q", run.log)
			}
			if strings.HasPrefix(step, "file ") || strings.HasPrefix(step, "sync ") {
				for _, entry := range run.log {
					if strings.HasPrefix(entry, "record") {
						t.Fatalf("record step %q ran after a failure at %s", entry, step)
					}
				}
			}
		})
	}
}

func TestGenerationCancellationBeforeSelectionRemovesTheGeneration(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	run := runTestGeneration(t, ctx, nil)
	if !errors.Is(run.err, context.Canceled) {
		t.Fatalf("cancelled preparation: %v", run.err)
	}
	if run.exists(t, "generations/"+testGeneration) || run.exists(t, "current.json") {
		t.Fatal("cancelled preparation left the generation or a selection")
	}
	if slices.Contains(run.log, "current current.json") {
		t.Fatalf("cancelled preparation published current.json: %q", run.log)
	}
}

func TestGenerationUncertainSelectionKeepsTheGeneration(t *testing.T) {
	uncertain := &atomicfile.CommitError{Err: errors.New("injected parent sync failure")}
	run := runTestGeneration(t, context.Background(), map[string]error{"current current.json": uncertain})
	var commit *atomicfile.CommitError
	if !errors.As(run.err, &commit) {
		t.Fatalf("uncertain selection: %v", run.err)
	}
	if !run.exists(t, "generations/"+testGeneration+"/record.json") {
		t.Fatal("a possibly selected generation was removed")
	}
	if slices.Contains(run.log[len(expectedGenerationSteps()):], "sync generations") {
		t.Fatalf("rollback ran after an uncertain selection: %q", run.log)
	}
}

func countOriginPublications(t *testing.T, before func(dir string)) *int {
	t.Helper()
	calls := 0
	publishOriginHook = func(dir, name string, raw []byte, uid, gid int) error {
		calls++
		if before != nil {
			before(dir)
		}
		return publishPrivateOnce(dir, name, raw, uid, gid)
	}
	t.Cleanup(func() { publishOriginHook = nil })
	return &calls
}

func writeOrigin(t *testing.T, dir string, raw []byte, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "origin.json"), raw, mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(dir, "origin.json"), mode); err != nil {
		t.Fatal(err)
	}
}

func TestEnsureOriginVerifiesAnExistingOriginWithoutWriting(t *testing.T) {
	dir := t.TempDir()
	writeOrigin(t, dir, []byte(`{"origin":1}`), 0o600)
	calls := countOriginPublications(t, nil)
	created, err := ensureOrigin(dir, []byte(`{"origin":1}`), os.Getuid(), os.Getgid())
	if err != nil || created {
		t.Fatalf("existing origin: created=%v err=%v", created, err)
	}
	if *calls != 0 {
		t.Fatalf("existing origin was published again (%d calls)", *calls)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("existing origin left entries: %v, %v", entries, err)
	}
}

func TestEnsureOriginCreatesAnAbsentOrigin(t *testing.T) {
	dir := t.TempDir()
	calls := countOriginPublications(t, nil)
	created, err := ensureOrigin(dir, []byte(`{"origin":1}`), os.Getuid(), os.Getgid())
	if err != nil || !created || *calls != 1 {
		t.Fatalf("absent origin: created=%v err=%v calls=%d", created, err, *calls)
	}
	if raw, err := os.ReadFile(filepath.Join(dir, "origin.json")); err != nil || string(raw) != `{"origin":1}` {
		t.Fatalf("origin = %q, %v", raw, err)
	}
}

func TestEnsureOriginCollisionVerifiesTheWinner(t *testing.T) {
	for _, tc := range []struct {
		winner string
		ok     bool
	}{{`{"origin":1}`, true}, {`{"origin":2}`, false}} {
		t.Run(tc.winner, func(t *testing.T) {
			dir := t.TempDir()
			calls := countOriginPublications(t, func(dir string) { writeOrigin(t, dir, []byte(tc.winner), 0o600) })
			created, err := ensureOrigin(dir, []byte(`{"origin":1}`), os.Getuid(), os.Getgid())
			if created || *calls != 1 {
				t.Fatalf("collision with %s: created=%v calls=%d", tc.winner, created, *calls)
			}
			if (err == nil) != tc.ok {
				t.Fatalf("collision with %s: err=%v, want ok=%v", tc.winner, err, tc.ok)
			}
		})
	}
}

func TestEnsureOriginRefusesADifferentOrPermissiveOrigin(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		mode os.FileMode
	}{{`{"origin":2}`, 0o600}, {`{"origin":1}`, 0o644}} {
		dir := t.TempDir()
		writeOrigin(t, dir, []byte(tc.raw), tc.mode)
		countOriginPublications(t, nil)
		if created, err := ensureOrigin(dir, []byte(`{"origin":1}`), os.Getuid(), os.Getgid()); err == nil || created {
			t.Fatalf("origin %s mode %v accepted: created=%v err=%v", tc.raw, tc.mode, created, err)
		}
	}
}

func TestDeferredGenerationWritesSkipOnlyTheDirectorySyncs(t *testing.T) {
	root := t.TempDir()
	var steps []string
	generationDeferHook = func(op, rel string) error {
		steps = append(steps, op+" "+rel)
		return nil
	}
	t.Cleanup(func() { generationDeferHook = nil })
	if err := privateDirectoryDeferSync(root, "d", os.Getuid(), os.Getgid()); err != nil {
		t.Fatal(err)
	}
	if err := writeFileOwnedDeferDirectorySync(root, "d/f", []byte("x"), 0o600, os.Getuid(), os.Getgid()); err != nil {
		t.Fatal(err)
	}
	// No directory sync; the file is still synced and closed before its rename.
	if want := []string{"directory d", "sync d/f", "close d/f", "rename d/f"}; !slices.Equal(steps, want) {
		t.Fatalf("deferred steps = %q, want %q", steps, want)
	}
	info, err := os.Stat(filepath.Join(root, "d"))
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		t.Fatalf("deferred directory = %v, %v", info, err)
	}
	if raw, err := os.ReadFile(filepath.Join(root, "d", "f")); err != nil || string(raw) != "x" {
		t.Fatalf("deferred file content = %q, %v", raw, err)
	}
	if info, err := os.Stat(filepath.Join(root, "d", "f")); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("deferred file = %v, %v", info, err)
	}
	if entries, err := os.ReadDir(filepath.Join(root, "d")); err != nil || len(entries) != 1 {
		t.Fatalf("deferred write left extra entries: %v, %v", entries, err)
	}
}

func TestDeferredGenerationWritesKeepTheirChecks(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "open"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Mkdir applies the umask; set the mode the refusal is about explicitly.
	if err := os.Chmod(filepath.Join(root, "open"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := privateDirectoryDeferSync(root, "open", os.Getuid(), os.Getgid()); err == nil {
		t.Fatal("deferred directory accepted a non-private existing directory")
	}
	for _, rel := range []string{"", "/abs", "..", "../x", "missing/f"} {
		if err := writeFileOwnedDeferDirectorySync(root, rel, []byte("x"), 0o600, -1, -1); err == nil {
			t.Fatalf("deferred write accepted %q", rel)
		}
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	if err := writeFileOwnedDeferDirectorySync(root, "link/f", []byte("x"), 0o600, -1, -1); err == nil {
		t.Fatal("deferred write followed a symlinked parent")
	}
	if err := privateDirectoryDeferSync(root, "link/d", os.Getuid(), os.Getgid()); err == nil {
		t.Fatal("deferred directory followed a symlinked parent")
	}
	if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
		t.Fatalf("outside entries created: %v, %v", entries, err)
	}
}

func TestDeferredGenerationWriteFailureLeavesNoName(t *testing.T) {
	root := t.TempDir()
	generationDeferHook = func(op, rel string) error {
		if op == "sync" {
			return os.ErrInvalid
		}
		return nil
	}
	t.Cleanup(func() { generationDeferHook = nil })
	if err := writeFileOwnedDeferDirectorySync(root, "f", []byte("x"), 0o600, -1, -1); err == nil {
		t.Fatal("failed sync reported success")
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
		t.Fatalf("failed write left entries: %v, %v", entries, err)
	}
}
