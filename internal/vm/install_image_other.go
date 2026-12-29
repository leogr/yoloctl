//go:build !linux || !amd64

package vm

import "errors"

func readDefaultImage() (string, error) {
	return "", errors.New("the Firecracker backend is unavailable in this host build")
}
