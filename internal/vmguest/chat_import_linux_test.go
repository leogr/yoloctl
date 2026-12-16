//go:build amd64 || arm64

package vmguest

import (
	"testing"

	"github.com/leogr/yoloctl/internal/managedchat"
	"golang.org/x/sys/unix"
)

func TestOfflineChatImportAllowsWALSidecarsOnlyInData(t *testing.T) {
	want := map[string]uintptr{
		chatSandboxProgram:            unix.MS_RDONLY,
		managedchat.ServerConfigMount: unix.MS_RDONLY | unix.MS_NOEXEC,
		managedchat.ServerDataMount:   unix.MS_NOEXEC,
	}
	for _, projection := range chatImportProjections() {
		flags, ok := want[projection.path]
		if !ok || projection.flags != flags {
			t.Fatalf("unexpected offline projection %+v", projection)
		}
		delete(want, projection.path)
	}
	if len(want) != 0 {
		t.Fatalf("missing offline projections %v", want)
	}
}
