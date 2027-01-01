//go:build (linux && amd64) || (libkrun && arm64 && (linux || darwin))

package main

import (
	"context"
	"errors"

	"github.com/leogr/yoloctl/internal/sshtransport"
)

func runVMSSH(ctx context.Context, args []string, ssh func(context.Context, string, string, []string, bool) error) error {
	if len(args) < 4 || (args[3] != "pipe" && args[3] != "tty") {
		return errors.New("invalid SSH transport mode")
	}
	err := ssh(ctx, args[1], args[2], args[4:], args[3] == "tty")
	if code, ok := sshtransport.ExitStatus(err); ok {
		return passthroughExitError{err: err, code: code}
	}
	return err
}
