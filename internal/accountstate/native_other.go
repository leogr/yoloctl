//go:build !linux

package accountstate

import (
	"context"
	"errors"
	"io"
	"os/exec"
)

// Only the Linux VM controller runs account storage natively.
func nativeAction(string) bool { return false }

// selfGuestCommand fails: only a Linux VM process runs its own action.
func selfGuestCommand(context.Context) *exec.Cmd {
	return &exec.Cmd{Err: errors.New("native account storage requires the Linux VM controller")}
}

func executeNative(context.Context, Request) (Result, error) {
	return Result{}, errors.New("native account storage requires the Linux VM controller")
}

// ServeGuest runs only in the Linux space VM.
func ServeGuest(io.Reader, io.Writer) error {
	return errors.New("account storage operations run only in the Linux space VM")
}
