//go:build !linux

package main

import (
	"context"
	"errors"
	"io"
)

// runDataStorageView is only answered by Linux VM controllers.
func runDataStorageView(context.Context, string, io.Writer) error {
	return errors.New("the data disk is only measured inside the VM")
}
