package agentbox

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"os"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leogr/yoloctl/internal/openshell"
	"golang.org/x/crypto/ssh"
)

// The native wait for the box's SSH endpoint is ended by its caller or by the
// fail-safe, which is at least a minute: box attach's owned setup can outlive
// its client, and there the fail-safe is the only bound.
func TestNativeCreatedSSHWaitUsesFailSafe(t *testing.T) {
	key, err := ssh.NewPublicKey(ed25519.NewKeyFromSeed(bytes.Repeat([]byte{1}, 32)).Public())
	if err != nil {
		t.Fatal(err)
	}
	directory, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = directory.Close() }()
	checked := errors.New("bound checked")
	err = waitNativeCreatedSSH(t.Context(), directory, string(ssh.MarshalAuthorizedKey(key)), openshell.ActivationTarget{}, func(ctx context.Context) error {
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) < time.Minute || time.Until(deadline) > SandboxReadyFailSafe {
			t.Fatal("native readiness wait is not bounded by its fail-safe")
		}
		return checked
	})
	if !errors.Is(err, checked) {
		t.Fatal(err)
	}
	caller, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	want, _ := caller.Deadline()
	err = waitNativeCreatedSSH(caller, directory, string(ssh.MarshalAuthorizedKey(key)), openshell.ActivationTarget{}, func(ctx context.Context) error {
		if deadline, ok := ctx.Deadline(); !ok || !deadline.Equal(want) {
			t.Fatal("native readiness wait replaced an earlier caller deadline")
		}
		return checked
	})
	if !errors.Is(err, checked) {
		t.Fatal(err)
	}
}

// The wait asks again while the known run lacks its process number. When its
// time ends first, the error says so beside the deadline.
func TestNativeCreatedSSHWaitAsksAgainForAMissingNumber(t *testing.T) {
	key, err := ssh.NewPublicKey(ed25519.NewKeyFromSeed(bytes.Repeat([]byte{1}, 32)).Public())
	if err != nil {
		t.Fatal(err)
	}
	directory, err := os.Open(t.TempDir()) // Without a socket, as early in a start.
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = directory.Close() }()
	started := time.Date(2026, 12, 24, 23, 3, 3, 0, time.UTC)
	known := openshell.ActivationTarget{ContainerID: "started", PID: 42, StartedAt: started}
	late := fmt.Errorf("%w; container state: running", runWithoutNumber{started})
	ended := errors.New("ended")
	untilDeadline := func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	}
	for name, c := range map[string]struct {
		reads []func(context.Context) error // The last one repeats.
		want  string
		count int // 0 stands for as many as fit into the limit.
	}{
		"then another error": {[]func(context.Context) error{
			func(context.Context) error { return late },
			func(context.Context) error { return late },
			func(context.Context) error { return ended },
		}, "ended", 3},
		"another run": {[]func(context.Context) error{
			func(context.Context) error { return runWithoutNumber{started.Add(time.Second)} },
		}, errRunInstance.Error(), 1},
		"until the limit": {[]func(context.Context) error{
			func(context.Context) error { return late },
		}, late.Error() + "; context deadline exceeded", 0},
		"until the limit ends a read": {[]func(context.Context) error{
			func(context.Context) error { return late },
			untilDeadline,
		}, late.Error() + "; context deadline exceeded", 2},
		"then complete, without a socket": {[]func(context.Context) error{
			func(context.Context) error { return late },
			func(context.Context) error { return nil },
			untilDeadline,
		}, "context deadline exceeded", 3},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				count, began := 0, time.Now()
				err := waitNativeCreatedSSH(t.Context(), directory, string(ssh.MarshalAuthorizedKey(key)), known, func(ctx context.Context) error {
					count++
					return c.reads[min(count, len(c.reads))-1](ctx)
				})
				if err == nil || err.Error() != c.want || c.count != 0 && count != c.count {
					t.Fatalf("after %d reads: %v; want %q after %d", count, err, c.want, c.count)
				}
				if atLimit := time.Since(began) == SandboxReadyFailSafe; atLimit != errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("ended after %s with %v", time.Since(began), err)
				}
			})
		})
	}
}
