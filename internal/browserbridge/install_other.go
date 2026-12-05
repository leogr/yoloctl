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

func BrowserCompatible(string) bool { return false }
