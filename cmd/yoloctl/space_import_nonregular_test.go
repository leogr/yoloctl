package main

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/spaceconfig"
	"golang.org/x/sys/unix"
)

// The parent supplies a private fake Lima environment and enforces a harness
// deadline. A FIFO with no writer must be refused as a non-regular archive;
// the command's own context is canceled well before the parent kills it.
func TestSpaceImportRefusesNonregularSourceWithoutBlocking(t *testing.T) {
	const childSource, childHome = "TEST_IMPORT_NONREGULAR_SOURCE", "TEST_IMPORT_NONREGULAR_HOME"
	if source := os.Getenv(childSource); source != "" {
		// A test binary drops an inherited YOLOCTL_HOME. Without the parent's
		// short one, macOS refuses the Lima socket path before the archive.
		t.Setenv("YOLOCTL_HOME", os.Getenv(childHome))
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		cmd := newSpaceImportCmd()
		cmd.SetContext(ctx)
		cmd.SetErr(io.Discard)
		cmd.SetOut(io.Discard)
		if err := cmd.Flags().Set("backend", "lima"); err != nil {
			t.Fatal(err)
		}
		t.Log("calling import with a nonregular archive source")
		err := importSpace(cmd, []string{"restored", source})
		if err == nil || !strings.Contains(err.Error(), "space archive must be a regular file") {
			t.Fatalf("nonregular source: %v", err)
		}
		if exists, err := spaceconfig.Exists("restored"); err != nil || exists {
			t.Fatalf("published a destination: %t, %v", exists, err)
		}
		return
	}
	fakeLima(t)
	dir := t.TempDir()
	fifo := filepath.Join(dir, "backup.tar.gz")
	if err := unix.Mkfifo(fifo, 0600); err != nil {
		t.Skipf("FIFO fixture unavailable: %v", err)
	}
	link := filepath.Join(dir, "link-to-backup")
	if err := os.Symlink(fifo, link); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, source string }{{"directory-control", dir}, {"fifo", fifo}, {"symlink-to-fifo", link}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestSpaceImportRefusesNonregularSourceWithoutBlocking$", "-test.v")
			cmd.Env = append(os.Environ(), childSource+"="+tc.source, childHome+"="+os.Getenv("YOLOCTL_HOME"))
			out, err := cmd.CombinedOutput()
			if ctx.Err() != nil {
				t.Fatalf("import hung beyond its own canceled context: %v\n%s", ctx.Err(), out)
			}
			if err != nil {
				t.Fatalf("child: %v\n%s", err, out)
			}
		})
	}
}
