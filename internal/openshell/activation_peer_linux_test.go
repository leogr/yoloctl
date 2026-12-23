package openshell

import (
	"context"
	"errors"
	"os"
	"strconv"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestActivationRevalidateKeepsTheReasonOfAFailedLook(t *testing.T) {
	pid := os.Getpid()
	proc, err := unix.Open("/proc/"+strconv.Itoa(pid), unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Skip("needs procfs", err)
	}
	pidfd, err := unix.PidfdOpen(pid, 0)
	if err != nil {
		_ = unix.Close(proc)
		t.Skip("needs pidfd", err)
	}
	target := ActivationTarget{ContainerID: "a", PID: pid, StartedAt: time.Unix(1, 0)}
	p := &activationPeer{proc: proc, pidfd: pidfd, target: target}
	defer p.close()
	raw, err := readProcAt(proc, "stat", 64<<10)
	if err != nil {
		t.Fatal(err)
	}
	if p.start, err = processStartIdentity(raw, pid); err != nil {
		t.Fatal(err)
	}
	reason := errors.New("the look at the container failed")
	p.inspect = func(context.Context) (ActivationTarget, error) { return ActivationTarget{}, reason }
	if err := p.revalidate(t.Context()); !errors.Is(err, reason) {
		t.Fatalf("the reason is lost: %v", err)
	}
	other := target
	other.PID++
	p.inspect = func(context.Context) (ActivationTarget, error) { return other, nil }
	if err := p.revalidate(t.Context()); err == nil || err.Error() != "activation container was stopped or replaced" {
		t.Fatalf("another process: %v", err)
	}
}
