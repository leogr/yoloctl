package openshell

import (
	"context"
	"errors"
	"net"

	"golang.org/x/sys/unix"
)

const activationSocketName = "activation.sock"

func openActivationDirectory(runtimeRoot, generation string) (int, error) {
	if len(generation) != 49 || generation[0] != 'g' || !lowerHex(generation[1:], 24) {
		return -1, errors.New("invalid activation generation directory")
	}
	fd, err := unix.Open(runtimeRoot, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, err
	}
	for _, component := range []string{"", "generations", generation, "status"} {
		if component != "" {
			next, err := unix.Openat(fd, component, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
			_ = unix.Close(fd)
			if err != nil {
				return -1, err
			}
			fd = next
		}
		var stat unix.Stat_t
		if err := unix.Fstat(fd, &stat); err != nil || stat.Uid != 0 || stat.Gid != 0 || stat.Mode&0o7777 != 0o700 {
			_ = unix.Close(fd)
			return -1, errors.New("activation directory is not private to native root")
		}
	}
	return fd, nil
}

func acceptNativeActivation(ctx context.Context, listener *net.UnixListener) (*net.UnixConn, error) {
	stop := context.AfterFunc(ctx, func() { _ = listener.Close() })
	defer stop()
	return listener.AcceptUnix()
}

// Connection setup and the authenticated exchange each get their own
// allowance under the original caller. Both peers use the same boundary.
func beginActivationExchange(caller context.Context, connect func(context.Context) (*net.UnixConn, error)) (context.Context, *net.UnixConn, func(), error) {
	wait, cancelWait := context.WithTimeout(caller, runtimeFailSafe)
	conn, err := connect(wait)
	cancelWait()
	if err != nil {
		return nil, nil, nil, err
	}
	exchange, cancelExchange := context.WithTimeout(caller, runtimeFailSafe)
	deadline, _ := exchange.Deadline()
	if err := conn.SetDeadline(deadline); err != nil {
		cancelExchange()
		_ = conn.Close()
		return nil, nil, nil, err
	}
	stop := context.AfterFunc(exchange, func() { _ = conn.Close() })
	done := func() {
		stop()
		cancelExchange()
		_ = conn.Close()
	}
	return exchange, conn, done, nil
}
