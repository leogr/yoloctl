package vmguest

import (
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/vmwire"
)

func TestChatServiceManagerBindsTheFixedUnitToTheBootDisk(t *testing.T) {
	disk := strings.Repeat("a", 32)
	room := strings.Repeat("b", 32)
	u, err := vmwire.ChatServiceUnit(disk, room)
	if err != nil {
		t.Fatal(err)
	}
	if err := validateUnit(u, true); err != nil {
		t.Fatal(err)
	}
	if err := validateUnit(vmwire.Unit{Name: u.Name}, false); err != nil {
		t.Fatal(err)
	}
	if err := validateUnit(u, false); err == nil {
		t.Fatal("observation accepted launch parameters")
	}
	other := vmwire.Boot{DiskID: strings.Repeat("c", 32), UID: 1000, GID: 1000}
	if _, _, _, err := prepareChatService(other, u); err == nil || !strings.Contains(err.Error(), "native disk") {
		t.Fatalf("launch request for wrong disk: %v", err)
	}
	u.Args[0] = "/bin/sh"
	if err := validateUnit(u, true); err == nil {
		t.Fatal("accepted a caller-selected executable")
	}
}
