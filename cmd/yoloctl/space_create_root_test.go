package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/layout"
)

func TestRootSpaceRefusal(t *testing.T) {
	for _, tt := range []struct{ action, goos, want string }{
		{"create", "linux", "yoloctl can't create a space as root. Run it as your normal user, without sudo; that user needs read and write access to /dev/kvm."},
		{"create", "darwin", "yoloctl can't create a space as root. Run it as your normal user, without sudo."},
		{"import", "linux", "yoloctl can't import a space as root. Run it as your normal user, without sudo; that user needs read and write access to /dev/kvm."},
		{"import", "darwin", "yoloctl can't import a space as root. Run it as your normal user, without sudo."},
	} {
		if got := rootSpaceRefusal(tt.action, tt.goos).Error(); got != tt.want {
			t.Errorf("%s on %s: got %q, want %q", tt.action, tt.goos, got, tt.want)
		}
	}
}

// Under sudo the config folder can be the person's own. Whatever root creates
// there would stop the run without sudo.
func TestRootLeavesNothingBehind(t *testing.T) {
	shortYoloctlHome(t)
	stubOperatorClient(t, nil)
	old := hostUID
	t.Cleanup(func() { hostUID = old })
	hostUID = func() int { return 0 }
	archive := filepath.Join(t.TempDir(), "missing.tar.gz")
	for action, run := range map[string]func() error{
		"create": func() error {
			return runHostSpace(t, "create", "work", "--account", "me", "--workdir", t.TempDir())
		},
		"import": func() error { return runSpaceCommand(t, newSpaceImportCmd(), "work", archive) },
	} {
		if err := run(); err == nil || err.Error() != rootSpaceRefusal(action, runtime.GOOS).Error() || !IsUserError(err) {
			t.Errorf("%s: got %v", action, err)
		}
	}
	root, err := layout.ConfigRoot()
	if err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(root); err != nil && !errors.Is(err, fs.ErrNotExist) || len(entries) != 0 {
		t.Errorf("left behind: %v, %v", entries, err)
	}
	// The preview creates no space, so it still reads the archive.
	if err := runSpaceCommand(t, newSpaceImportCmd(), "work", archive, "--preview"); err == nil || strings.Contains(err.Error(), "as root") {
		t.Errorf("preview: got %v", err)
	}
	// The startup before the command creates the Lima folder for other runs.
	spellings := [][]string{{"space", "create", "work"}, {"sp", "create", "work"}, {"-q", "space", "create"}, {"sp", "import", "work", archive}, {"-q", "space", "import", "work", archive}}
	for _, args := range spellings {
		if !readOnlyStartup(args) {
			t.Errorf("%q creates the Lima folder as root", args)
		}
	}
	if readOnlyStartup([]string{"space", "start", "create"}) {
		t.Error("another command with the word create skips the Lima folder")
	}
	hostUID = func() int { return 501 }
	for _, args := range spellings {
		if readOnlyStartup(args) {
			t.Errorf("%q skips the Lima folder for a normal user", args)
		}
	}
}
