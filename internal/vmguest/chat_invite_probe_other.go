//go:build !linux || (!amd64 && !arm64)

package vmguest

import (
	"context"
	"errors"
)

func InstalledChatFeatures(context.Context, bool) (ChatProgramFeatures, error) {
	return ChatProgramFeatures{}, errors.New("installed chat programs require the native Linux guest")
}
