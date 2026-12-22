package followview

import (
	"bytes"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// The last full window overlaps the previous one. Its top should be the
// source line crossing the previous end, even after cleaning line endings.
func TestFollowPagesIntoOverlappingWindowInFileBytes(t *testing.T) {
	for _, eol := range []string{"\n", "\r\n"} {
		line := "1234567" + eol
		text := strings.Repeat(line, (5*WindowBytes/2)/len(line)+1)
		m, _ := fileModel(t, text, Text)
		applyWork(t, m, key(m, tea.KeyHome, 0))
		var end int64
		for range 2 {
			m.top = m.maxTop()
			end = m.snapshot.End
			applyWork(t, m, m.scroll(1))
		}
		if m.snapshot.Start >= end || m.snapshot.End != m.snapshot.Size {
			t.Fatalf("no overlap at %d with [%d, %d)", end, m.snapshot.Start, m.snapshot.End)
		}
		want := bytes.Count(m.raw[:end-m.snapshot.Start], []byte("\n"))
		if got := m.view.sourceLine(m.view.rows[m.top].Line); got != want {
			t.Errorf("line ending %q: at line %d, want %d", eol, got, want)
		}
	}
}

// A standalone CR ends one line. The bell disappears only from display text.
func TestFollowCapturesAnchorBeforeCleaning(t *testing.T) {
	const prefix = "A\r\nB\rC\a\r\n"
	m, _ := fileModel(t, prefix+strings.Repeat("x\n", 20), Text)
	m.pause()
	m.top = 3
	m.captureAnchor()
	if m.anchor != int64(len(prefix)) {
		t.Fatalf("anchor %d, want %d", m.anchor, len(prefix))
	}
	m.top = 0
	m.placeAnchor()
	if m.top != 3 {
		t.Fatalf("restored row %d, want 3", m.top)
	}
}
