//go:build !linux

package container

import (
	"context"
	"errors"

	"github.com/leogr/yoloctl/internal/spaceconfig"
)

// Boxes run in the VM. These let the host program and its tests build.
var errPlacesNeedLinux = errors.New("a box's folders can be opened only in the space's VM")

func checkFolder(context.Context, *spaceconfig.Config, string, bool) error {
	return errPlacesNeedLinux
}

func makeFolder(context.Context, *spaceconfig.Config, string) error { return errPlacesNeedLinux }

func readFile(context.Context, *spaceconfig.Config, string) ([]byte, error) {
	return nil, errPlacesNeedLinux
}

func mountPlaces(context.Context, string, []Place, func(Place) bool) error {
	return errPlacesNeedLinux
}

func clearPlaces(string) error { return errPlacesNeedLinux }

func withOwnMounts(func() error) error { return errPlacesNeedLinux }
