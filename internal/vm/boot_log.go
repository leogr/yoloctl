package vm

import (
	"log/slog"
	"path/filepath"
)

// LogFormat is per view. A console stream can carry a preceding timestamp
// into the next line, and its line endings can include a carriage return.
type LogFormat struct {
	Parse  func(string) slog.Record
	TrimCR bool
}

// BootLogFormat uses only the name already chosen for display. It opens
// nothing and makes no lifecycle decision. Unknown records use plain.
func BootLogFormat(path string, plain func(string) slog.Record) LogFormat {
	switch filepath.Base(path) {
	case "ha.stdout.log":
		return LogFormat{Parse: func(line string) slog.Record {
			return limaSpaceLogRecord(line, plain(line))
		}}
	case "vm.log":
		return LogFormat{Parse: newFirecrackerSpaceLogRecord(plain), TrimCR: true}
	default:
		return LogFormat{Parse: plain}
	}
}
