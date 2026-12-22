package chatui

import (
	"testing"
)

// A drag that starts on any cell of a list row's indentation can be quoted.
func TestQuoteStartsInsideListIndentation(t *testing.T) {
	for _, tc := range []struct {
		text      string
		line, col int
		want      string
	}{
		{"- a\n  - nested item", 1, 1, ">  - nested item\n\n"},
		{"- one\n\n  two words", 2, 1, ">  two words\n\n"},
		{"1. one\n   second line", 1, 1, ">   second line\n\n"},
		{"1. one\n   second line", 1, 2, ">  second line\n\n"},
		{"- a\n  - b\n    - deep item", 2, 2, ">   - deep item\n\n"},
		{"- a\n    - four", 1, 1, "> - four\n\n"},
		{"1. one\n    second line", 1, 1, "> second line\n\n"},
	} {
		m := quoteModel(t, tc.text)
		line := m.body(&m.messages[m.indexOf("server:q")], 80).lines[tc.line].Text
		x0, y0 := cellOf(t, m, "server:q", tc.line, tc.col)
		x1, y1 := cellOf(t, m, "server:q", tc.line, len(line))
		drag(m, x0, y0, x1, y1)
		_ = m.SetDraft("")
		m.quoteSelection()
		if m.Draft() != tc.want {
			t.Errorf("%q line %d from column %d: draft %q, want %q (%s)", tc.text, tc.line, tc.col, m.Draft(), tc.want, m.notice)
		}
	}
}

// A drag released on the first cell of the next, indented row.
func TestQuoteEndsInsideListIndentation(t *testing.T) {
	m := quoteModel(t, "- one\n  - nested\n- last")
	x0, y0 := cellOf(t, m, "server:q", 0, 0)
	x1, y1 := cellOf(t, m, "server:q", 1, 0)
	drag(m, x0, y0, x1, y1)
	_ = m.SetDraft("")
	m.quoteSelection()
	if m.Draft() != "> - one\n>\n\n" {
		t.Errorf("draft %q (%s)", m.Draft(), m.notice)
	}
}
