//go:build !linux

package main

import (
	"context"
	"errors"

	"github.com/leogr/yoloctl/internal/managedchat"
)

func runLimaChatInfrastructure(context.Context, []string) error {
	return errors.New("chat infrastructure for Lima runs inside the Linux guest")
}

func runOfflineChatImport(context.Context, managedchat.Store, *managedchat.Room, bool, []byte) ([]byte, error) {
	return nil, errors.New("offline chat import runs inside the Linux guest")
}
