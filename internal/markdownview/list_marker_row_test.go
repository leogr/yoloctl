package markdownview

import (
	"slices"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// A lone marker shows its item's first text line on its row; a block that
// cannot share a row (code, a table, a rule, raw HTML) starts on the next
// (leogr's 08:39 choice).
func TestLoneMarkerShowsTextOnItsRow(t *testing.T) {
	for text, want := range map[string][]string{
		"-   \n  foo":         {"• foo"},
		"1.\n   foo\n   bar":  {"1. foo", "   bar"},
		"> -\n>   foo":        {"• foo"},
		"- -\n    foo":        {"• • foo"},
		"- a\n-\n  # h":       {"• a", "• h"},
		"-\n  ---":            {"•", ""},
		"-\n  a | b\n  --|--": {"•", "a │ b", "──┼──"},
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
