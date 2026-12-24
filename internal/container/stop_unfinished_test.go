package container

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// A process that waits in the kernel outlives its SIGKILL, and nerdctl then
// waits without a limit. The stop ends two minutes after that signal and says
// so; a caller that leaves earlier keeps its own reason.
func TestStopEndsWhenTheContainerDoesNot(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("LIMA_HOME", t.TempDir())
	dir, id := t.TempDir(), strings.Repeat("d", 64)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	script := "#!/bin/sh\ncase \"$*\" in\n" +
		"  *'nerdctl inspect '*) printf '[{\"Id\":\"" + id + "\",\"Name\":\"probe\"}]\\n' ;;\n" +
		"  *) exec sleep 600 ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(dir, "limactl"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	stops := map[string]struct {
		stop func(context.Context, *Client) error
		wait time.Duration
	}{
		"by name":     {func(ctx context.Context, c *Client) error { return c.Stop(ctx, "probe") }, 150 * time.Second},
		"by ID":       {func(ctx context.Context, c *Client) error { return c.StopContainerID(ctx, id, false) }, 150 * time.Second},
		"immediately": {func(ctx context.Context, c *Client) error { return c.StopContainerID(ctx, id, true) }, 2 * time.Minute},
	}
	for name, tc := range stops {
		t.Run(name, func(t *testing.T) {
			var waits []time.Duration
			c := NewWithOutput("fixture", io.Discard, io.Discard)
			c.newTimeout = func(ctx context.Context, wait time.Duration) (context.Context, context.CancelFunc) {
				waits = append(waits, wait)
				return context.WithTimeout(ctx, 100*time.Millisecond)
			}
			err := tc.stop(t.Context(), c)
			var unfinished *StopUnfinished
			if !errors.As(err, &unfinished) || err.Error() != "the container has not ended two minutes after kill -9; stopping the space ends it" {
				t.Fatalf("stop = %v", err)
			}
			if !slices.Equal(waits, []time.Duration{tc.wait}) {
				t.Fatalf("waits = %v, want %v", waits, tc.wait)
			}

			c.newTimeout = nil
			ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
			defer cancel()
			if err := tc.stop(ctx, c); err == nil || errors.As(err, &unfinished) {
				t.Fatalf("the caller left, stop = %v", err)
			}
		})
	}
}
