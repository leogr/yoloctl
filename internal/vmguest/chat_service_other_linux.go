//go:build linux && !amd64 && !arm64

package vmguest

import (
	"context"
	"io"
	"os"
	"os/exec"

	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/vmwire"
)

const chatClientChild = "chat-client-child"

func listenChatClients() error { return nil }

func relayChatClient([]string) error { return chatServiceAvailable() }

func runChatClientChild([]string) error { return chatServiceAvailable() }

func chatServiceAvailable() error {
	return os.ErrNotExist
}

func runChatServiceChild(_ []string) error {
	return chatServiceAvailable()
}

func prepareChatService(_ vmwire.Boot, _ vmwire.Unit) (*exec.Cmd, func(), func(), error) {
	return nil, nil, nil, chatServiceAvailable()
}

func LimaChatChild([]string) error            { return chatServiceAvailable() }
func LimaChatProvisionState() (string, error) { return "absent", nil }
func InstallLimaChatProfile(io.Reader) error  { return chatServiceAvailable() }
func LimaChatUnit(_ context.Context, _ vmwire.Boot, req vmwire.UnitRequest) (string, error) {
	if req.Action == vmwire.ChatServiceCapabilityAction {
		return vmwire.ChatServiceUnavailable, nil
	}
	return "", chatServiceAvailable()
}
func LimaChatProcess(context.Context, string) (vmwire.UnitProcess, error) {
	return vmwire.UnitProcess{}, chatServiceAvailable()
}
func LimaChatServer(context.Context, vmwire.Boot, string, string, string) error {
	return chatServiceAvailable()
}
func LimaChatClient(context.Context, vmwire.Boot, string) error { return chatServiceAvailable() }

func RunOfflineChatImport(context.Context, managedchat.Store, *managedchat.Room, bool, []byte) ([]byte, error) {
	return nil, chatServiceAvailable()
}
