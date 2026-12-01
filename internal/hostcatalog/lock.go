// Package hostcatalog owns the writer lock for host-side definitions.
package hostcatalog

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
)

// Lock excludes cooperating writers under one canonical host config root.
type Lock struct {
	root string
	file *os.File
}

// Acquire waits for the writer lock until the caller cancels. An import takes
// its destination lifecycle lock before entering this lock.
func Acquire(ctx context.Context, root string) (*Lock, error) {
	if !filepath.IsAbs(root) || filepath.Clean(root) != root {
		return nil, errors.New("host catalog root must be a clean absolute path")
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	canonical, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	dir, err := unix.Open(canonical, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = unix.Close(dir) }()
	fd, err := unix.Openat(dir, ".host-catalog.lock", unix.O_RDWR|unix.O_CREAT|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0600)
	if err != nil {
		return nil, fmt.Errorf("open host catalog lock: %w", err)
	}
	file := os.NewFile(uintptr(fd), filepath.Join(canonical, ".host-catalog.lock"))
	if err := acquireFile(ctx, file); err != nil {
		return nil, errors.Join(err, file.Close())
	}
	return &Lock{root: canonical, file: file}, nil
}

func acquireFile(ctx context.Context, file *os.File) error {
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		return errors.New("host catalog lock must be a private regular file")
	}
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			return nil
		}
		if !errors.Is(err, unix.EWOULDBLOCK) && !errors.Is(err, unix.EAGAIN) {
			return fmt.Errorf("lock host catalog: %w", err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// Root returns the catalog root governed by the lock.
func (l *Lock) Root() string { return l.root }

// Close releases the lock.
func (l *Lock) Close() error { return l.file.Close() }
