package markdownview

import (
	"slices"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// An HTML comment ends at the first --> (CommonMark 0.31.2, leogr's choice
// 4.5), so <!-- foo---> is a comment and shows nothing. GitHub's API shows
// it as text; the variance record notes that difference.
func TestCommentEndsAtTheFirstCloser(t *testing.T) {
	for text, want := range map[string][]string{
		"<!-- foo--->":     {""},
		"a <!-- foo---> b": {"a  b"},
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

// The dashes of the shortest comments are both opener and closer: CommonMark
// 0.31.2 ends the block on that line, so the comment is hidden and only text
// after it shows.
func TestShortestCommentsAreHidden(t *testing.T) {
	for text, want := range map[string][]string{
		"<!-->":           {""},
		"<!--->":          {""},
		"  <!-->":         {""},
		"<!-->x":          {"x"},
		"<!--->x":         {"x"},
		"<!--> x -->":     {"x -->"},
		"a\n\n<!-->\n\nb": {"a", "", "", "", "b"},
		"> <!-->":         {""},
		"- <!-->":         {"•", ""},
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
