package vm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/spaceconfig"
)

func makeLimaOrphanInRecordedHome(t *testing.T, name string) string {
	t.Helper()
	home := filepath.Join(t.TempDir(), "recorded-lima")
	legacy, err := spaceconfig.New("peer", t.TempDir(), "personal")
	if err != nil {
		t.Fatal(err)
	}
	legacy.AccountDiskUUID = "peer-uuid"
	peer, _, err := spaceconfig.Split(legacy, 1000, 1000, "generation")
	if err != nil {
		t.Fatal(err)
	}
	peer.VM.Backend, peer.VM.LimaHome = "lima", home
	if err := peer.Save(); err != nil {
		t.Fatal(err)
	}
	orphan, err := layout.LimaInstanceDir(home, name)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(orphan, 0700); err != nil {
		t.Fatal(err)
	}
	return orphan
}

func TestFirecrackerAdmissionDetectsLimaOrphanInRecordedHome(t *testing.T) {
	if _, err := Driver("firecracker"); err != nil {
		t.Skip(err)
	}
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	orphan := makeLimaOrphanInRecordedHome(t, "dest")
	if inst, found, err := New().LookupBackend(t.Context(), "available", "firecracker"); found || err != nil {
		t.Fatalf("unrelated Lima metadata blocks a new name: %+v %v %v", inst, found, err)
	}
	inst, found, err := New().LookupBackend(t.Context(), "dest", "firecracker")
	if err == nil || !strings.Contains(err.Error(), "conflicting lima VM metadata") {
		t.Fatalf("declared destination available with retained Lima orphan %s: found=%v instance=%+v error=%v", orphan, found, inst, err)
	}
}

// A person's shell in the VM starts where Lima puts it, not in a folder of the
// computer that the VM has under another name.
func TestAShellInLimaDoesNotFollowTheCaller(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "limactl"), []byte("#!/bin/sh\npwd\necho \"$*\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	for want, args := range map[string][]string{"shell yolo-work": nil, "shell yolo-work -- ls app": {"ls", "app"}} {
		if out, err := (limaDriver{}).InteractiveShell(t.Context(), "work", args).Output(); err != nil || string(out) != "/\n"+want+"\n" {
			t.Errorf("%q: %q, %v", args, out, err)
		}
	}
}
