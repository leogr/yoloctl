package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/activityui"
	"github.com/leogr/yoloctl/internal/controller"
)

// A watch has no operation record. Exercise the real transport closing
// after one frame, without a final exit, as on a controller restart.
func TestActivityLostWatchNamesNoOperationRecord(t *testing.T) {
	savedTarget, savedPause := activityTargetFn, activityRetryPause
	t.Cleanup(func() { activityTargetFn, activityRetryPause = savedTarget, savedPause })
	activityRetryPause = time.Hour // the test ends at the first loss
	activityTargetFn = func(context.Context, []string) (controllerTarget, error) {
		return controllerTarget{}, errors.New("not reached")
	}
	hello := controller.Hello{Protocol: controller.ProtocolVersion, Bundle: "bundle-1", Space: "dev", Generation: "generation-1"}
	target := controllerTarget{Space: "dev", Call: func(ctx context.Context, req controller.Request, streams controller.ClientIO) error {
		client, server := net.Pipe()
		go func() {
			defer func() { _ = server.Close() }()
			wire := controller.NewWire(server, server)
			if _, err := wire.Read(); err != nil { // the client's hello
				return
			}
			if wire.Write(controller.Frame{Type: "hello", Hello: &hello}) != nil {
				return
			}
			if _, err := wire.Read(); err != nil { // the watch request
				return
			}
			raw, _ := json.Marshal(controller.ReceiptWatchFrame{HistoryComplete: true})
			_ = wire.Write(controller.Frame{Type: "stdout", Data: append(raw, '\n')})
			// The controller stops here: the connection closes with no exit frame.
		}()
		return controller.Call(ctx, client, hello, req, streams)
	}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	msgs := make(chan tea.Msg, 16)
	done := make(chan struct{})
	go func() { defer close(done); streamActivity(ctx, target, func(m tea.Msg) { msgs <- m }) }()
	var lost string
	frames := 0
	for lost == "" {
		select {
		case m := <-msgs:
			switch m := m.(type) {
			case activityui.FrameMsg:
				frames++
			case activityui.LostMsg:
				if m.Err == nil {
					t.Fatal("the loss carried no reason")
				}
				lost = m.Err.Error()
			}
		case <-time.After(10 * time.Second):
			t.Fatal("the stream never reported its loss")
		}
	}
	cancel()
	<-done
	if frames != 1 {
		t.Fatalf("got %d frames before the loss, want 1", frames)
	}
	if lost != "EOF" {
		t.Errorf("lost watch: got %q, want the connection error alone", lost)
	}
}
