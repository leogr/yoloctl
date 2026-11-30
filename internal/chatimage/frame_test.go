package chatimage

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// The frame fits its cells and its caption: every row has the same width,
// ✕ sits at the top right, and each cell row holds cols placeholders.
func TestFramedRows(t *testing.T) {
	for _, c := range []struct {
		cols, rows int
		caption    string
	}{{1, 1, ""}, {3, 2, ""}, {10, 4, ""}, {2, 2, "GIF"}, {12, 3, "GIF · first frame"}} {
		rows := FramedRows(c.cols, c.rows, c.caption, utf8.RuneCountInString(c.caption))
		if len(rows) != c.rows+2 {
			t.Fatalf("%+v: %d rows", c, len(rows))
		}
		width := func(r []Segment) int {
			n := 0
			for _, s := range r {
				if s.Kind == SegmentCells {
					n += c.cols // a placeholder and its two diacritics fill one cell
					continue
				}
				n += utf8.RuneCountInString(s.Text)
			}
			return n
		}
		w := width(rows[0])
		for i, r := range rows {
			if width(r) != w {
				t.Fatalf("%+v: row %d is %d wide, not %d", c, i, width(r), w)
			}
		}
		if rows[0][1].Kind != SegmentClose || rows[0][1].Text != "✕" {
			t.Fatalf("%+v: no ✕ at the top: %+v", c, rows[0])
		}
		if got := strings.Count(rows[1][1].Text, string(rune(0x10EEEE))); rows[1][1].Kind != SegmentCells || got != c.cols {
			t.Fatalf("%+v: %d placeholders", c, got)
		}
		if c.caption != "" && !strings.Contains(rows[len(rows)-1][1].Text, c.caption) {
			t.Fatalf("%+v: caption missing: %+v", c, rows[len(rows)-1])
		}
	}
}
