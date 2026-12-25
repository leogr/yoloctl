//go:build !linux

package vmguest

import (
	"context"
	"errors"

	"github.com/leogr/yoloctl/internal/vmwire"
)

var errLimaChatGuest = errors.New("the Lima chat profile requires the native Linux guest")

func LimaChatProvisionState() (string, error) { return "", errLimaChatGuest }

func LimaChatProcess(context.Context, string) (vmwire.UnitProcess, error) {
	return vmwire.UnitProcess{}, errLimaChatGuest
}
