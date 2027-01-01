//go:build libkrun && arm64

package libkrun

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDarwinResolveImageChecksSocketsBeforeInstall(t *testing.T) {
	source := fixtureMedia(t)
	home := filepath.Join(t.TempDir(), "unused")
	t.Setenv("YOLOCTL_HOME", home)
	tmp := filepath.Join(privateDir(t), strings.Repeat("x", 95))
	if err := os.Mkdir(tmp, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", tmp)

	d := Driver{}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := d.ResolveImage(ctx, source); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled selection: %v", err)
	}
	if got, err := d.ResolveImage(t.Context(), source); got != "" || err == nil || !strings.Contains(err.Error(), "shorter TMPDIR") {
		t.Fatalf("long socket paths selected %q, err %v", got, err)
	}
	if _, err := os.Lstat(home); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("selection touched the image store before checking sockets: %v", err)
	}
}
