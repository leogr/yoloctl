//go:build linux && (amd64 || arm64)

package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/vmguest"
	"github.com/leogr/yoloctl/internal/vmwire"
)

// Somebody went back to an earlier yoloctl and upgrades again. The VM still has
// the chat service's profile, but the installed program can't say how the
// service is. The inspector finds out without it.
func TestTheChatIsInspectedWithoutTheInstalledProgram(t *testing.T) {
	const child = "YOLOCTL_TEST_CHAT_INSPECTOR"
	if os.Getenv(child) == "" {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^"+t.Name()+"$")
		cmd.Env = append(os.Environ(), child+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v", out, err)
		}
		return
	}
	disk, bin := t.TempDir(), t.TempDir()
	room := &managedchat.Room{ID: strings.Repeat("b", 32), DiskID: strings.Repeat("a", 32), Backend: managedchat.ServerBackendVM}
	unit, err := vmwire.ChatServiceUnit(room.DiskID, room.ID)
	if err != nil {
		t.Fatal(err)
	}
	systemctl := "#!/bin/sh\n[ \"$1\" = show ] || exit 97\ncat <<'END'\nId=" + unit.Name +
		"\nLoadState=not-found\nActiveState=inactive\nMainPID=0\nInvocationID=\nControlGroup=\nEND\n"
	if err := os.WriteFile(filepath.Join(bin, "systemctl"), []byte(systemctl), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := spaceenv.Configure(spaceenv.Context{
		Schema: 1, Space: "work", DiskID: room.DiskID, DiskUUID: "fixture", DiskMount: disk,
		ConfigDir: filepath.Join(disk, "config"), CatalogDir: spaceenv.CatalogRoot, HostConfigRoot: filepath.Join(disk, "host"),
		UID: 1000, GID: 1000, Bundle: "earlier", Generation: "fixture", ServiceManager: "systemd",
	}); err != nil {
		t.Fatal(err)
	}
	limaChatProvisionState = func() (string, error) { return "installed", nil }
	installedChatFeatures = func(context.Context, bool) (vmguest.ChatProgramFeatures, error) {
		return vmguest.ChatProgramFeatures{Invites: true, UploadIDs: true}, nil
	}
	var fact retainedChatRoom
	if err := inspectRetainedChatWriter(t.Context(), room, &fact); err != nil {
		t.Fatal(err)
	}
	if fact.Writer != "inactive" || fact.Distribution != "invites" || !fact.UploadIDs {
		t.Fatalf("room: %+v", fact)
	}
}
