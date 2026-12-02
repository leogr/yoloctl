package vmservice

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/vmwire"
)

func TestLimaChatRetirementDoesNotRequireTheCurrentPin(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir := t.TempDir()
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	manifest := filepath.Join(dir, "request.json")
	t.Setenv("LIMA_CHAT_RETIREMENT_TEST_REQUEST", manifest)
	if err := os.WriteFile(filepath.Join(dir, "limactl"), []byte(`#!/bin/sh
set -eu
[ "$1" = shell ] && [ "$2" = yolo-fixture ] && [ "$3" = -- ] && [ "$4" = sudo ]
[ "$5" = /opt/yoloctl/bin/yoloctl ] && [ "$6" = chat-service-internal ] && [ "$7" = unit ]
cat > "$LIMA_CHAT_RETIREMENT_TEST_REQUEST"
if grep -q 'chat-service-capability' "$LIMA_CHAT_RETIREMENT_TEST_REQUEST"; then
  echo 'old installed profile and new controller pin differ' >&2
  exit 1
fi
`), 0o700); err != nil {
		t.Fatal(err)
	}
	const diskID, roomID = "11111111111111111111111111111111", "22222222222222222222222222222222"
	unit, err := vmwire.ChatServiceUnit(diskID, roomID)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		action string
		stop   bool
	}{
		{vmwire.ChatArchiveCheckAction, false},
		{vmwire.ChatArchiveStopAction, true},
	} {
		if err := QuiesceChatForArchive(t.Context(), container.New("fixture"), diskID, roomID, tc.stop); err != nil {
			t.Fatalf("%s could not reach old-writer retirement: %v", tc.action, err)
		}
		raw, err := os.ReadFile(manifest)
		if err != nil {
			t.Fatal(err)
		}
		var request vmwire.UnitRequest
		if err := json.Unmarshal(raw, &request); err != nil || request.Action != tc.action || request.Unit.Name != unit.Name {
			t.Fatalf("%s got request %+v, %v", tc.action, request, err)
		}
		if disk, room, err := vmwire.ChatServiceBinding(request.Unit); err != nil || disk != diskID || room != roomID {
			t.Fatalf("wrong binding for %s: %q %q %v", tc.action, disk, room, err)
		}
	}
}
