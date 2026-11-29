package term

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"testing"

	"github.com/leogr/yoloctl/internal/session"
	"github.com/leogr/yoloctl/internal/terminal"
)

// The reused mode readings give the same focus reports and mouse modes as
// reading the core every time: the test applies the focus rule to the
// core's own reading (e.vt) after random output, resizes, resets and
// focus changes.
func TestModeReadsFollowTheCore(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	outputs := []string{
		"\x1b[?1004h", "\x1b[?1004l", "\x1b[?1000h", "\x1b[?1002h", "\x1b[?1003h", "\x1b[?1000l",
		"\x1b[?1006h", "\x1b[?1006l", "\x1b[?1016h", "\x1bc", "plain\r\n", "\x1b[?1004", "h", "\x1b[?10", "04h",
	}
	for run := 0; run < 200; run++ {
		// Each sequence's emulator closes when the sequence ends, so the 200
		// terminals are never alive at once.
		t.Run(fmt.Sprintf("sequence %d", run), func(t *testing.T) {
			var input bytes.Buffer
			e := newTestEmulator(t, 4, 20, &input, 10)
			var known, focused, enabled bool
			var want bytes.Buffer
			for step := 0; step < 200; step++ {
				switch k := r.IntN(10); {
				case k < 4:
					feed(t, e, outputs[r.IntN(len(outputs))])
				case k == 4:
					e.Resize(2+r.IntN(5), 10+r.IntN(20))
				case k == 5:
					e.reset(r.IntN(2) == 0)
					known, enabled = false, false
				default:
					f := r.IntN(2) == 0
					e.mu.Lock()
					on := e.vt.Mode(1004)
					e.mu.Unlock()
					changed := !known || focused != f || (on && !enabled)
					known, focused, enabled = true, f, on
					if on && changed {
						if f {
							want.WriteString("\x1b[I")
						} else {
							want.WriteString("\x1b[O")
						}
					}
					if err := e.UpdateFocus(f); err != nil {
						t.Fatal(err)
					}
				}
				e.mu.Lock()
				direct := e.vt.MouseMode()
				e.mu.Unlock()
				if got := e.MouseMode(); got != direct {
					t.Fatalf("run %d step %d: mouse mode %+v, core %+v", run, step, got, direct)
				}
				if input.String() != want.String() {
					t.Fatalf("run %d step %d: focus reports %q, want %q", run, step, input.String(), want.String())
				}
			}
		})
	}
}

// The reused mode readings follow a managed view's snapshot replacement and
// its live continuation, and give nothing after a failure or close, as the
// direct core reads do.
func TestModeReadsFollowSnapshotContinuationFailureAndClose(t *testing.T) {
	var input bytes.Buffer
	e := newEmulator(4, 20, &input, 100)
	defer func() { _ = e.Close() }()
	direct := func() terminal.MouseMode {
		e.mu.Lock()
		defer e.mu.Unlock()
		return e.vt.MouseMode()
	}
	_, _ = e.Write([]byte("\x1b[?1004h\x1b[?1000h"))
	_ = e.UpdateFocus(true)
	if input.String() != "\x1b[I" || e.MouseMode() != direct() || e.MouseMode().Tracking == 0 {
		t.Fatalf("before the snapshot: %q %+v", input.String(), e.MouseMode())
	}
	source, err := terminal.New(4, 20, 100, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = source.Close() }()
	_, _ = source.Write([]byte("\x1b[?1002h\x1b[?1006h"))
	snapshot, err := source.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if err := e.applyView(context.Background(), session.ViewEvent{Snapshot: snapshot}); err != nil {
		t.Fatal(err)
	}
	// The replica has drag tracking and SGR, and no focus reporting.
	if got := e.MouseMode(); got != direct() || got.Tracking != 3 {
		t.Fatalf("after the snapshot: mouse %+v, core %+v", got, direct())
	}
	_ = e.UpdateFocus(true)
	if input.String() != "\x1b[I" {
		t.Fatalf("focus reported without mode 1004 in the snapshot: %q", input.String())
	}
	continuation := []byte("\x1b[?1004h\x1b[?1003h")
	if err := e.applyView(context.Background(), session.ViewEvent{Data: continuation}); err != nil {
		t.Fatal(err)
	}
	if got := e.MouseMode(); got != direct() || got.Tracking != 4 {
		t.Fatalf("after the continuation: mouse %+v, core %+v", got, direct())
	}
	_ = e.UpdateFocus(true)
	if input.String() != "\x1b[I\x1b[I" {
		t.Fatalf("enabling 1004 in the continuation: %q", input.String())
	}
	e.mu.Lock()
	e.err = errors.New("core failed")
	e.mu.Unlock()
	if e.MouseMode() != (terminal.MouseMode{}) || e.UpdateFocus(false) != nil || input.String() != "\x1b[I\x1b[I" {
		t.Fatal("a failed core still reports modes")
	}
	e.mu.Lock()
	e.err = nil
	e.mu.Unlock()
	_ = e.Close()
	if e.MouseMode() != (terminal.MouseMode{}) || e.UpdateFocus(false) != nil || input.String() != "\x1b[I\x1b[I" {
		t.Fatal("a closed emulator still reports modes")
	}
}
