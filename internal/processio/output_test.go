package processio

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestCaptureStopsWaitingForInheritedOutput(t *testing.T) {
	for _, test := range []struct {
		name  string
		drain time.Duration
		want  error
	}{
		{"drain timeout", 15 * time.Millisecond, exec.ErrWaitDelay},
		{"caller deadline", 0, context.DeadlineExceeded},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			input, release, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = input.Close(); _ = release.Close() }()
			var out bytes.Buffer
			var capture io.Writer = &out
			script := `printf leader >&2; `
			if test.drain > 0 {
				// Echo each captured byte back on fd 3. Let the shell exit
				// only after all six bytes have reached out, even on split reads.
				capture = io.MultiWriter(&out, release)
				script += `dd bs=1 count=6 <&3 >/dev/null 2>&1 || exit 1; `
			}
			// The descendant holds stderr until the test closes release.
			cmd := exec.CommandContext(ctx, "sh", "-c", script+`cat <&3 >&2 &`)
			cmd.ExtraFiles = []*os.File{input}
			err = Capture(ctx, cmd, capture, false, test.drain)
			if !errors.Is(err, test.want) || out.String() != "leader" {
				t.Fatalf("output %q, error %v, want %v", out.String(), err, test.want)
			}
		})
	}
}
