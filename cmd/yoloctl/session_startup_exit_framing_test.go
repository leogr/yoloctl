package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/session"
)

func TestStartupExitReviewFraming(t *testing.T) {
	dial := errors.New("fixture: failed to dial")
	for _, tt := range []struct {
		name         string
		data         []byte
		record       bool
		remote, want error
	}{
		{"no record on empty view", nil, false, nil, session.ErrHandshake},
		{"marked empty view", nil, true, nil, nil},
		{"no controller connection", nil, false, dial, dial},
		{"one header byte", []byte{'h'}, true, nil, io.ErrUnexpectedEOF},
		{"header without promised byte", []byte{'h', 0, 1}, true, nil, io.ErrUnexpectedEOF},
		{"partial promised payload", []byte{'h', 0, 2, 6}, true, nil, io.ErrUnexpectedEOF},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cmd := newAgentboxAttachCmd()
			cmd.SetContext(t.Context())
			cmd.SetIn(strings.NewReader(""))
			cmd.SetOut(io.Discard)
			cmd.SetErr(io.Discard)
			target := controllerTarget{Operator: true, Call: func(ctx context.Context, req controller.Request, streams controller.ClientIO) error {
				if tt.record {
					rec := slog.NewRecord(time.Now(), slog.LevelInfo, "session ended", 0)
					rec.AddAttrs(slog.Int(StartupExitKey, 0))
					streams.Observe(rec)
				}
				if len(tt.data) > 0 {
					if _, err := streams.View.Write(tt.data); err != nil {
						return err
					}
				}
				return tt.remote
			}}
			err := callControllerBoxUse(cmd, target, controller.Request{Method: "box.attach", Space: "dev"})
			if !errors.Is(err, tt.want) {
				t.Fatalf("got %v, want %v", err, tt.want)
			}
		})
	}
}
