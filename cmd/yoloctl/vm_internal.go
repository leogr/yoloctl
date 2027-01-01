//go:build !libkrun || !((linux && (amd64 || arm64)) || (darwin && arm64))

package main

import "context"

func runVMInternal(ctx context.Context, args []string) error {
	return runFirecrackerInternal(ctx, args)
}
