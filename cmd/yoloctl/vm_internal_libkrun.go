//go:build libkrun && ((linux && (amd64 || arm64)) || (darwin && arm64))

package main

import (
	"context"

	"github.com/leogr/yoloctl/internal/libkrun"
)

func runVMInternal(ctx context.Context, args []string) error {
	if len(args) == 2 && args[0] == "libkrun-helper" {
		return libkrun.Helper(ctx, args[1])
	}
	if len(args) > 0 && args[0] == "libkrun-ssh" {
		return runVMSSH(ctx, args, libkrun.SSH)
	}
	return runFirecrackerInternal(ctx, args)
}
