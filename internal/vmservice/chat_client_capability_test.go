package vmservice

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/vmwire"
)

// The controller keeps a stream's SystemMessages only for a guest init that
// answers the read-only capability query. An older init refuses the query
// before any effect, which means the plain request; any other answer or
// failure is an error. Without a Firecracker space (Lima) the client is this
// binary and nothing is asked.
func TestChatClientSystemMessagesAsksOnlyTheImagesInit(t *testing.T) {
	previous := chatClientCapabilityRequest
	t.Cleanup(func() { chatClientCapabilityRequest = previous })
	if os.Getenv("YOLOCTL_TEST_CHAT_CLIENT_CAPABILITY") != "1" {
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
		chatClientCapabilityRequest = func(context.Context, *container.Client, vmwire.UnitRequest) (string, error) {
			t.Fatal("asked a guest whose client is this binary")
			return "", nil
		}
		if ok, err := ChatClientSystemMessages(t.Context(), container.New("test"), "yoloctl-chat-x.service"); err != nil || !ok {
			t.Fatal(ok, err)
		}
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestChatClientSystemMessagesAsksOnlyTheImagesInit$")
		cmd.Env = append(os.Environ(), "YOLOCTL_TEST_CHAT_CLIENT_CAPABILITY=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return
	}
	disk := t.TempDir()
	if err := spaceenv.Configure(spaceenv.Context{Schema: 1, Space: "test", DiskID: strings.Repeat("a", 32), DiskUUID: "fixture", DiskMount: disk, ConfigDir: filepath.Join(disk, "config"), CatalogDir: spaceenv.CatalogRoot, HostConfigRoot: filepath.Join(disk, "host"), UID: 1000, GID: 1000, Bundle: "fixture", Generation: "fixture", ServiceManager: "microvm"}); err != nil {
		t.Fatal(err)
	}
	chat, err := vmwire.ChatServiceUnit(strings.Repeat("a", 32), strings.Repeat("b", 32))
	if err != nil {
		t.Fatal(err)
	}
	oldExit := exec.CommandContext(t.Context(), "sh", "-c", "exit 1").Run()
	var exit *exec.ExitError
	if !errors.As(oldExit, &exit) || exit.ExitCode() != 1 {
		t.Fatal(oldExit)
	}
	action := vmwire.ChatClientCapabilityAction
	for _, test := range []struct {
		name     string
		answer   string
		queryErr error
		want     bool
		fails    bool
	}{
		{name: "supported", answer: vmwire.ChatClientCapability, want: true},
		{name: "old action check", queryErr: unitRequestError(action, oldExit, "microVM: unknown guest service action \"chat-client-capability\"\n")},
		{name: "old identity check", queryErr: unitRequestError(action, oldExit, "microVM: invalid managed service identity\n")},
		{name: "another answer", answer: "yoloctl-chat-client/other", fails: true},
		{name: "empty answer", fails: true},
		{name: "connection reset", queryErr: unitRequestError(action, oldExit, "microVM: read unix /run/control.sock: connection reset by peer\n"), fails: true},
		{name: "caller deadline", queryErr: context.DeadlineExceeded, fails: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			caller, stop := context.WithTimeout(t.Context(), time.Minute)
			defer stop()
			calls := 0
			chatClientCapabilityRequest = func(ctx context.Context, _ *container.Client, req vmwire.UnitRequest) (string, error) {
				calls++
				if got, _ := ctx.Deadline(); !got.Equal(func() time.Time { d, _ := caller.Deadline(); return d }()) {
					t.Fatalf("the query left the caller's deadline: %v", got)
				}
				if req.Action != action || req.Unit.Name != chat.Name || len(req.Unit.Args) != 0 || len(req.Unit.Env) != 0 || req.Unit.Restart || req.Unit.Description != "" {
					t.Fatal("the capability query carried effects", req)
				}
				return test.answer, test.queryErr
			}
			ok, err := ChatClientSystemMessages(caller, container.New("test"), chat.Name)
			if calls != 1 || ok != test.want || (err != nil) != test.fails {
				t.Fatal(calls, ok, err)
			}
			if test.fails && test.queryErr != nil && !errors.Is(err, test.queryErr) {
				t.Fatal("lost the query's cause", err)
			}
		})
	}
	export := vmwire.ChatExportCapabilityAction
	for _, tc := range []struct {
		answer  string
		problem error
		remedy  bool
	}{
		{vmwire.ChatExportCapability, nil, false},
		{"", unitRequestError(export, oldExit, "microVM: unknown guest service action "+strconv.Quote(export)), true},
		{"", unitRequestError(export, oldExit, "microVM: invalid managed service identity"), true},
		{"", syscall.ECONNRESET, false},
		{vmwire.ChatClientCapability, nil, false},
	} {
		chatClientCapabilityRequest = func(_ context.Context, _ *container.Client, req vmwire.UnitRequest) (string, error) {
			if req.Action != export || !reflect.DeepEqual(req.Unit, Unit{Name: chat.Name}) {
				t.Fatal(req)
			}
			return tc.answer, tc.problem
		}
		err := RequireChatExportDownload(t.Context(), container.New("test"), chat.Name)
		if (err == nil) != (tc.answer == vmwire.ChatExportCapability) || (err != nil && strings.Contains(err.Error(), "--update-vm-image")) != tc.remedy {
			t.Fatal(tc, err)
		}
		if tc.problem == syscall.ECONNRESET && !errors.Is(err, tc.problem) {
			t.Fatal(err)
		}
	}
	// A host-side transport error with the same words is not an older init.
	if err := unitRequestError(action, syscall.ECONNRESET, "microVM: invalid managed service identity"); errors.Is(err, errChatClientCapabilityUnknown) {
		t.Fatal(err)
	}
}
