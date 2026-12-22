package vm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/spaceconfig"
)

// A space whose folder can't be read may own the same disk, so the deletion
// waits. The healthy space itself stays usable.
func TestDiskDeletionNeedsEveryPossibleOwner(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every folder")
	}
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir()) // no limactl
	const disk = "11111111111111111111111111111111"
	for _, name := range []string{"one", "two"} {
		boot := &spaceconfig.Bootstrap{SchemaVersion: 3, Name: name, DiskID: disk, DiskUUID: "uuid", UID: 1000, GID: 1000, Bundle: "bundle", Generation: "generation",
			VM: spaceconfig.VMSettings{Backend: "lima", CPUs: 2, Memory: "2GiB", Disk: "30GiB"}}
		if err := boot.Save(); err != nil {
			t.Fatal(err)
		}
	}
	path, err := layout.SpaceConfigPath("two")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(path)
	if err := os.Chmod(dir, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if err := New().DeleteAccountDisk(t.Context(), disk); err == nil || !strings.Contains(err.Error(), `check space "two"`) {
		t.Errorf("deletion beside an unreadable space: %v", err)
	}
	if err := New().CheckAccountDiskDeletion(t.Context(), "one", disk); err == nil || !strings.Contains(err.Error(), `check space "two"`) {
		t.Errorf("the check before the VM is removed: %v", err)
	}
	if _, err := AccountDiskDir(disk); err != nil {
		t.Errorf("the healthy space lost its disk: %v", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := New().DeleteAccountDisk(t.Context(), disk); err == nil || !strings.Contains(err.Error(), "multiple spaces") {
		t.Errorf("deletion of a shared disk: %v", err)
	}
}
