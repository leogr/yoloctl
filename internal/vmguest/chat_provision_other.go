//go:build !linux

package vmguest

import "errors"

func LimaChatProvisionState() (string, error) {
	return "", errors.New("the Lima chat profile requires the native Linux guest")
}
