package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"time"

	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/pkg/prettylog"
)

const spaceLogLineLimit = 64 << 10

// spaceLogOutput formats a human log view, never a protocol or data stream.
// Debug log level preserves the original file bytes. Other levels bound
// partial lines and render through the same follow Logger as other log views.
// Plain file headers carry presentation hints only: parsing them grants no
// authority and does not participate in operation or disk-grow settlement.
type spaceLogOutput struct {
	target       io.Writer
	logger       *prettylog.Logger
	pending      []byte
	continuation *slog.Record
	trimCR       bool
	showBlank    bool
	parseRecord  func(string) slog.Record
}

func newSpaceLogOutput(w io.Writer, settings logging.Settings, logPath string) *spaceLogOutput {
	parse := spaceLogRecord
	switch filepath.Base(logPath) {
	case "ha.stdout.log":
		parse = limaSpaceLogRecord
	case "vm.log":
		out := newLogView(w, settings, newFirecrackerSpaceLogRecord())
		out.trimCR = true
		return out
	}
	return newLogView(w, settings, parse)
}

// newLogView is a human log view of a line stream on w, read by parse.
func newLogView(w io.Writer, settings logging.Settings, parse func(string) slog.Record) *spaceLogOutput {
	out := &spaceLogOutput{
		target:      w,
		showBlank:   settings.Verbosity.Allows(slog.NewRecord(time.Time{}, slog.LevelInfo, "", 0)),
		parseRecord: parse,
	}
	if settings.Verbosity != prettylog.Trace {
		out.logger = logging.NewFollowLogger(w, settings, nil)
	}
	return out
}

func (w *spaceLogOutput) Write(p []byte) (int, error) {
	if w.logger == nil {
		return w.target.Write(p)
	}
	used := 0
	for len(p) != 0 {
		end := bytes.IndexByte(p, '\n')
		take := len(p)
		if end >= 0 {
			take = end + 1
		}
		take = min(take, spaceLogLineLimit-len(w.pending))
		w.pending = append(w.pending, p[:take]...)
		used += take
		p = p[take:]
		endLine := w.pending[len(w.pending)-1] == '\n'
		if len(w.pending) == spaceLogLineLimit || endLine {
			line := bytes.TrimSuffix(w.pending, []byte{'\n'})
			err := w.emit(string(line), endLine)
			w.pending = w.pending[:0]
			if err != nil {
				return used, err
			}
		}
	}
	return used, nil
}

func (w *spaceLogOutput) Close() error {
	if w.logger == nil {
		return nil
	}
	var err error
	if len(w.pending) != 0 {
		err = w.emit(string(w.pending), true)
		w.pending = nil
	}
	w.continuation = nil
	return errors.Join(err, w.logger.Close())
}

// Only the start of a physical line can supply a timestamp or level.
// A full buffer splits the message but keeps its record until LF or EOF.
func (w *spaceLogOutput) emit(line string, endLine bool) error {
	if w.continuation != nil {
		record := *w.continuation
		if endLine {
			w.continuation = nil
		}
		if w.trimCR {
			line = strings.TrimRight(line, "\r")
		}
		if line == "" {
			return nil // Only the line ending followed the full buffer.
		}
		record.Message = line
		return w.logger.Handle(context.Background(), record)
	}
	if line == "" {
		if err := w.logger.Flush(); err != nil {
			return err
		}
		if !w.showBlank {
			return nil
		}
		_, err := io.WriteString(w.target, "\n")
		return err
	}
	record := w.parseRecord(line)
	if !endLine {
		header := record
		header.Message = ""
		w.continuation = &header
	}
	return w.logger.Handle(context.Background(), record)
}

func spaceLogRecord(line string) slog.Record {
	stamp := time.Now()
	if first, rest, ok := strings.Cut(line, " "); ok {
		if parsed, err := time.Parse(time.RFC3339Nano, first); err == nil {
			stamp, line = parsed, rest
		}
	}
	level := slog.LevelInfo
	var attrs []slog.Attr
	for _, prefix := range []struct {
		text  string
		level slog.Level
	}{
		{"error: ", slog.LevelError}, {"warning: ", slog.LevelWarn}, {"notice: ", prettylog.LevelNotice}, {"debug: ", slog.LevelDebug}, {"uncertain: ", slog.LevelWarn},
	} {
		if strings.HasPrefix(line, prefix.text) {
			line = strings.TrimPrefix(line, prefix.text)
			level = prefix.level
			if prefix.text == "uncertain: " {
				attrs = append(attrs, prettylog.Outcome(prettylog.OutcomeUnknown))
			}
			break
		}
	}
	if head, rest, ok := strings.Cut(line, ": "); ok {
		if actor, executor, toolInMessage, known := logging.ParseLabel(head); known {
			if toolInMessage {
				if tool, after, cut := logging.CutTool(rest); cut {
					executor, rest = tool, after
				}
			}
			attrs = append(attrs, prettylog.Actor(actor))
			if executor != "" {
				attrs = append(attrs, prettylog.Executor(executor))
			}
			line = rest
		}
	}
	record := slog.NewRecord(stamp, level, line, 0)
	record.AddAttrs(attrs...)
	return record
}
