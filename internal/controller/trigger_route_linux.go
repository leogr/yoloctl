package controller

import (
	"context"
	"errors"
	"net"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

// TriggerRoute opens ordinary controller streams over a private inherited
// socketpair. Each exchange passes a fresh connected descriptor and carries
// no identity or operation data.
type TriggerRoute struct {
	conn *net.UnixConn
	dial chan struct{}
}

func TriggerRoutePair() (*TriggerRoute, *os.File, error) {
	endpoint, child, err := triggerSocketPair(unix.SOCK_SEQPACKET)
	if err != nil {
		return nil, nil, err
	}
	conn, err := triggerUnixConn(endpoint)
	if err != nil {
		_ = child.Close()
		return nil, nil, err
	}
	return &TriggerRoute{conn: conn}, child, nil
}

func OpenTriggerRoute(endpoint *os.File) (*TriggerRoute, error) {
	conn, err := triggerUnixConn(endpoint)
	if err != nil {
		return nil, err
	}
	if conn.LocalAddr().Network() != "unixpacket" {
		_ = conn.Close()
		return nil, errors.New("trigger route must be a connected packet socket")
	}
	turn := make(chan struct{}, 1)
	turn <- struct{}{}
	return &TriggerRoute{conn: conn, dial: turn}, nil
}

func (r *TriggerRoute) Close() error { return r.conn.Close() }

func (r *TriggerRoute) Serve(ctx context.Context, handle func(context.Context, net.Conn)) error {
	stop := context.AfterFunc(ctx, func() { _ = r.Close() })
	defer stop()
	defer func() { _ = r.Close() }()
	for {
		var message [2]byte
		n, err := r.conn.Read(message[:])
		if err != nil {
			return err
		}
		if n != 1 || message[0] != 1 {
			return errors.New("invalid trigger dial request")
		}
		server, peer, err := triggerSocketPair(unix.SOCK_STREAM)
		if err != nil {
			return err
		}
		conn, err := triggerUnixConn(server)
		if err != nil {
			_ = peer.Close()
			return err
		}
		_, _, err = r.conn.WriteMsgUnix([]byte{1}, unix.UnixRights(int(peer.Fd())), nil)
		_ = peer.Close()
		if err != nil {
			_ = conn.Close()
			return err
		}
		go handle(ctx, conn)
	}
}

// Dial serializes only the descriptor exchange. After the peer is passed,
// other operations can open their own streams while this request is running.
func (r *TriggerRoute) Dial(ctx context.Context) (*net.UnixConn, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-r.dial:
	}
	defer func() { r.dial <- struct{}{} }()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Canceling an in-flight exchange invalidates the transport because its
	// reply could otherwise be consumed by the next dial.
	stop := context.AfterFunc(ctx, func() { _ = r.Close() })
	defer stop()
	if deadline, ok := ctx.Deadline(); ok {
		_ = r.conn.SetDeadline(deadline)
	}
	defer func() { _ = r.conn.SetDeadline(time.Time{}) }()
	if _, err := r.conn.Write([]byte{1}); err != nil {
		return nil, err
	}
	var data [2]byte
	control := make([]byte, unix.CmsgSpace(4))
	n, nch, flags, _, err := r.conn.ReadMsgUnix(data[:], control)
	if err != nil {
		return nil, err
	}
	messages, err := unix.ParseSocketControlMessage(control[:nch])
	if err != nil {
		return nil, err
	}
	var fds []int
	for _, message := range messages {
		rights, err := unix.ParseUnixRights(&message)
		if err != nil {
			continue
		}
		fds = append(fds, rights...)
	}
	if n != 1 || data[0] != 1 || flags&(unix.MSG_CTRUNC|unix.MSG_TRUNC) != 0 || len(fds) != 1 {
		for _, fd := range fds {
			_ = unix.Close(fd)
		}
		return nil, errors.New("invalid controller stream descriptor")
	}
	return triggerUnixConn(os.NewFile(uintptr(fds[0]), "trigger stream"))
}

func triggerSocketPair(kind int) (*os.File, *os.File, error) {
	fds, err := unix.Socketpair(unix.AF_UNIX, kind|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, nil, err
	}
	return os.NewFile(uintptr(fds[0]), "trigger server"), os.NewFile(uintptr(fds[1]), "trigger client"), nil
}

func triggerUnixConn(file *os.File) (*net.UnixConn, error) {
	if file == nil {
		return nil, errors.New("missing trigger route descriptor")
	}
	defer func() { _ = file.Close() }()
	conn, err := net.FileConn(file)
	if err != nil {
		return nil, err
	}
	if socket, ok := conn.(*net.UnixConn); ok {
		if socket.RemoteAddr() != nil {
			return socket, nil
		}
	}
	_ = conn.Close()
	return nil, errors.New("trigger route requires a connected Unix socket")
}
