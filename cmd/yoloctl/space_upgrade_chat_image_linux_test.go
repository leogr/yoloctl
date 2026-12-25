//go:build linux && (amd64 || arm64)

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/vmwire"
)

// A room of v0.5.0 on Firecracker: its server ran in a box, and its VM image
// has no chat programs. The inspector really looks for them here.
func TestAFirecrackerImageWithoutChatIsAPredecessor(t *testing.T) {
	const child = "YOLOCTL_TEST_CHAT_IMAGE"
	if os.Getenv(child) == "" {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^"+t.Name()+"$")
		cmd.Env = append(os.Environ(), child+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v", out, err)
		}
		return
	}
	if _, err := os.Lstat(vmwire.GuestAIRCServer); err == nil {
		t.Skip("this machine has the chat programs")
	}
	snapshot, room := readRC5Room(t)
	store, _ := rc5Disk(t, room.DiskID, "firecracker")
	if err := safepath.WriteFile(store.Disk, layout.ChatManifest, snapshot.Room, 0600); err != nil {
		t.Fatal(err)
	}
	if err := store.Prepare(room); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	nerdctl := "#!/bin/sh\necho '1 errors: [no such object " + room.Server.Name + "]' >&2\nexit 1\n"
	if err := os.WriteFile(filepath.Join(bin, "nerdctl"), []byte(nerdctl), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	inventory, err := readRetainedChatSnapshot(t.Context(), store, chatUpgradeInventoryRequest{}, store.Disk, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if got := inventory.Room; got == nil || got.ID != room.ID || !got.Move || got.Distribution != "predecessor" || got.UploadIDs || got.Writer != "absent" {
		t.Fatalf("room: %+v", got)
	}
}
