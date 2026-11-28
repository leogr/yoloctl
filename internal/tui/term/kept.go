package term

import (
	"fmt"
	"io"
	"strings"

	"github.com/leogr/yoloctl/internal/terminal"
)

// KeptOptions describes a closed view kept from a saved layout.
type KeptOptions struct {
	Rows, Cols      int
	ScrollbackLines int
	// Lines are shown first, one per row: what the view was and why it is
	// closed. Status is the end line, Hint what its button does.
	Lines        []string
	Status, Hint string
}

// Kept is a closed view kept from a saved layout: it shows its lines and an
// end banner, and runs nothing. It has no child: it is done from the start,
// takes no input, and Close only releases its screen.
func Kept(opts KeptOptions) (*Session, error) {
	if opts.Rows <= 0 || opts.Cols <= 0 {
		return nil, fmt.Errorf("term: a kept view needs a positive size")
	}
	emu := newEmulator(opts.Rows, opts.Cols, nil, opts.ScrollbackLines)
	if emu.err != nil {
		return nil, emu.err
	}
	if err := emu.ResizeGeometry(terminal.Geometry{Rows: opts.Rows, Cols: opts.Cols}); err != nil {
		_ = emu.Close()
		return nil, err
	}
	writer := newInputQueue(nopCloser{io.Discard}, nil)
	writer.Close() // a kept view takes no input
	s := &Session{
		emulator:   emu,
		writer:     writer,
		endHint:    opts.Hint,
		done:       make(chan struct{}),
		exited:     make(chan struct{}),
		writeBound: channelWriteFailSafe,
	}
	close(s.exited)
	close(s.done)
	var b strings.Builder
	for _, line := range opts.Lines {
		b.WriteString("\x1b[K" + line + "\r\n")
	}
	hint := ExitCloseHint
	if opts.Hint != "" {
		hint += " · " + opts.Hint
	}
	b.WriteString("\r\n\x1b[K\x1b[38;5;243m" + opts.Status + "\x1b[0m\r\n\x1b[K\x1b[38;5;243m" + hint + "\x1b[0m\r\n")
	_, _ = emu.Write([]byte(b.String()))
	return s, nil
}

// Kept reports a kept view: one that never had a child.
func (s *Session) Kept() bool { return s.cmd == nil }

type nopCloser struct{ io.Writer }

func (nopCloser) Close() error { return nil }
