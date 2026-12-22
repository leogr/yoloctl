package markdownview

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// A quote, a code card or a table inside a list item starts at the item's
// content column, as its container depth says (CommonMark 0.31.2 examples
// 254 and 321); prose keeps its own indentation. A view too narrow for the
// indentation draws them at the margin, as a list item's hanging indent.
func TestContainerIndentation(t *testing.T) {
	rows := func(text string, width int) []string {
		doc := Parse(text, ParseOptions{Method: ansi.WcWidth, Theme: spaceview.Theme{}})
		var out []string
		for _, row := range Layout(doc, width, LayoutOptions{Method: ansi.WcWidth}).Rows {
			var b strings.Builder
			for _, r := range row.Runs {
				b.WriteString(r.Text)
			}
			out = append(out, strings.TrimRight(b.String(), " "))
		}
		return out
	}
	got := rows("1.  A paragraph\n\n        indented code\n\n    > A block quote.", 40)
	if want := "    │ A block quote."; got[len(got)-1] != want {
		t.Fatalf("quote in an item: %q, want %q", got, want)
	}
	codeRow := func(rows []string) string {
		for _, r := range rows {
			if strings.Contains(r, "indented code") {
				return r
			}
		}
		return ""
	}
	if top := codeRow(rows("    indented code", 40)); codeRow(got) != "    "+top {
		t.Fatalf("code card in an item: %q, top-level %q", codeRow(got), top)
	}
	got = rows("- a\n  > b\n  ```\n  c\n  ```\n- d", 40)
	if got[1] != "  │ b" || !strings.HasPrefix(got[3], "  ") || got[len(got)-1] != "• d" {
		t.Fatalf("quote and fence in an item: %q", got)
	}
	// Inside a quote, the item's columns follow the bars.
	got = rows("> - a\n>   ```\n>   c\n>   ```", 40)
	if !strings.HasPrefix(got[2], "│   ") {
		t.Fatalf("fence in an item in a quote: %q", got)
	}
	// Too narrow: the margin, as before.
	got = rows("- a\n  > b", 10)
	if got[1] != "│ b" {
		t.Fatalf("narrow quote in an item: %q", got)
	}
	// A top-level quote and card are unchanged.
	if got = rows("> q\n\n```\nc\n```", 40); got[0] != "│ q" {
		t.Fatalf("top-level quote: %q", got)
	}
}
