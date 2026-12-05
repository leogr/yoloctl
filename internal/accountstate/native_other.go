//go:build !linux

package accountstate

import (
	"context"
	"errors"
)

// Only the Linux VM controller runs account storage natively.
func nativeAction(string) bool { return false }

func executeNative(context.Context, Request) (Result, error) {
	return Result{}, errors.New("native account storage requires the Linux VM controller")
}
