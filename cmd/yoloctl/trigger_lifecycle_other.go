//go:build !linux

package main

import (
	"context"

	"github.com/leogr/yoloctl/internal/controller"
)

func startControllerTriggers(_ context.Context, _ *controller.Server) func() {
	return func() {}
}
