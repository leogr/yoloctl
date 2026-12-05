//go:build linux

package main

import (
	"errors"
	"syscall"
	"testing"
)

func TestControllerRaisesOnlyItsHardFileLimit(t *testing.T) {
	nrOpen := func() (uint64, error) { return 1 << 20, nil }
	var set []syscall.Rlimit
	record := func(l syscall.Rlimit) error { set = append(set, l); return nil }
	if err := raiseFileLimit(nrOpen, func() (syscall.Rlimit, error) { return syscall.Rlimit{Cur: 4095, Max: 4096}, nil }, record); err != nil {
		t.Fatal(err)
	}
	if len(set) != 1 || set[0] != (syscall.Rlimit{Cur: 4095, Max: 1 << 20}) {
		t.Fatal("the hard limit was not raised to fs.nr_open with the soft limit kept", set)
	}
	set = nil
	if err := raiseFileLimit(nrOpen, func() (syscall.Rlimit, error) { return syscall.Rlimit{Cur: 1024, Max: 1 << 21}, nil }, record); err != nil || len(set) != 0 {
		t.Fatal("a hard limit already at or above fs.nr_open was changed", set, err)
	}
	refused := errors.New("operation not permitted")
	if err := raiseFileLimit(nrOpen, func() (syscall.Rlimit, error) { return syscall.Rlimit{Cur: 4095, Max: 4096}, nil }, func(syscall.Rlimit) error { return refused }); !errors.Is(err, refused) {
		t.Fatal("a refused raise was not reported to the warning", err)
	}
}
