//go:build !linux

package browserbridge

import (
	"context"
	"errors"
)

func Install(context.Context) (string, error) {
	return "", errors.New("browser peers can only be installed in a Linux guest")
}

// CurrentSetDamage finds no damage outside a Linux guest, where no set is
// installed.
func CurrentSetDamage() error { return nil }

func VerifyBound(string) bool { return false }

func HasCodexResumeListener(string) (bool, error) {
	return false, errors.New("Codex resume listener inspection requires a Linux guest")
}

func Compatible(string) (bool, bool) { return false, false }

func BoundNativeReleaseInstaller(string) (bool, error) {
	return false, errors.New("box programs can only be verified in a Linux guest")
}
