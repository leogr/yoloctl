package controller

import (
	"context"
	"io"
	"net"
	"testing"
	"time"
)

func TestPrivateTriggerRouteDoesNotSerializeRequests(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	parent, endpoint, err := TriggerRoutePair()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = parent.Close() }()
	child, err := OpenTriggerRoute(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = child.Close() }()
	served := make(chan error, 1)
	go func() {
		served <- parent.Serve(ctx, func(ctx context.Context, conn net.Conn) {
			defer func() { _ = conn.Close() }()
			stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
			defer stop()
			_, _ = io.Copy(conn, conn)
		})
	}()
	first, err := child.Dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = first.Close() }()
	second, err := child.Dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = second.Close() }()
	for i, conn := range []*net.UnixConn{first, second} {
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		if _, err := conn.Write([]byte{byte(i)}); err != nil {
			t.Fatal(err)
		}
		var got [1]byte
		if _, err := io.ReadFull(conn, got[:]); err != nil || got[0] != byte(i) {
			t.Fatalf("request %d reached wrong stream: %v, %v", i, got, err)
		}
	}
	cancel()
	<-served
	if _, err := child.Dial(ctx); err == nil {
		t.Fatal("canceled route opened a connection")
	}
}
