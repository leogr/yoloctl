package markdownview

import (
	"slices"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// CommonMark turns a code span's line endings into spaces (6.1), so the
// lines it spans show as one row, in a quote and a list item too.
func TestCodeSpanAcrossLinesShowsOneRow(t *testing.T) {
	for text, want := range map[string][]string{
		"a `b\nc` d":              {"a b c d"},
		"a `b\nc\nd` e\nf":        {"a b c d e", "f"},
		"> `a\n> b` c":            {"a b c"},
		"- `a\n  b` c\n- d":       {"• a b c", "• d"},
		"``\nfoo\nbar  \nbaz\n``": {"foo bar   baz"},
	} {
		mapped(t, text, func(_ ansi.Method, doc Document) {
			var got []string
			for _, dl := range doc.Lines {
				got = append(got, dl.Text)
			}
			if !slices.Equal(got, want) {
				t.Fatalf("%q: rows %q, want %q", text, got, want)
			}
		})
	}
}
