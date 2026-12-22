package followview

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestFollowPausedReaderKeepsItsPlacePastWholeFileLimit(t *testing.T) {
	const line = "0123456789 abcdefghijklmnopqrstuvwxyz\r\n"
	text := strings.Repeat(line, (WholeBytes-(100<<10))/len(line))
	m, path := fileModel(t, text, Text)
	applyWork(t, m, key(m, tea.KeyEnd, 0)) // this case reads the end
	for range 3 {
		drive(t, m, key(m, tea.KeyUp, 0))
	}
	anchor := m.anchor
	if m.following || m.snapshot.Large || anchor < WindowBytes {
		t.Fatalf("expected a paused whole file near its end, anchor %d", anchor)
	}
	text += strings.Repeat(line, (200<<10)/len(line))
	writeFixture(t, path, []byte(text))
	applyWork(t, m, m.work(true, false))
	if !m.snapshot.Large || anchor < m.snapshot.Start || anchor >= m.snapshot.End {
		t.Fatalf("reading at %d, window [%d, %d)", anchor, m.snapshot.Start, m.snapshot.End)
	}
	m.captureAnchor()
	if m.anchor != anchor {
		t.Fatalf("top row moved from byte %d to %d", anchor, m.anchor)
	}
	start := m.snapshot.Start
	writeFixture(t, path, []byte(text+line))
	applyWork(t, m, m.work(true, false))
	m.captureAnchor()
	if m.anchor != anchor || m.snapshot.Start != start {
		t.Fatalf("second refresh moved window %d to %d, anchor %d to %d", start, m.snapshot.Start, anchor, m.anchor)
	}
}

// Each row is a unique 64-byte line, so the top row also identifies its byte offset.
func numberedLog(size int) string {
	var lines strings.Builder
	for i := 0; lines.Len() < size; i++ {
		fmt.Fprintf(&lines, "line %06d %s\n", i, strings.Repeat(".", 51))
	}
	return lines.String()[:size]
}

func firstVisibleText(m *Model) string {
	row := m.view.rows[m.top]
	return m.view.doc.Lines[row.Line].Text[row.Start:row.End]
}

type recordedReads struct {
	Reader
	offsets []int64
}

func (r *recordedReads) Read(ctx context.Context, q Query) (Snapshot, error) {
	r.offsets = append(r.offsets, q.Offset)
	return r.Reader.Read(ctx, q)
}

func TestFollowScrollDuringWholeFilePoll(t *testing.T) {
	for _, tc := range []struct {
		name   string
		scroll rune
	}{
		{"outside-first-window", tea.KeyPgUp},
		{"inside-first-window", tea.KeyPgDown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := numberedLog(6400)
			m, path := fileModel(t, text, Text)
			applyWork(t, m, key(m, tea.KeyEnd, 0)) // this case reads the end
			drive(t, m, key(m, tea.KeyPgUp, 0))
			reads := &recordedReads{Reader: m.opts.Reader}
			m.opts.Reader = reads
			writeFixture(t, path, []byte(text+numberedLog(WholeBytes)))
			poll := m.work(true, false)
			before := m.anchor
			drive(t, m, key(m, tc.scroll, 0))
			first, at := firstVisibleText(m), m.anchor
			applyWork(t, m, poll)
			if got := firstVisibleText(m); got != first {
				t.Fatalf("paused at byte %d %.12q, after poll starts at %d with %.12q", at, first, m.snapshot.Start, got)
			}
			if tc.scroll == tea.KeyPgUp {
				if len(reads.offsets) != 2 || reads.offsets[0] != before || reads.offsets[1] != at {
					t.Fatalf("read offsets %v, want [%d %d]", reads.offsets, before, at)
				}
			} else if len(reads.offsets) != 1 || reads.offsets[0] != before {
				t.Fatalf("covered row read offsets %v, want [%d]", reads.offsets, before)
			}
		})
	}
}

func TestFollowPausedAfterLargeFileReplacement(t *testing.T) {
	m, path := fileModel(t, numberedLog(4*WindowBytes), Text)
	applyWork(t, m, key(m, tea.KeyEnd, 0)) // this case reads the end
	drive(t, m, key(m, tea.KeyPgUp, 0))
	replacement := numberedLog(WholeBytes + 1024)
	writeFixture(t, path+".new", []byte(replacement))
	if err := os.Rename(path+".new", path); err != nil {
		t.Fatal(err)
	}
	applyWork(t, m, m.work(true, false))
	drive(t, m, key(m, tea.KeyPgUp, 0))
	first, at, start := firstVisibleText(m), m.anchor, m.snapshot.Start
	for range 2 {
		replacement += numberedLog(WindowBytes)
		writeFixture(t, path, []byte(replacement))
		applyWork(t, m, m.work(true, false))
		if got := firstVisibleText(m); got != first || m.snapshot.Start != start {
			t.Fatalf("paused at byte %d %.12q, append moved top to %.12q and window from %d to %d", at, first, got, start, m.snapshot.Start)
		}
	}
}

func TestFollowMousePauseKeepsPlaceDuringGrowth(t *testing.T) {
	for _, tc := range []struct {
		name   string
		size   int
		resume bool
	}{
		{"after-end", 6400, true},
		{"first-pause-near-end", WholeBytes - (100 << 10), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := numberedLog(tc.size)
			m, path := fileModel(t, text, Text)
			applyWork(t, m, key(m, tea.KeyEnd, 0)) // this case reads the end
			if tc.resume {
				drive(t, m, key(m, tea.KeyPgUp, 0))
				applyWork(t, m, key(m, tea.KeyEnd, 0))
			}
			mouse := tea.Mouse{Button: tea.MouseLeft, X: 1, Y: 1}
			_, cmd := m.Update(tea.MouseClickMsg(mouse))
			drive(t, m, cmd)
			_, cmd = m.Update(tea.MouseReleaseMsg(mouse))
			drive(t, m, cmd)
			if m.following {
				t.Fatal("mouse click did not pause")
			}
			before := firstVisibleText(m)
			writeFixture(t, path, []byte(text+numberedLog(WholeBytes)))
			applyWork(t, m, m.work(true, false))
			if got := firstVisibleText(m); got != before {
				t.Fatalf("mouse pause at %.12q, after growth at %.12q", before, got)
			}
		})
	}
}
