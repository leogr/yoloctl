package vmwire

import (
	"errors"
	"slices"
	"strings"

	"github.com/leogr/yoloctl/internal/layout"
)

const (
	ChatServiceCapabilityAction = "chat-service-capability"
	ChatArchiveCheckAction      = "chat-archive-check"
	ChatArchiveStopAction       = "chat-archive-stop"
	ChatServiceCapability       = "yoloctl-chat-service/v3"
	ChatServiceLegacyCapability = "yoloctl-chat-service/v2"
	ChatServiceUnavailable      = "yoloctl-chat-service/unavailable"
	ChatServiceUnitPrefix       = "yoloctl-chat-"

	// The immutable image supplies these executables before a room can open.
	GuestAIRCServer   = "/usr/local/libexec/yoloctl/aircd"
	GuestAIRCClient   = "/usr/local/libexec/yoloctl/airc"
	LimaChatCommand   = "chat-service-internal"
	LimaChatProvision = "/etc/yoloctl/lima-chat-v1"
	LimaChatReceipt   = "/usr/local/libexec/yoloctl/chat-profile"
)

const chatServiceAction = "chat-server"

// ChatServiceUnit binds the one fixed daemon to a native disk and room. It
// carries no paths, environment or caller-selected executable.
func ChatServiceUnit(diskID, roomID string) (Unit, error) {
	if layout.ValidateIdentity(diskID) != nil || layout.ValidateIdentity(roomID) != nil {
		return Unit{}, errors.New("chat service requires a native disk and room identity")
	}
	return Unit{
		Name: ChatServiceUnitPrefix + roomID + ".service",
		Args: []string{chatServiceAction, diskID, roomID},
	}, nil
}

func ChatServiceUnitName(name string) bool {
	tail, ok := strings.CutPrefix(name, ChatServiceUnitPrefix)
	if !ok {
		return false
	}
	id, ok := strings.CutSuffix(tail, ".service")
	return ok && layout.ValidateIdentity(id) == nil
}

// ChatServiceBinding rejects any variation of the generated start request.
func ChatServiceBinding(u Unit) (diskID, roomID string, err error) {
	if len(u.Args) != 3 || len(u.Env) != 0 || u.Restart || u.Description != "" {
		return "", "", errors.New("invalid chat service start descriptor")
	}
	diskID, roomID = u.Args[1], u.Args[2]
	want, err := ChatServiceUnit(diskID, roomID)
	if err != nil {
		return "", "", err
	}
	if u.Name != want.Name || !slices.Equal(u.Args, want.Args) {
		return "", "", errors.New("chat service descriptor does not match its room identity")
	}
	return diskID, roomID, nil
}
