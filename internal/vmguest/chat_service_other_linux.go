//go:build linux && !amd64

package vmguest

import (
	"os"
	"os/exec"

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
