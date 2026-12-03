package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/pkg/prettylog/stepview"
)

// infraStderr moves VM-side diagnostics above the interactive steps block.
// The stop-workloads helper also reports individual box errors on stderr,
// including during replacement of a VM still running an earlier build.
func infraStderr(errw io.Writer, action string) (w io.Writer, flush func()) {
	view := stepview.Current()
	stopWorkloads := action == "stop-workloads"
	if errw != io.Writer(os.Stderr) || view == nil && !stopWorkloads {
		return errw, func() {}
	}
	l := &infraLines{
		raw: view.Writer(errw), renderRecords: view != nil, stopWorkloads: stopWorkloads,
	}
	return l, l.flush
}

type infraLines struct {
	mu            sync.Mutex
	raw           io.Writer
	pending       []byte
	renderRecords bool
	stopWorkloads bool
	inStopErrors  bool
}

func (l *infraLines) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.pending = append(l.pending, p...)
	for {
		i := bytes.IndexByte(l.pending, '\n')
		if i < 0 {
			return len(p), nil
		}
		line := string(l.pending[:i+1])
		l.pending = l.pending[i+1:]
		l.emit(line)
	}
}

func (l *infraLines) flush() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.pending) > 0 {
		l.emit(string(l.pending))
		l.pending = nil
	}
}

func (l *infraLines) emit(line string) {
	message := strings.TrimRight(line, "\r\n")
	// The helper prints its final diagnostic last. Once it starts with a
	// box failure, the rest is part of that diagnostic, including tool text.
	if l.stopWorkloads && !l.inStopErrors && strings.HasPrefix(message, "Error: stop box ") {
		l.inStopErrors = true
		message = strings.TrimPrefix(message, "Error: ")
	}
	if l.inStopErrors {
		cliLog(slog.LevelError, logging.Host, "%s", message)
		return
	}
	if l.renderRecords {
		framed := message
		if first, rest, ok := strings.Cut(message, " "); ok {
			if _, err := time.Parse(time.RFC3339Nano, first); err == nil {
				framed = rest
			}
		}
		if ownedRecordFrame(framed) {
			record := spaceLogRecord(message)
			record.Time = time.Now()
			_ = logging.L().Handler().Handle(context.Background(), record)
			return
		}
		line = message + "\n"
	}
	_, _ = io.WriteString(l.raw, line)
}
