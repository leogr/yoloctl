//go:build !linux

package guest

import (
	"context"
	"errors"
	"io"

	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spaceenv"
)

func RunChat(context.Context, []string, func(io.Reader, any, int64) error) error {
	return errors.New("chat infrastructure for Lima runs inside the Linux guest")
}

func OfflineChatImport(context.Context, managedchat.Store, *managedchat.Room, *spaceenv.Context, []byte) ([]byte, error) {
	return nil, errors.New("offline chat import runs inside the Linux guest")
}
