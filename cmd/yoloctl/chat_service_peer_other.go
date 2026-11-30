//go:build !linux

package main

import (
	"net"

	"github.com/leogr/yoloctl/internal/vmservice"
)

func verifyChatServicePeer(_ *net.UnixConn, _, _, _ int, _ string) error {
	return vmservice.ErrChatServiceUnsupported
}
