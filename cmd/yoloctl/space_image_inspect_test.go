package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/spaceconfig"
	vmhost "github.com/leogr/yoloctl/internal/vm"
)

// Inspect only the proposed image and the host's approved shares. Do not
// assemble controller mounts here: that also creates catalogue directories.
func TestInspectImageAndBootFolders(t *testing.T) {
	for _, missing := range []bool{false, true} {
		name := "present"
		if missing {
			name = "missing"
		}
		t.Run(name, func(t *testing.T) {
			boot := imageUpdateFixture(t)
			folder := canonicalTempDir(t)
			if missing {
				folder = filepath.Join(folder, "absent")
			}
			boot.Mounts = []spaceconfig.Mount{{Source: folder, Writable: true}}
			if err := boot.Save(); err != nil {
				t.Fatal(err)
			}
			before, err := readSpaceResourceSnapshot(boot.Name)
			if err != nil {
				t.Fatal(err)
			}
			source := filepath.Join(t.TempDir(), "candidate")
			if err := vmhost.CheckImageUpdate(boot); err != nil {
				t.Fatal(err)
			}
			change, err := vmhost.InspectImageUpdate(boot, source, false, "new")
			if err != nil || change.Source != source {
				t.Fatalf("image selection: %+v, %v", change, err)
			}
			mounts, err := shareMounts(boot)
			if err != nil || len(mounts) != 1 || mounts[0].Location != folder || !mounts[0].Writable {
				t.Fatalf("mounts: %+v, %v", mounts, err)
			}
			check := checkSharedFolders(onlyLookAtFolders(t.Context()), boot)
			open := vmhost.CheckBootFolders(boot.VM.Backend, mounts)
			if missing {
				if !IsUserError(check) || !strings.Contains(check.Error(), folder) || !strings.HasSuffix(check.Error(), wantPutBack) || !errors.Is(open, os.ErrNotExist) {
					t.Fatalf("missing folder: check %v, open %v", check, open)
				}
			} else if check != nil || open != nil {
				t.Fatalf("existing folder: check %v, open %v", check, open)
			}
			after, err := readSpaceResourceSnapshot(boot.Name)
			if err != nil {
				t.Fatal(err)
			}
			if !os.SameFile(before.info, after.info) || !bytes.Equal(before.data, after.data) || boot.VM != before.boot.VM || boot.ImageUpdate != nil {
				t.Fatal("inspection published or selected an image")
			}
			if _, err := os.Stat(source); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("inspection touched candidate: %v", err)
			}
			if missing {
				return
			}
			// Only Prepare gets the resolver. Neither operation has the
			// save, remove or start functions of the host transaction.
			calls := 0
			target, err := change.Prepare(t.Context(), func(_ context.Context, backend, got string) (string, error) {
				calls++
				if backend != boot.VM.Backend || got != source {
					t.Fatalf("prepared %q for %q", got, backend)
				}
				return "verified", nil
			})
			if err != nil || calls != 1 || target != "verified" {
				t.Fatalf("preparation: calls %d, target %q, error %v", calls, target, err)
			}
		})
	}
}
