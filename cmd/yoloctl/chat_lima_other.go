//go:build !linux

package main

import (
	"context"
	"errors"
)

func runLimaChatInfrastructure(context.Context, []string) error {
	return errors.New("chat infrastructure for Lima runs inside the Linux guest")
}
