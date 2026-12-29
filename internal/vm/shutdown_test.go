package vm

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/leogr/yoloctl/internal/vmapi"
)

func TestShutdownAfterGracefulFailure(t *testing.T) {
	failed := errors.New("shutdown failed")
	paused := fmt.Errorf("guest: %w", vmapi.ErrHostStoragePaused)
	forced := errors.New("forced stop result")
	for _, tc := range []struct {
		name     string
		graceful error
		cancel   bool
		want     error
		events   []string
	}{
		{"storage pause", paused, false, paused, []string{"stop"}},
		{"caller canceled", failed, true, context.Canceled, []string{"stop"}},
		{"force under caller", failed, false, forced, []string{"stop", "warn", "force"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var events []string
			s := Shutdown{
				Graceful: func(context.Context) error {
					events = append(events, "stop")
					if tc.cancel {
						cancel()
					}
					return tc.graceful
				},
				Warn: func() { events = append(events, "warn") },
				Force: func(caller context.Context) error {
					events = append(events, "force")
					if caller != ctx {
						t.Error("forced stop changed the caller context")
					}
					return forced
				},
			}
			if err := s.Stop(ctx); err != tc.want || !slices.Equal(events, tc.events) {
				t.Fatalf("got %v, %v, want %v, %v", err, events, tc.want, tc.events)
			}
		})
	}
}
