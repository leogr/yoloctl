//go:build !linux

package accountstate

import (
	"context"
	"errors"
	"io"
)

// Only the Linux VM controller runs account storage natively.
func nativeAction(string) bool { return false }

func executeNative(context.Context, Request) (Result, error) {
	return Result{}, errors.New("native account storage requires the Linux VM controller")
}

// ServeGuest runs only in the Linux space VM.
func ServeGuest(io.Reader, io.Writer) error {
	return errors.New("account storage operations run only in the Linux space VM")
}
