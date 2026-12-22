package markdownview

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/yuin/goldmark/v2/ast"
)

// deepest is the most nodes of kind on one path from the root.
func deepest(root ast.Node, kind ast.NodeKind) int {
	most := 0
	_ = ast.Walk(root, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering || n.Kind() != kind {
			return ast.WalkContinue, nil
		}
		depth := 0
		for p := n; p != nil; p = p.Parent() {
			if p.Kind() == kind {
				depth++
			}
		}
		most = max(most, depth)
		return ast.WalkContinue, nil
	})
	return most
}

// Lists and quotes nest at most maxListDepth and maxQuoteDepth deep; deeper
// markers and their text stay visible as text in the deepest container.
func TestNestingCap(t *testing.T) {
	cases := []struct {
		name, in    string
		kind        ast.NodeKind
		depth       int
		lastRowText string // the end of the last row
	}{
		{"list at the cap", strings.Repeat("- ", maxListDepth) + "x", ast.KindList, maxListDepth, strings.Repeat("• ", maxListDepth) + "x"},
		{"list past the cap", strings.Repeat("- ", maxListDepth+3) + "x", ast.KindList, maxListDepth, strings.Repeat("• ", maxListDepth) + "- - - x"},
		{"ordered list past the cap", strings.Repeat("1. ", maxListDepth+1) + "x", ast.KindList, maxListDepth, strings.Repeat("1. ", maxListDepth+1) + "x"},
		{"quote at the cap", strings.Repeat("> ", maxQuoteDepth) + "x", ast.KindBlockquote, maxQuoteDepth, strings.Repeat("│ ", maxQuoteDepth) + "x"},
		{"quote past the cap", strings.Repeat("> ", maxQuoteDepth+2) + "x", ast.KindBlockquote, maxQuoteDepth, strings.Repeat("│ ", maxQuoteDepth) + "> > x"},
		// How a quote in an item draws its marker is the walker's; the bars
		// and the text are this test's.
		{"quotes in a list keep their own cap", "- " + strings.Repeat("> ", maxQuoteDepth+1) + "x", ast.KindBlockquote, maxQuoteDepth, "> x"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root, _ := gmParse([]byte(c.in), nil)
			if got := deepest(root, c.kind); got != c.depth {
				t.Fatalf("deepest %v = %d, want %d", c.kind, got, c.depth)
			}
			doc := Parse(c.in, ParseOptions{MapSource: true, Method: ansi.WcWidth})
			// Wide enough for every quote bar.
			rows := Layout(doc, 2*maxQuoteDepth+40, LayoutOptions{Method: ansi.WcWidth}).Rows
			if len(rows) == 0 {
				t.Fatal("no rows")
			}
			got := rowText(rows[len(rows)-1])
			if !strings.HasSuffix(got, c.lastRowText) || c.kind == ast.KindBlockquote && strings.Count(got, "│") != c.depth {
				t.Fatalf("last row = %q, want %q with %d bars for quotes", got, c.lastRowText, c.depth)
			}
		})
	}
}

// A line nested past the cap continues its paragraph in the deepest item, so
// the next lines of the document are read as before.
func TestNestingCapKeepsFollowingBlocks(t *testing.T) {
	in := strings.Repeat("- ", maxListDepth+1) + "deep\n\nafter\n\n> quoted"
	doc := Parse(in, ParseOptions{MapSource: true, Method: ansi.WcWidth})
	var texts []string
	for _, row := range Layout(doc, 200, LayoutOptions{Method: ansi.WcWidth}).Rows {
		texts = append(texts, rowText(row))
	}
	want := []string{strings.Repeat("• ", maxListDepth) + "- deep", "", "after", "", "│ quoted"}
	if strings.Join(texts, "\n") != strings.Join(want, "\n") {
		t.Fatalf("rows:\n%s\nwant:\n%s", strings.Join(texts, "\n"), strings.Join(want, "\n"))
	}
}
