//go:build linux

package main

import (
	"log/slog"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// raiseControllerFileLimit lifts the controller's hard open-file limit to
// the kernel's fs.nr_open, keeping its soft limit. Removing a box reads its
// whole runtime history with about 30 open descriptors per start, and the
// Firecracker controller inherits a hard limit of 4096 (devOpUs limits run).
// The worker that runs a removal inherits the raised hard limit, and the Go
// runtime raises its own soft limit to it at start.
//
// Side effect (accepted, yolo-cla 2026-12-05): once a Go program calls
// syscall.Setrlimit for RLIMIT_NOFILE, exec no longer restores a child's
// original soft limit. Every program the controller and its workers start
// inherits the controller's soft limit and the raised hard limit (on
// Firecracker 4095 and fs.nr_open, where it was 1024 and 4096). Containers
// are started by the engine and are not affected. A failure only warns:
// removal then behaves as before the raise.
func raiseControllerFileLimit() {
	if err := raiseFileLimit(readNROpen, getFileLimit, setFileLimit); err != nil {
		slog.Warn("Controller open-file limit was not raised", "actor", "controller", "err", err)
	}
}

func raiseFileLimit(nrOpen func() (uint64, error), get func() (syscall.Rlimit, error), set func(syscall.Rlimit) error) error {
	ceiling, err := nrOpen()
	if err != nil {
		return err
	}
	current, err := get()
	if err != nil {
		return err
	}
	if current.Max >= ceiling {
		return nil
	}
	return set(syscall.Rlimit{Cur: current.Cur, Max: ceiling})
}

func readNROpen() (uint64, error) {
	raw, err := os.ReadFile("/proc/sys/fs/nr_open")
	if err != nil {
		return 0, err
	}
	return strconv.ParseUint(strings.TrimSpace(string(raw)), 10, 64)
}

func getFileLimit() (syscall.Rlimit, error) {
	var limit syscall.Rlimit
	err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &limit)
	return limit, err
}

func setFileLimit(limit syscall.Rlimit) error {
	return syscall.Setrlimit(syscall.RLIMIT_NOFILE, &limit)
}
