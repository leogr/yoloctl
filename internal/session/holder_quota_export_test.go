package session

import (
	"net"
	"testing"

	"github.com/leogr/yoloctl/internal/terminal"
)

// QuotaHolderFixture connects box use and terminal peers to the real holder
// without a sandbox or VM. Input is what the holder queued for the agent.
func QuotaHolderFixture(t *testing.T, rows, cols int) (
	attach func() (net.Conn, func([]byte) error), attachPeer func() func([]byte) error,
	output func([]byte), input <-chan string, marker string,
) {
	t.Helper()
	h, listener := fanoutHolder(t)
	marker = "fixture-holder-marker"
	h.identity.Store(&marker)
	if err := h.resizeView(terminal.Geometry{Rows: rows, Cols: cols}); err != nil {
		t.Fatal(err)
	}
	received := make(quotaHolderInput, 8)
	h.stdin = received
	attach = func() (net.Conn, func([]byte) error) {
		server, observer := net.Pipe()
		t.Cleanup(func() { _ = observer.Close(); _ = server.Close() })
		listener.connections <- server
		return observer, func(p []byte) error { return writeFrame(observer, frameData, p) }
	}
	attachPeer = func() func([]byte) error {
		peer := attachScreen(t, listener)
		return func(p []byte) error {
			_, err := peer.input.Write(p)
			return err
		}
	}
	return attach, attachPeer, h.broadcast, received, marker
}

type quotaHolderInput chan string

func (c quotaHolderInput) Write(p []byte) (int, error) {
	c <- string(p)
	return len(p), nil
}

func (quotaHolderInput) Close() error { return nil }

// QuotaFrameData is the frame type that carries terminal input.
const QuotaFrameData = frameData
