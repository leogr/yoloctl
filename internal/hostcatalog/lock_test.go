package hostcatalog

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestSharedLockUsesCanonicalRootAndCallerCancellation(t *testing.T) {
	root := t.TempDir()
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	first, err := Acquire(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	started := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		close(started)
		lock, err := Acquire(ctx, alias)
		if lock != nil {
			_ = lock.Close()
		}
		done <- err
	}()
	<-started
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("contended acquisition: %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	second, err := Acquire(t.Context(), alias)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = second.Close() }()
	if second.Root() != first.Root() {
		t.Fatalf("alias used a separate catalog: %q, %q", second.Root(), first.Root())
	}
}
