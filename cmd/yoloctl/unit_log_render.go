package main

import (
	"io"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/leogr/yoloctl/internal/logging"
)

// A guest service's log holds yoloctl's own file records (the holder's, for
// instance) and its children's raw output. Only a line framed as an owned
// record, an RFC3339 time then an optional level prefix and a yoloctl actor,
// is read as one; any other line is literal text at information level, at the
// last owned record's time, so no child text becomes a level or an outcome.
func newUnitLogRecord() func(string) slog.Record {
	var last time.Time
	return func(line string) slog.Record {
		if first, rest, ok := strings.Cut(line, " "); ok {
			if _, err := time.Parse(time.RFC3339Nano, first); err == nil && ownedRecordFrame(rest) {
				record := spaceLogRecord(line)
				last = record.Time
				return record
			}
		}
		stamp := last
		if stamp.IsZero() {
			stamp = time.Now()
		}
		return slog.NewRecord(stamp, slog.LevelInfo, line, 0)
	}
}

// ownedRecordFrame reports whether text, after a record's time, starts with
// the file Logger's optional level prefix and then a yoloctl actor.
func ownedRecordFrame(text string) bool {
	for _, prefix := range []string{"error: ", "warning: ", "notice: ", "debug: ", "uncertain: "} {
		if rest, ok := strings.CutPrefix(text, prefix); ok {
			text = rest
			break
		}
	}
	head, _, ok := strings.Cut(text, ": ")
	if !ok {
		return false
	}
	_, _, _, known := logging.ParseLabel(head)
	return known
}

// unitLogOutput records the first host write failure, including output the
// renderer flushes after exec has collected the guest exit.
type unitLogOutput struct {
	io.Writer
	mu       sync.Mutex
	writeErr error
}

func (w *unitLogOutput) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	if err != nil {
		w.mu.Lock()
		if w.writeErr == nil {
			w.writeErr = err
		}
		w.mu.Unlock()
	}
	return n, err
}

func (w *unitLogOutput) err() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.writeErr
}
