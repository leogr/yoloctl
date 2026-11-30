package callerhttp

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// Transport opens a connection for each request; Shared reuses an idle
// connection for the next request to the same host.
func TestTransportAndSharedConnectionUse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	t.Cleanup(server.Close)
	for name, c := range map[string]struct {
		build func(context.Context, func(context.Context, string, string) (net.Conn, error)) *http.Transport
		want  int32
	}{"Transport": {Transport, 2}, "Shared": {Shared, 1}} {
		var dials atomic.Int32
		client := &http.Client{Transport: c.build(t.Context(), func(ctx context.Context, network, address string) (net.Conn, error) {
			dials.Add(1)
			return Dial(ctx, network, address)
		})}
		for range 2 {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL, nil)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := client.Do(req)
			if err != nil {
				t.Fatal(name, err)
			}
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
		}
		client.CloseIdleConnections()
		if n := dials.Load(); n != c.want {
			t.Fatalf("%s: two requests opened %d connections, want %d", name, n, c.want)
		}
	}
}
