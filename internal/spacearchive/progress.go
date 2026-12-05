package spacearchive

import (
	"io"
	"os"
)

// ArchivePhase identifies the pass over the staged archive payload.
type ArchivePhase uint8

const (
	Checking ArchivePhase = iota
	Writing
)

// Progress reports uncompressed payload bytes processed in a phase. A zero
// total means the size is unavailable.
type Progress func(phase ArchivePhase, processed, total int64)

func (p Progress) begin(phase ArchivePhase, total int64) func(int64) {
	if p == nil {
		return nil
	}
	p(phase, 0, total)
	var processed int64
	return func(n int64) {
		processed += n
		p(phase, processed, total)
	}
}

func stagedPayloadSize(state, host *os.File) int64 {
	info, err := state.Stat()
	if err != nil {
		return 0
	}
	size := info.Size()
	if host != nil {
		info, err := host.Stat()
		if err != nil {
			return 0
		}
		size += info.Size()
	}
	return size
}

// CountWrites reports the bytes accepted by each write, including a partial
// write that returns an error alongside its count.
func CountWrites(w io.Writer, count func(int64)) io.Writer {
	if count == nil {
		return w
	}
	return countedWriter{w, count}
}

type countedWriter struct {
	writer io.Writer
	count  func(int64)
}

func (w countedWriter) Write(p []byte) (int, error) {
	n, err := w.writer.Write(p)
	if n > 0 {
		w.count(int64(n))
	}
	return n, err
}
