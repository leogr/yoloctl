package vm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/spaceconfig"
)

func TestFirecrackerAdmissionDetectsLimaOrphanInRecordedHome(t *testing.T) {
	if _, err := Driver("firecracker"); err != nil {
		t.Skip(err)
	}
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	home := filepath.Join(t.TempDir(), "recorded-lima")
	legacy, err := spaceconfig.New("peer", t.TempDir(), "personal")
	if err != nil {
		t.Fatal(err)
	}
	legacy.AccountDiskUUID = "peer-uuid"
	peer, _, err := spaceconfig.Split(legacy, os.Getuid(), os.Getgid(), "generation")
	if err != nil {
		t.Fatal(err)
	}
	peer.VM.Backend, peer.VM.LimaHome = "lima", home
	if err := peer.Save(); err != nil {
		t.Fatal(err)
	}
	orphan, err := layout.LimaInstanceDir(home, "dest")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(orphan, 0700); err != nil {
		t.Fatal(err)
	}
	if inst, found, err := New().LookupBackend(t.Context(), "available", "firecracker"); found || err != nil {
		t.Fatalf("unrelated Lima metadata blocks a new name: %+v %v %v", inst, found, err)
	}
	inst, found, err := New().LookupBackend(t.Context(), "dest", "firecracker")
	if err == nil || !strings.Contains(err.Error(), "conflicting lima VM metadata") {
		t.Fatalf("declared destination available with retained Lima orphan %s: found=%v instance=%+v error=%v", orphan, found, inst, err)
	}
}
