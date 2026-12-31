package main

import (
	"context"
	"errors"

	"github.com/leogr/yoloctl/internal/firecracker"
)

func runFirecrackerInternal(ctx context.Context, args []string) error {
	if len(args) >= 4 && args[0] == "ssh" {
		return runVMSSH(ctx, args, firecracker.SSH)
	}
	if len(args) != 2 {
		return errors.New("invalid private VM command")
	}
	switch args[0] {
	case "helper":
		return firecracker.Helper(ctx, args[1])
	case "proxy":
		return firecracker.Proxy(ctx, args[1])
	default:
		return errors.New("unknown private VM command")
	}
}
