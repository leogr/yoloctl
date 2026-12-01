package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/activityui"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/spf13/cobra"
)

func TestActivityNeedsATerminal(t *testing.T) {
	saved := activityInteractive
	t.Cleanup(func() { activityInteractive = saved })
	activityInteractive = func(*cobra.Command) bool { return false }
	_, _, err := execCmd(t, newClientRootCmd(), "", "activity", "dev")
	if err == nil || !IsUserError(err) || !strings.Contains(err.Error(), "interactive terminal") || !strings.Contains(err.Error(), "space operation SPACE") {
		t.Fatalf("got %v", err)
	}
}

func TestActivityRefusesAMalformedOperation(t *testing.T) {
	saved := activityInteractive
	t.Cleanup(func() { activityInteractive = saved })
	activityInteractive = func(*cobra.Command) bool { return true }
	_, _, err := execCmd(t, newClientRootCmd(), "", "activity", "dev", "--operation", "../x")
	if err == nil || !IsUserError(err) || !strings.Contains(err.Error(), "--operation") {
		t.Fatalf("got %v", err)
	}
}

func TestActivityOperatorWatchesOnlyItsSpace(t *testing.T) {
	saved := loadOperatorClient
	t.Cleanup(func() { loadOperatorClient = saved })
	loadOperatorClient = func() (*controller.OperatorClient, error) {
		return &controller.OperatorClient{Space: "dev", Generation: "generation-1"}, nil
	}
	if _, err := selectActivityTarget(t.Context(), []string{"other"}); err == nil || !strings.Contains(err.Error(), "limited to its current space") {
		t.Fatalf("an operator reached another space: %v", err)
	}
	for _, args := range [][]string{nil, {"dev"}} {
		target, err := selectActivityTarget(t.Context(), args)
		if err != nil || !target.Operator || target.Space != "dev" {
			t.Fatalf("%v: %+v %v", args, target, err)
		}
	}
}

// The stream sends only the watch request, reopens it after a loss and
// reads the space's current controller for each try.
func TestActivityStreamsOnlyTheWatchAndReopensIt(t *testing.T) {
	savedTarget, savedPause := activityTargetFn, activityRetryPause
	t.Cleanup(func() { activityTargetFn, activityRetryPause = savedTarget, savedPause })
	activityRetryPause = time.Millisecond
	frame := func(id string) []byte {
		raw, _ := json.Marshal(controller.ReceiptWatchFrame{Operations: []controller.WatchedOperation{{Receipt: controller.Receipt{ID: id}}}, HistoryComplete: true})
		return append(raw, '\n')
	}
	var mu sync.Mutex
	var requests []controller.Request
	var generations []string
	target := func(generation string, call func(context.Context, controller.ClientIO) error) controllerTarget {
		return controllerTarget{Space: "dev", Call: func(ctx context.Context, req controller.Request, streams controller.ClientIO) error {
			mu.Lock()
			requests = append(requests, req)
			generations = append(generations, generation)
			mu.Unlock()
			return call(ctx, streams)
		}}
	}
	first := target("generation-1", func(_ context.Context, streams controller.ClientIO) error {
		raw := append(frame("op-1"), frame("op-2")...)
		// One line can arrive in two writes.
		if _, err := streams.Out.Write(raw[:7]); err != nil {
			return err
		}
		if _, err := streams.Out.Write(raw[7:]); err != nil {
			return err
		}
		return errors.New("connection reset")
	})
	tries := 0
	activityTargetFn = func(context.Context, []string) (controllerTarget, error) {
		tries++
		if tries == 1 {
			return controllerTarget{}, errors.New("space dev is not running")
		}
		return target("generation-2", func(ctx context.Context, streams controller.ClientIO) error {
			if _, err := streams.Out.Write(frame("op-3")); err != nil {
				return err
			}
			<-ctx.Done()
			return ctx.Err()
		}), nil
	}
	ctx, cancel := context.WithCancel(t.Context())
	msgs := make(chan tea.Msg, 16)
	done := make(chan struct{})
	go func() { defer close(done); streamActivity(ctx, []string{"dev"}, first, func(m tea.Msg) { msgs <- m }) }()
	var got []string
	for len(got) < 5 {
		select {
		case m := <-msgs:
			switch m := m.(type) {
			case activityui.FrameMsg:
				got = append(got, "frame "+m.Frame.Operations[0].ID)
			case activityui.LostMsg:
				got = append(got, "lost "+m.Err.Error())
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("stream stalled after %v", got)
		}
	}
	cancel()
	<-done
	want := []string{"frame op-1", "frame op-2", "lost connection reset", "lost space dev is not running", "frame op-3"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %q", got)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(requests) != 2 || strings.Join(generations, ",") != "generation-1,generation-2" {
		t.Fatalf("requests %+v %v", requests, generations)
	}
	for _, req := range requests {
		if req.Method != "control.receipts.watch" || req.Space != "dev" || len(req.Args) != 0 || len(req.Flags) != 0 || req.ID == "" {
			t.Fatalf("the view sent %+v", req)
		}
	}
	if requests[0].ID == requests[1].ID {
		t.Fatal("a reopened stream reused its request ID")
	}
}

// The six box commands whose box the receipt records send that box as the
// first argument of their real request; box create does not record one.
func TestBoxCommandsRequestTheirTargetBox(t *testing.T) {
	saved := controllerTargetForCommand
	t.Cleanup(func() { controllerTargetForCommand = saved })
	var sent []controller.Request
	controllerTargetForCommand = func(context.Context, *cobra.Command) (controllerTarget, error) {
		return controllerTarget{Space: "dev", DiskID: testDisk, Call: func(_ context.Context, req controller.Request, _ controller.ClientIO) error {
			sent = append(sent, req)
			return nil
		}}, nil
	}
	for _, c := range []struct {
		argv   []string
		method string
		want   string
	}{
		{[]string{"box", "start", "web"}, "box.start", "web"},
		{[]string{"box", "stop", "web"}, "box.stop", "web"},
		{[]string{"box", "restart", "web"}, "box.restart", "web"},
		{[]string{"box", "recreate", "web"}, "box.recreate", "web"},
		{[]string{"box", "destroy", "web", "--force"}, "box.destroy", "web"},
		{[]string{"box", "exec", "web", "--", "cat", "/etc/hostname"}, "box.exec", "web"},
		{[]string{"box", "create", "web", "--agent", "none", "--account", "none", "--manifest-only"}, "box.create", ""},
	} {
		sent = nil
		_, _, _ = execCmd(t, newClientRootCmd(), "", c.argv...)
		var found bool
		for _, req := range sent {
			if req.Method == c.method {
				found = true
				if got := controller.RequestTarget(req); got != c.want {
					t.Errorf("%v: target %q, want %q (args %q)", c.argv, got, c.want, req.Args)
				}
			}
		}
		if !found {
			t.Errorf("%v sent no %s request: %+v", c.argv, c.method, sent)
		}
	}
}
