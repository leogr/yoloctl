//go:build libkrun

// Package libkrun implements the opt-in VM trial. The guest always runs Linux.
package libkrun

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/leogr/yoloctl/internal/atomicfile"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/vmapi"
	"github.com/leogr/yoloctl/internal/vmwire"
	"golang.org/x/sys/unix"
)

type Image = vmapi.LibkrunImage

const (
	ImageVersion        = vmapi.LibkrunImageVersion
	DataDiskGrowVersion = vmapi.LibkrunDataDiskGrowVersion
)

// decodeImage accepts one flat object. Decoding straight into a struct would
// accept duplicate members and differently cased versions of the same key.
func decodeImage(r io.Reader) (Image, error) {
	var m Image
	fields := map[string]any{
		"schema": &m.Schema, "engine": &m.Engine, "recipe": &m.Recipe,
		"host_os": &m.HostOS, "host_arch": &m.HostArch, "guest_arch": &m.GuestArch,
		"guest_protocol": &m.GuestProtocol, "data_disk_grow": &m.DataDiskGrow,
		"kernel_sha256": &m.KernelSHA256, "rootfs_sha256": &m.RootfsSHA256,
		"init_sha256": &m.InitSHA256, "launcher_sha256": &m.LauncherSHA256,
	}
	d := json.NewDecoder(r)
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return Image{}, errors.New("expected a libkrun image.json object")
	}
	for d.More() {
		tok, err := d.Token()
		if err != nil {
			return Image{}, err
		}
		key, ok := tok.(string)
		if !ok || fields[key] == nil {
			return Image{}, fmt.Errorf("unknown or repeated libkrun image field %q", key)
		}
		if err := d.Decode(fields[key]); err != nil {
			return Image{}, err
		}
		delete(fields, key)
	}
	if tok, err := d.Token(); err != nil || tok != json.Delim('}') || len(fields) != 0 {
		return Image{}, errors.New("incomplete libkrun image.json")
	}
	if _, err := d.Token(); !errors.Is(err, io.EOF) {
		return Image{}, errors.New("trailing data in libkrun image.json")
	}
	return m, nil
}

// ImageFiles pins the checked files until the helper passes them to the child.
// Closing these handles does not affect the descriptors inherited across exec.
type ImageFiles struct {
	Image                    Image
	Kernel, Rootfs, Launcher *os.File
}

func (f *ImageFiles) Close() error {
	var err error
	for _, file := range []*os.File{f.Kernel, f.Rootfs, f.Launcher} {
		if file != nil {
			err = errors.Join(err, file.Close())
		}
	}
	return err
}

// OpenImage reads a saved selection without preparing or changing it.
func OpenImage(dir string) (*ImageFiles, error) {
	return openImage(context.Background(), dir, filepath.Base(dir))
}

func openImage(ctx context.Context, dir, wantID string) (*ImageFiles, error) {
	return openImageReporting(ctx, dir, wantID, nil)
}

// The boot helper reports completed reads while it hashes the three files.
// wantID is empty only for an as yet uninstalled source.
func openImageReporting(ctx context.Context, dir, wantID string, report func(int)) (*ImageFiles, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// A temporary installation directory also has an expected ID, but
	// only the installed directory is named after it.
	saved := wantID != "" && filepath.Base(dir) == wantID
	root, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		err = &os.PathError{Op: "open libkrun image", Path: dir, Err: err}
		if saved && errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("%w. Restore this directory from the matching trial package", err)
		}
		return nil, err
	}
	defer func() { _ = unix.Close(root) }()
	// An explicit selection of the same ID reuses the installed directory.
	// Repeating that selection cannot repair files in it.
	restore := func(name string, cause error) error {
		return fmt.Errorf("libkrun image %s: %w. Restore this file from the matching trial package", filepath.Join(dir, name), cause)
	}
	manifest, err := openImageFile(root, "image.json")
	if saved && errors.Is(err, os.ErrNotExist) {
		return nil, restore("image.json", err)
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = manifest.Close() }()
	m, err := decodeImage(manifest)
	if err != nil {
		if saved {
			return nil, restore("image.json", err)
		}
		return nil, fmt.Errorf("select a valid libkrun image with --vm-image: %w", err)
	}
	if wantID != "" && m.ID() != wantID {
		if saved {
			return nil, restore("image.json", errors.New("manifest differs from the saved ID"))
		}
		return nil, errors.New("libkrun image differs from the expected ID, select a verified replacement with --vm-image")
	}
	if err := m.Validate(runtime.GOOS, runtime.GOARCH, vmwire.Protocol); err != nil {
		return nil, err
	}
	files := &ImageFiles{Image: m}
	for _, entry := range []struct {
		name, sum string
		dst       **os.File
	}{
		{"kernel", m.KernelSHA256, &files.Kernel},
		{"rootfs.ext4", m.RootfsSHA256, &files.Rootfs},
		{"launcher", m.LauncherSHA256, &files.Launcher},
	} {
		*entry.dst, err = openImageFile(root, entry.name)
		if err == nil {
			err = verifyArtifact(ctx, *entry.dst, entry.sum, report)
		}
		if err != nil {
			_ = files.Close()
			if saved && (errors.Is(err, errImageChanged) || errors.Is(err, os.ErrNotExist)) {
				return nil, restore(entry.name, err)
			}
			if errors.Is(err, errImageChanged) {
				return nil, fmt.Errorf("libkrun image %s: %w, select a verified image with --vm-image", entry.name, err)
			}
			return nil, fmt.Errorf("libkrun image %s: %w", entry.name, err)
		}
	}
	if wantID != "" {
		info, err := files.Launcher.Stat()
		if err == nil && info.Mode().Perm()&0100 == 0 {
			err = fmt.Errorf("restore owner execute permission on the installed libkrun launcher %s", filepath.Join(dir, "launcher"))
		}
		if err != nil {
			_ = files.Close()
			return nil, err
		}
	}
	return files, nil
}

func openImageFile(dir int, name string) (*os.File, error) {
	fd, err := unix.Openat(dir, name, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NONBLOCK|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: name, Err: err}
	}
	file := os.NewFile(uintptr(fd), name)
	info, err := file.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = fmt.Errorf("libkrun image %s must be a regular file", name)
	}
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	return file, nil
}

var errImageChanged = errors.New("checksum mismatch or file changed")

// ReadAt leaves the inherited file offset at zero. Large root files can take
// time to verify, so an interrupted installation observes cancellation here.
func verifyArtifact(ctx context.Context, f *os.File, want string, report func(int)) error {
	var before, after unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &before); err != nil {
		return err
	}
	h := sha256.New()
	r := io.NewSectionReader(f, 0, before.Size)
	buf := make([]byte, 128<<10)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := r.Read(buf)
		_, _ = h.Write(buf[:n])
		if report != nil && n > 0 {
			report(n)
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
	}
	if err := unix.Fstat(int(f.Fd()), &after); err != nil {
		return err
	}
	if before.Size != after.Size || before.Mtim != after.Mtim || before.Ctim != after.Ctim ||
		hex.EncodeToString(h.Sum(nil)) != want {
		return errImageChanged
	}
	return nil
}

// ResolveImage installs one explicit offline package. Read paths use the
// saved directory directly and never prepare media or select a default.
func ResolveImage(ctx context.Context, source string) (string, error) {
	return resolveImage(ctx, source, atomicfile.SyncDir)
}

func resolveImage(ctx context.Context, source string, syncStore func(string) error) (string, error) {
	if source == "" {
		return "", fmt.Errorf("use --vm-image DIR with the libkrun trial image for %s/%s and this build", runtime.GOOS, runtime.GOARCH)
	}
	source, err := filepath.Abs(source)
	if err != nil {
		return "", err
	}
	root, err := layout.VMImagesDir("libkrun")
	if err != nil {
		return "", err
	}
	// Resume and rollback both pass store/ID. A directory with any
	// other name is still an explicit source, even inside the store.
	var wantID string
	if filepath.Dir(source) == root {
		id := filepath.Base(source)
		if sum, err := hex.DecodeString(id); err == nil && len(sum) == sha256.Size && hex.EncodeToString(sum) == id {
			wantID = id
		}
	}
	// Check the source before creating the image store or its lock. Keep
	// exactly these descriptors through the copy, even across a rename.
	files, err := openImage(ctx, source, wantID)
	if wantID == "" && errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("use --vm-image DIR with the libkrun trial image for %s/%s and this build: %w", runtime.GOOS, runtime.GOARCH, err)
	}
	if err != nil {
		return "", err
	}
	defer func() { _ = files.Close() }()
	id := files.Image.ID()
	if filepath.Base(source) != id {
		return "", fmt.Errorf("select the trial image folder named %s with --vm-image DIR", id)
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return "", err
	}
	info, err := os.Lstat(root)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("restore the libkrun image store at %s as a real directory", root)
	}
	lock, err := lockImageStore(ctx, root)
	if err != nil {
		return "", err
	}
	defer func() { _ = lock.Close() }()
	dest := filepath.Join(root, id)
	_, err = os.Lstat(dest)
	existing := err == nil
	if errors.Is(err, os.ErrNotExist) {
		if err := installImage(ctx, files, root, dest); err != nil {
			return "", err
		}
		if err := syncStore(root); err != nil {
			return "", err
		}
	} else if err != nil {
		return "", err
	}
	// A concurrent installer may have published the same ID while we waited.
	// A damaged existing selection must never be overwritten in place.
	installed, err := openImage(ctx, dest, id)
	if err != nil {
		return "", err
	}
	if err := installed.Close(); err != nil {
		return "", err
	}
	// A prior rename may have succeeded but its directory sync failed.
	if existing {
		if err := syncStore(root); err != nil {
			return "", err
		}
	}
	return dest, nil
}

func lockImageStore(ctx context.Context, root string) (*os.File, error) {
	f, err := os.OpenFile(filepath.Join(root, ".prepare.lock"), os.O_CREATE|os.O_RDWR|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	for {
		if err = ctx.Err(); err != nil {
			break
		}
		err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			return f, nil
		}
		if !errors.Is(err, unix.EWOULDBLOCK) && !errors.Is(err, unix.EAGAIN) {
			break
		}
		select {
		case <-ctx.Done():
		case <-time.After(50 * time.Millisecond):
		}
	}
	_ = f.Close()
	return nil, err
}

// installImage ends at rename. The caller syncs the store under its lock.
func installImage(ctx context.Context, files *ImageFiles, root, dest string) error {
	stage, err := os.MkdirTemp(root, ".install-")
	if err != nil {
		return err
	}
	defer func() {
		if stage != "" {
			_ = os.RemoveAll(stage)
		}
	}()
	for _, file := range []*os.File{files.Kernel, files.Rootfs, files.Launcher} {
		mode := os.FileMode(0400)
		if file == files.Launcher {
			mode = 0500
		}
		if err := copyArtifact(ctx, file, stage, mode); err != nil {
			return fmt.Errorf("install libkrun %s: %w", file.Name(), err)
		}
	}
	raw, err := json.Marshal(files.Image)
	if err != nil {
		return err
	}
	// CreateFile syncs the manifest and its directory after all three
	// artifacts have been written and synced.
	if err := safepath.CreateFile(stage, "image.json", raw, 0400); err != nil {
		return err
	}
	check, err := openImage(ctx, stage, files.Image.ID())
	if err != nil {
		return err
	}
	if err := check.Close(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Rename(stage, dest); err != nil {
		return err
	}
	stage = ""
	return nil
}

// Keep sparse root images sparse, including a hole at the end.
func copyArtifact(ctx context.Context, src *os.File, dir string, mode os.FileMode) (err error) {
	out, err := os.OpenFile(filepath.Join(dir, src.Name()), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, out.Close()) }()
	buf, zero := make([]byte, 1<<20), make([]byte, 1<<20)
	var size int64
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, e := src.Read(buf)
		if n > 0 {
			size += int64(n)
			if bytes.Equal(buf[:n], zero[:n]) {
				_, err = out.Seek(int64(n), io.SeekCurrent)
			} else {
				_, err = out.Write(buf[:n])
			}
			if err != nil {
				return err
			}
		}
		if errors.Is(e, io.EOF) {
			break
		}
		if e != nil {
			return e
		}
	}
	if err := out.Truncate(size); err != nil {
		return err
	}
	if err := out.Chmod(mode); err != nil {
		return err
	}
	return out.Sync()
}
