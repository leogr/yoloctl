//go:build !linux

package browserbridge

import (
	"context"
	"errors"
)

func Install(context.Context) (string, error) {
	return "", errors.New("browser peers can only be installed in a Linux guest")
}

func VerifyBound(string) bool { return false }

func Compatible(string) (bool, bool) { return false, false }

func BoundNativeReleaseInstaller(string) (bool, error) {
	return false, errors.New("box programs can only be verified in a Linux guest")
}
