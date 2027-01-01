//go:build libkrun

package libkrun

import (
	"log/slog"
	"syscall"
)

// raiseOpenFiles lets the launcher open as many files as the hard limit
// permits. The folder server in it keeps files open while the guest uses
// them, for all folders together, and a shell often allows only 1024, or
// 256 on macOS. Go has raised the limit of this program already, but gives
// a child the shell's limit back until the program sets the limit itself.
func raiseOpenFiles() {
	var limit syscall.Rlimit
	err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &limit)
	if err == nil {
		err = syscall.Setrlimit(syscall.RLIMIT_NOFILE, &limit)
	}
	if err != nil {
		slog.Warn("VM limit for open files was not raised", "err", err)
	}
}
