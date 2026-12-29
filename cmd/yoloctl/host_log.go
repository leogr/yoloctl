package main

import (
	"context"
	"io"

	"github.com/leogr/yoloctl/internal/logging"
	vmhost "github.com/leogr/yoloctl/internal/vm"
)

func tailHostLog(ctx context.Context, space string, lines int, follow bool, stdout io.Writer) error {
	return tailHostLogWithSettings(ctx, space, lines, follow, stdout, logging.CurrentSettings())
}

func tailHostLogWithSettings(ctx context.Context, space string, lines int, follow bool, stdout io.Writer, settings logging.Settings) error {
	return vmhost.HostLog{Space: space}.Tail(ctx, lines, follow, stdout, settings)
}
