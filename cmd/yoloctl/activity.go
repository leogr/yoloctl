package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/activityui"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/termgate"
	"github.com/leogr/yoloctl/internal/termio"
	"github.com/leogr/yoloctl/pkg/prettylog"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

// activityTargetFn selects the controller the view watches; tests replace it.
// The host watches the named running space; a box operator only its own.
var activityTargetFn = selectActivityTarget

func selectActivityTarget(ctx context.Context, args []string) (controllerTarget, error) {
	operator, err := loadOperatorClient()
	if err != nil {
		return controllerTarget{}, err
	}
	if operator != nil {
		space := operator.Space
		if len(args) > 0 {
			space = args[0]
		}
		return operatorTarget(operator, space)
	}
	space, err := resolveSpacePositional(args)
	if err != nil {
		return controllerTarget{}, err
	}
	return hostTarget(ctx, space)
}

// activityInteractive is replaced by tests.
var activityInteractive = func(cmd *cobra.Command) bool {
	return term.IsTerminal(int(os.Stdout.Fd())) && stdinIsTerminal(cmd.InOrStdin())
}

// activityRetryPause separates one try to reopen the stream from the next.
var activityRetryPause = 2 * time.Second

func newActivityCmd() *cobra.Command {
	var operation string
	cmd := &cobra.Command{
		Use:   "activity [SPACE]",
		Short: "Watch what the controller records: who ran what, on what, and how it ended",
		Long: `Opens a live view of the operations the space's controller records: what is
running now and what ran, who asked for it (the host or an operator box), what
it changed and how it ended. Rows say only what a record proves. The view reads
only: it never runs, repeats or approves anything, and it never boots a VM.

The controller sends the list when it changes. If the controller stops
answering, the view says so and keeps trying until you close it.

A box operator sees the activity of its own space only. On the host,
yoloctl space operation SPACE prints the same records as JSON for scripts.

  yoloctl activity
  yoloctl activity dev --operation ID`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if presented != nil {
				// A chip's audit view: the space it showed, on the disk it
				// showed, checked before the view needs its terminal.
				if len(args) != 1 || args[0] != presented.Space {
					return asUserError(fmt.Errorf("a chip opens the activity of space %s only; nothing was opened", presented.Space))
				}
				if err := checkPresentedSpaceDisk(args[0], "Nothing was opened"); err != nil {
					return err
				}
			}
			if !activityInteractive(cmd) {
				return asUserError(errors.New("activity needs an interactive terminal; on the host, yoloctl space operation SPACE prints the records as JSON"))
			}
			if operation != "" {
				if err := (controller.Request{ID: operation, Dash: -1}).Validate(); err != nil {
					return asUserError(errors.New("--operation needs an operation ID from the list"))
				}
			}
			target, err := activityTargetFn(cmd.Context(), args)
			if err != nil {
				return err
			}
			view, err := termio.InheritedView()
			if err != nil {
				return err
			}
			defer runtime.KeepAlive(view)
			_, color := prettylog.DecideColor(cmd.OutOrStdout(), prettylog.ColorAuto, os.Getenv, writerIsTerminal)
			model := activityui.New(activityui.Options{Space: target.Space, Operation: operation, Host: !target.Operator, Color: color})
			program := termgate.NewProgram(model, cmd.InOrStdin(), cmd.OutOrStdout())
			ctx, cancel := context.WithCancel(cmd.Context())
			defer cancel()
			streamed := make(chan struct{})
			go func() {
				defer close(streamed)
				streamActivity(ctx, target, program.Send)
			}()
			_, err = program.Run()
			cancel()
			<-streamed
			return err
		},
	}
	cmd.Flags().StringVar(&operation, "operation", "", "Select this operation and open its steps")
	return cmd
}

// streamActivity watches the controller's list until ctx ends. When the
// stream ends it says so, then opens it again, one try at a time. Each try
// selects again the controller of the space resolved at start, the one the
// view names, never the space now in use.
func streamActivity(ctx context.Context, target controllerTarget, send func(tea.Msg)) {
	space := []string{target.Space}
	for first := true; ; first = false {
		if !first {
			select {
			case <-ctx.Done():
				return
			case <-time.After(activityRetryPause):
			}
			next, err := activityTargetFn(ctx, space)
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				send(activityui.LostMsg{Err: err})
				continue
			}
			target = next
		}
		lines := &activityLines{send: send}
		err := target.Call(ctx, controller.Request{ID: rand.Text(), Method: "control.receipts.watch", Space: target.Space, Dash: -1},
			controller.ClientIO{Out: lines, Err: io.Discard})
		if ctx.Err() != nil {
			return
		}
		// The controller records no operation for a watch. Keep the
		// connection error without pointing at a nonexistent receipt.
		var lost *controller.OutcomeUnknown
		if errors.As(err, &lost) {
			err = lost.Cause
		}
		if err == nil {
			err = errors.New("the stream ended")
		}
		send(activityui.LostMsg{Err: err})
	}
}

// activityLines turns the watch's lines into frames for the view.
type activityLines struct {
	send    func(tea.Msg)
	pending []byte
}

func (w *activityLines) Write(p []byte) (int, error) {
	w.pending = append(w.pending, p...)
	for {
		i := bytes.IndexByte(w.pending, '\n')
		if i < 0 {
			return len(p), nil
		}
		line := w.pending[:i]
		var frame controller.ReceiptWatchFrame
		if err := json.Unmarshal(line, &frame); err != nil {
			return 0, errors.New("the controller sent an unreadable operation list")
		}
		w.pending = append([]byte(nil), w.pending[i+1:]...)
		w.send(activityui.FrameMsg{Frame: frame})
	}
}
