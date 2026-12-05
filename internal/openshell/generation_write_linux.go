package openshell

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/leogr/yoloctl/internal/atomicfile"
	"github.com/leogr/yoloctl/internal/safepath"
	"golang.org/x/sys/unix"
)

// generationEntry names one directory or file of a fresh generation, with its
// role owner. Directories carry no body.
type generationEntry struct {
	name     string
	body     []byte
	uid, gid int
}

// generationIO is the file-system seam of writeGeneration. Production uses
// nativeGenerationIO; tests record the calls and inject failures.
type generationIO struct {
	directory func(root, rel string, uid, gid int) error
	file      func(root, rel string, body []byte, perm fs.FileMode, uid, gid int) error
	record    func(root, rel string, body []byte, perm fs.FileMode, uid, gid int) error
	current   func(root, rel string, body []byte, perm fs.FileMode, uid, gid int) error
	syncDir   func(path string) error
}

// nativeGenerationIO is a function, not an initialized variable: the VM init
// links this package's initializer, and its bytes must not change.
func nativeGenerationIO() generationIO {
	return generationIO{
		directory: privateDirectoryDeferSync,
		file:      writeFileOwnedDeferDirectorySync,
		record:    safepath.WriteFileOwned,
		current:   safepath.WriteFileOwned,
		syncDir:   atomicfile.SyncDir,
	}
}

// writeGeneration fills the fresh generation directory: its role directories,
// its material files, then record.json, which describes them. Each material
// file is synced and closed before its own rename; the directory syncs are
// grouped after the last one: the role directories, the generation directory
// and generations, which holds its entry. Only then is the record created, so
// its name never appears before the names it lists are durable. The caller
// owns the rollback of the generation and the publication of current.json.
func writeGeneration(io generationIO, generations, generation string, directories, files []generationEntry, recordUID, recordGID int, record func() ([]byte, error)) ([]byte, error) {
	root := filepath.Join(generations, generation)
	for _, directory := range directories {
		if err := io.directory(root, directory.name, directory.uid, directory.gid); err != nil {
			return nil, err
		}
	}
	for _, file := range files {
		if err := io.file(root, file.name, file.body, 0o600, file.uid, file.gid); err != nil {
			return nil, err
		}
	}
	for _, directory := range directories {
		if err := io.syncDir(filepath.Join(root, directory.name)); err != nil {
			return nil, err
		}
	}
	if err := io.syncDir(root); err != nil {
		return nil, err
	}
	if err := io.syncDir(generations); err != nil {
		return nil, err
	}
	raw, err := record()
	if err != nil {
		return nil, err
	}
	if err := io.record(root, "record.json", raw, 0o600, recordUID, recordGID); err != nil {
		return nil, err
	}
	if err := io.syncDir(root); err != nil {
		return nil, err
	}
	return raw, nil
}

// publishOriginHook is set only by tests, to observe or race the publication.
var publishOriginHook func(dir, name string, raw []byte, uid, gid int) error

// ensureOrigin makes sure the container's origin record exists with exactly
// raw and reports whether this call created it. An existing origin is verified
// (owner, mode, single link, bytes) and nothing is written; an absent one is
// published once, and a no-replace collision verifies the winner instead. Only
// a created origin may receive the launcher capability record.
func ensureOrigin(containerRoot string, raw []byte, uid, gid int) (bool, error) {
	verify := func() error {
		existing, info, err := safepath.ReadFileInfo(containerRoot, "origin.json", 1<<20)
		if err != nil {
			return err
		}
		if err := privateFileOwner(info, uid, gid); err != nil {
			return err
		}
		if !bytes.Equal(existing, raw) {
			return errors.New("runtime incarnation already belongs to a different container/helper/qualification")
		}
		return nil
	}
	err := verify()
	if err == nil || !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	publish := publishPrivateOnce
	if publishOriginHook != nil {
		publish = publishOriginHook
	}
	err = publish(containerRoot, "origin.json", raw, uid, gid)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, os.ErrExist) {
		return false, verify()
	}
	return false, err
}

// selectFreshGeneration creates the fresh generation directory, fills it with
// writeGeneration and publishes current.json last. Until that publication, any
// failure or cancellation removes the generation and syncs its parent. A
// current.json failure after its rename (a CommitError) keeps the generation,
// because it may already be selected. It returns the generation's directory.
func selectFreshGeneration(ctx context.Context, io generationIO, containerRoot, generation string, directories, files []generationEntry, rootUID, rootGID int, record func() ([]byte, error)) (_ string, err error) {
	generations := filepath.Join(containerRoot, "generations")
	created, err := freshGenerationDirectory(generations, generation)
	if !created {
		return "", err
	}
	generationRoot := filepath.Join(generations, generation)
	published := false
	defer func() {
		if err != nil && !published {
			// The directory was freshly created above, is protected by root's
			// private parent, and was never selected or exposed to a workload.
			cleanup := os.RemoveAll(generationRoot)
			if cleanup == nil {
				cleanup = io.syncDir(generations)
			}
			if cleanup != nil {
				err = errors.Join(err, cleanup)
			}
		}
	}()
	recordRaw, err := writeGeneration(io, generations, generation, directories, files, rootUID, rootGID, record)
	if err != nil {
		return "", err
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	// current.json is the last publication, after every credential and its
	// parent have been fsynced. A lost directory fsync retains the generation
	// for receipt reconciliation; it never deletes possibly selected material.
	err = io.current(containerRoot, "current.json", recordRaw, 0o600, rootUID, rootGID)
	var uncertain *atomicfile.CommitError
	if err == nil || errors.As(err, &uncertain) {
		published = true
	}
	if err != nil {
		return "", err
	}
	return generationRoot, nil
}

// The deferred variants below repeat the steps of safepath.PrivateDirectory and
// safepath.WriteFileOwned without their directory syncs. They live here, not in
// safepath, because the VM init links safepath and its bytes are a Firecracker
// image recipe input; the controller alone runs generation preparation.

// generationDeferHook is set only by tests. It sees each step of a deferred
// write (sync, close, rename) or directory (directory) before the step runs;
// a non-nil result replaces the step's own result.
var generationDeferHook func(op, rel string) error

func deferredGenerationStep(op, rel string, run func() error) error {
	if generationDeferHook != nil {
		if err := generationDeferHook(op, rel); err != nil {
			return err
		}
	}
	return run()
}

const generationDirectoryFlags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC | unix.O_NOFOLLOW

// openGenerationParent opens rel's existing parent beneath the trusted root,
// one component at a time without following links, as safepath does; it never
// creates a missing component.
func openGenerationParent(root, rel string) (int, string, error) {
	clean := filepath.Clean(rel)
	if rel == "" || filepath.IsAbs(rel) || clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return -1, "", fmt.Errorf("path %q must stay below its trusted root", rel)
	}
	fd, err := unix.Open(root, generationDirectoryFlags, 0)
	if err != nil {
		return -1, "", &os.PathError{Op: "open root", Path: filepath.Join(root, rel), Err: err}
	}
	dir, base := filepath.Split(clean)
	if dir = filepath.Clean(dir); dir != "." {
		for _, component := range strings.Split(dir, string(filepath.Separator)) {
			next, err := unix.Openat(fd, component, generationDirectoryFlags, 0)
			_ = unix.Close(fd)
			if err != nil {
				return -1, "", &os.PathError{Op: "open parent", Path: filepath.Join(root, rel), Err: err}
			}
			fd = next
		}
	}
	return fd, base, nil
}

// writeFileOwnedDeferDirectorySync is safepath.WriteFileOwned without the
// final fsync of the parent directory: the file is written to a temporary name
// in the same format, given its mode and owner, synced and closed before its
// rename. The caller syncs the parent before anything relies on the new name.
func writeFileOwnedDeferDirectorySync(root, rel string, body []byte, perm fs.FileMode, uid, gid int) error {
	parent, base, err := openGenerationParent(root, rel)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(parent) }()
	fail := func(op string, err error) error {
		return &os.PathError{Op: op, Path: filepath.Join(root, rel), Err: err}
	}
	var fd int
	var temporary string
	for range 10 {
		var nonce [16]byte
		if _, err = rand.Read(nonce[:]); err != nil {
			return fail("create temporary file", err)
		}
		temporary = fmt.Sprintf(".yoloctl-%x.tmp", nonce)
		fd, err = unix.Openat(parent, temporary, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0o600)
		if err == nil || !errors.Is(err, fs.ErrExist) {
			break
		}
	}
	if err != nil {
		return fail("create temporary file", err)
	}
	renamed := false
	defer func() {
		if !renamed {
			_ = unix.Unlinkat(parent, temporary, 0)
		}
	}()
	f := os.NewFile(uintptr(fd), filepath.Join(root, temporary))
	if _, err := f.Write(body); err != nil {
		_ = f.Close()
		return fail("write", err)
	}
	if err := f.Chmod(perm.Perm()); err != nil {
		_ = f.Close()
		return fail("chmod", err)
	}
	if uid >= 0 || gid >= 0 {
		if err := f.Chown(uid, gid); err != nil {
			_ = f.Close()
			return fail("chown", err)
		}
	}
	if err := deferredGenerationStep("sync", rel, func() error { return f.Sync() }); err != nil {
		_ = f.Close()
		return fail("sync", err)
	}
	if err := deferredGenerationStep("close", rel, func() error { return f.Close() }); err != nil {
		return fail("close", err)
	}
	if err := deferredGenerationStep("rename", rel, func() error { return unix.Renameat(parent, temporary, parent, base) }); err != nil {
		return fail("rename", err)
	}
	renamed = true
	return nil
}

// privateDirectoryDeferSync is safepath.PrivateDirectory without its fsyncs of
// the directory and its parent: it creates the directory 0700 with its role
// owner, or verifies an existing one, never repairing or adopting it.
func privateDirectoryDeferSync(root, rel string, uid, gid int) error {
	parent, base, err := openGenerationParent(root, rel)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(parent) }()
	created := false
	if err := unix.Mkdirat(parent, base, 0o700); err == nil {
		created = true
	} else if !errors.Is(err, os.ErrExist) {
		return err
	}
	fd, err := unix.Openat(parent, base, generationDirectoryFlags, 0)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(fd) }()
	if created {
		if err := unix.Fchown(fd, uid, gid); err != nil {
			return err
		}
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return err
	}
	if st.Uid != uint32(uid) || st.Gid != uint32(gid) || st.Mode&0o777 != 0o700 {
		return fmt.Errorf("directory %s is not private to its expected owner", filepath.Join(root, rel))
	}
	return deferredGenerationStep("directory", rel, func() error { return nil })
}
