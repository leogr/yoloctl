// Package callerhttp builds HTTP transports whose connection setup follows
// the caller: no fixed dial or TLS handshake limit of their own, and the
// request's context owns the dial and the connection while TLS or proxy
// negotiation runs, so the caller's deadline or Ctrl+C ends a hung setup.
package callerhttp

import (
	"context"
	"net"
	"net/http"
	"time"
)

// Transport serves one request (keep-alives off) under ctx, the request's
// context. dial opens each connection and receives ctx itself.
func Transport(ctx context.Context, dial func(context.Context, string, string) (net.Conn, error)) *http.Transport {
	transport := Shared(ctx, dial)
	transport.DisableKeepAlives = true
	return transport
}

// Shared serves the requests of one operation under ctx, the operation's
// context: an idle connection is reused by its next request to the same
// host, and every connection closes when ctx ends. dial opens each
// connection and receives ctx itself.
func Shared(ctx context.Context, dial func(context.Context, string, string) (net.Conn, error)) *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSHandshakeTimeout = 0
	transport.DialContext = func(_ context.Context, network, address string) (net.Conn, error) {
		// net/http normally detaches speculative setup from the request. The
		// connections of this transport belong to one caller, so its context
		// owns the dial and the connection during TLS or proxy negotiation.
		conn, err := dial(ctx, network, address)
		if err != nil {
			return nil, err
		}
		return &ownedConn{
			Conn: conn,
			stop: context.AfterFunc(ctx, func() { _ = conn.Close() }),
		}, nil
	}
	return transport
}

// Dial opens a TCP connection with no fixed limit of its own: the context
// passed to it decides how long it may take. Keep-alive probes are those of
// net/http's default dialer.
func Dial(ctx context.Context, network, address string) (net.Conn, error) {
	return (&net.Dialer{KeepAlive: 30 * time.Second}).DialContext(ctx, network, address)
}

// ownedConn is closed when its request's context ends.
type ownedConn struct {
	net.Conn
	stop func() bool
}

func (c *ownedConn) Close() error {
	c.stop()
	return c.Conn.Close()
}
