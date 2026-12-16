//go:build linux

package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/leogr/yoloctl/internal/vmguest"
	"github.com/leogr/yoloctl/internal/vmwire"
)

func main() {
	if e := vmguest.Run(os.Args[1:]); e != nil {
		// The client already wrote its own diagnostic and report.
		var exit vmwire.ChatClientExit
		if errors.As(e, &exit) && exit.Status == 1 {
			os.Exit(vmwire.ChatClientFailureExit)
		}
		fmt.Fprintln(os.Stderr, "microVM:", e)
		os.Exit(1)
	}
}
