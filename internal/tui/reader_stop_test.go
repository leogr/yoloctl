package tui

import (
	"context"
	"io"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"
)

// Once the program has ended nobody takes events any more. The reader must
// not wait for a receiver: quitting would last until Bubble Tea gives it up.
func TestReaderStopsWithoutAReceiver(t *testing.T) {
	in, out := io.Pipe()
	defer func() { _ = in.Close() }()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	events, done := make(chan uv.Event), make(chan struct{})
	reader := uv.NewTerminalReader(in, "xterm-256color")
	go func() { _ = reader.StreamEvents(ctx, events); close(done) }()

	if _, err := out.Write([]byte("abc")); err != nil {
		t.Fatal(err)
	}
	<-events // the reader now holds b and c
	cancel()
	_ = out.Close()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the reader still waits for somebody to take its events")
	}
}
