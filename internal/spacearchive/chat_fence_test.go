package spacearchive

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/managedchat"
)

// A room carrying a pending channel lifecycle keeps the public export fence;
// only the private backup taken before a move may hold it.
func TestPendingLifecycleIsExportedOnlyInThePrivateBackup(t *testing.T) {
	disk, boot := fixture(t)
	boot.UID, boot.GID = os.Geteuid(), os.Getegid()
	s := managedchat.Store{Disk: disk, DiskID: boot.DiskID, UID: boot.UID, GID: boot.GID}
	i := managedchat.Inventory{Complete: true, Declarations: map[string]string{}, Runtime: map[string]bool{}}
	room, err := s.EnsureBackend("", "person", i, managedchat.ServerBackendVM)
	if err != nil {
		t.Fatal(err)
	}
	if room, err = s.CreateChannel(room.ID, "#build", room.Generation, i); err != nil {
		t.Fatal(err)
	}
	build := room.ChannelCatalog()[1]
	if room, err = s.ArchiveChannel(room.ID, build.ID, "5828f45c-8d70-4ecd-83e4-73a24efd1c23", room.Generation, i); err != nil || !room.ChannelLifecyclePending {
		t.Fatalf("archive fixture: %v", err)
	}
	var public bytes.Buffer
	if err := WriteState(t.Context(), &public, disk, boot); err == nil || !strings.Contains(err.Error(), "channel lifecycle is pending") {
		t.Fatalf("public export with a pending lifecycle: %v", err)
	}
	var backup bytes.Buffer
	if err := WriteChatBackup(t.Context(), &backup, disk, boot); err != nil || backup.Len() == 0 {
		t.Fatalf("private backup with a pending lifecycle: %v", err)
	}
}
