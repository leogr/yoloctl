package followview

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func wrappedLine(prefix string) string {
	var line strings.Builder
	line.WriteString(prefix)
	for i := range 300 {
		fmt.Fprintf(&line, "[%04d]..", i)
	}
	return line.String()
}

func pausedRow(t *testing.T, m *Model, text string) (string, int) {
	t.Helper()
	drive(t, m, key(m, tea.KeyEnd, 0))
	drive(t, m, key(m, tea.KeyPgUp, 0))
	r := m.view.rows[m.top]
	first := m.view.doc.Lines[r.Line].Text[r.Start:r.End]
	if len(first) < 16 || strings.Count(text, first) != 1 {
		t.Fatalf("want a unique row, got %q", first)
	}
	return first, strings.Index(text, first)
}

func TestFollowWrappedLineAtWindowTransition(t *testing.T) {
	for _, prefix := range []string{"\a", "\t", "\xff\xfe.", "\u0085."} {
		t.Run(fmt.Sprintf("%q", prefix), func(t *testing.T) {
			text := "header\r\n" + wrappedLine(strings.Repeat(prefix, 1024))
			m, path := fileModel(t, text, Text)
			first, at := pausedRow(t, m, text)
			writeFixture(t, path, []byte(text+"\n"+strings.Repeat("123456789012345\n", WholeBytes/16)))
			applyWork(t, m, m.work(true, false))
			if m.snapshot.Start != int64(at) || !strings.HasPrefix(m.view.text, first) {
				t.Fatalf("paused at byte %d %.16q, window starts at %d with %.16q", at, first, m.snapshot.Start, m.view.text)
			}
		})
	}
}

func TestFollowWrappedLineSourceToggle(t *testing.T) {
	text := wrappedLine("[guide](https://example.org/" + strings.Repeat("x", 1300) + ") ")
	m, _ := fileModel(t, text, Markdown)
	first, at := pausedRow(t, m, text)
	applyWork(t, m, key(m, 's', tea.ModCtrl))
	row := m.view.rows[m.top]
	if at < row.Start || at >= row.End {
		t.Fatalf("text %.16q at byte %d, source top row [%d,%d)", first, at, row.Start, row.End)
	}
	// Toggle back from the source row's own start, which can be earlier.
	before := text[row.Start : row.Start+8]
	applyWork(t, m, key(m, 's', tea.ModCtrl))
	if got := rowText(m.view.rows[m.top]); !strings.Contains(got, before) {
		t.Fatalf("restoring Markdown lost %q in %q", before, got)
	}
}

func TestFollowWrappedLineAtSharedBoundary(t *testing.T) {
	for _, prefix := range []string{"", "\a", "\t\t", "\xff"} {
		t.Run(fmt.Sprintf("%q", prefix), func(t *testing.T) {
			text := prefix + strings.Repeat("a", 80) + strings.Repeat("b", 78) + "\n" + strings.Repeat("short\n", 22)
			m, path := fileModel(t, text, Text)
			applyWork(t, m, key(m, tea.KeyHome, 0))
			m.scroll(1)
			before := rowText(m.view.rows[m.top])
			if before == "" || m.top != 1 || m.following {
				t.Fatal("missing second row")
			}
			longer := text + strings.Repeat(strings.Repeat("z", 78)+"\r\n", WholeBytes/80+2)
			writeFixture(t, path, []byte(longer))
			applyWork(t, m, m.work(true, false))
			if after := rowText(m.view.rows[m.top]); after != before {
				t.Fatalf("window at %d changed %q to %q", m.snapshot.Start, before, after)
			}
		})
	}
}

func TestFollowWrappedLineAfterHTMLBreak(t *testing.T) {
	text := "before<br>" + wrappedLine("[guide](https://example.org/"+strings.Repeat("x", 1300)+") ")
	m, _ := fileModel(t, text, Markdown)
	first, at := pausedRow(t, m, text)
	applyWork(t, m, key(m, 's', tea.ModCtrl))
	row := m.view.rows[m.top]
	if at < row.Start || at >= row.End {
		t.Fatalf("text %.16q at %d, source top row [%d,%d)", first, at, row.Start, row.End)
	}
	before := text[row.Start : row.Start+8]
	applyWork(t, m, key(m, 's', tea.ModCtrl))
	if got := rowText(m.view.rows[m.top]); !strings.Contains(got, before) {
		t.Fatalf("restoring Markdown after break lost %q in %q", before, got)
	}
}
