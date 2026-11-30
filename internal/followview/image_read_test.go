package followview

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/chatimage"
)

// A picture is read whole up to 4 MiB through the host and the VM reader;
// one byte more, a symlink, a directory or a path outside the root is
// refused, and on the VM a grant removed before the read refuses it.
func TestReadImage(t *testing.T) {
	root := fixtureDir(t)
	exact := bytes.Repeat([]byte{0x89}, imageBytes)
	writeFixture(t, filepath.Join(root, "exact.png"), exact)
	writeFixture(t, filepath.Join(root, "over.png"), append(exact, 1))
	writeFixture(t, filepath.Join(root, "small.png"), []byte("\x89PNG"))
	if err := os.Symlink(filepath.Join(root, "small.png"), filepath.Join(root, "link.png")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "dir.png"), 0700); err != nil {
		t.Fatal(err)
	}
	outside := fixtureDir(t)
	writeFixture(t, filepath.Join(outside, "other.png"), []byte("x"))
	granted := true
	readers := map[string]func(string) ([]byte, error){
		"host": func(p string) ([]byte, error) { return HostReader{Root: root}.ReadImage(context.Background(), p) },
		"vm": func(p string) ([]byte, error) {
			r := pythonReader(p, func() []string {
				if granted {
					return []string{root, outside}
				}
				return nil
			})
			r.Root = root
			return r.ReadImage(context.Background(), p)
		},
	}
	for name, read := range readers {
		t.Run(name, func(t *testing.T) {
			if got, err := read(filepath.Join(root, "exact.png")); err != nil || !bytes.Equal(got, exact) {
				t.Fatalf("exactly 4 MiB: %d bytes, %v", len(got), err)
			}
			if got, err := read(filepath.Join(root, "small.png")); err != nil || string(got) != "\x89PNG" {
				t.Fatalf("small: %q %v", got, err)
			}
			// Over the bound is "too large" for the image hosts.
			if _, err := read(filepath.Join(root, "over.png")); !errors.Is(err, chatimage.ErrTooLarge) {
				t.Errorf("over 4 MiB: %v", err)
			}
			for _, bad := range []string{"over.png", "link.png", "dir.png"} {
				if _, err := read(filepath.Join(root, bad)); err == nil {
					t.Errorf("%s was read", bad)
				}
			}
			if _, err := read(filepath.Join(outside, "other.png")); err == nil {
				t.Error("a file outside the navigation root was read")
			}
		})
	}
	granted = false
	if _, err := readers["vm"](filepath.Join(root, "small.png")); err == nil || !strings.Contains(err.Error(), "grants") {
		t.Fatalf("a removed grant still reads: %v", err)
	}
}
