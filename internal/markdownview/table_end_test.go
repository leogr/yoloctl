package markdownview

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// GFM 202: only a blank line or another block ends a table. A line without
// a separator pipe right under it is a one-cell row, and an indented code
// line, a quote or a list item still end it.
func TestTableEndsOnlyAtABlankLineOrAnotherBlock(t *testing.T) {
	for text, want := range map[string]string{
		"a | b\n---|---\nc | d\nplain":        "T T T T",
		"a | b\n---|---\n   c | d":            "T T T",
		"a | b\n---|---\nplain\n\nafter":      "T T T t t",
		"a | b\n---|---\n    x":               "T T f c f",
		"a | b\n---|---\n\tx":                 "T T f c f",
		"a | b\n---|---\n> q":                 "T T q",
		"a | b\n---|---\n- item":              "T T l",
		"> a | b\n> ---|---\n> plain":         "T T T",
		"> a | b\n> ---|---\n>     x":         "T T f c f",
		"- a | b\n  ---|---\n  plain\n  more": "l T T T T",
		"- a | b\n  ---|---\n      x":         "l T T f c f",
	} {
		mapped(t, text, func(_ ansi.Method, doc Document) {
			var got []string
			for _, dl := range doc.Lines {
				got = append(got, lineKind(dl))
			}
			if strings.Join(got, " ") != want {
				t.Fatalf("%q: %v, want %s", text, got, want)
			}
		})
	}
	if cells := TableBodyCells("  plain  "); len(cells) != 1 || cells[0] != "plain" {
		t.Fatalf("a row without a pipe is one cell: %q", cells)
	}
}

// A one-cell row is read for unsafe destinations like any other cell.
func TestUnsafeDestinationInAPipelessRow(t *testing.T) {
	denied := UnsafeDestinations("a | b\n---|---\n[x](http://e.org/\x01)")
	if len(denied) != 1 {
		t.Fatalf("denied %v, want the row's destination", denied)
	}
}

func TestIndentedCodeUnderTable(t *testing.T) {
	for _, tc := range []struct {
		name, text, block string
		quoted            bool
	}{
		{"root", "| a | b |\n|---|---|\n| 1 | 2 |\n    go test ./...", "go test ./...", false},
		{"indented header", "  | a | b |\n  |---|---|\n    code", "code", false},
		{"blank continuation", "| a | b |\n|---|---|\n    code\n\n    next", "code\n\nnext", false},
		{"outside quote", "> | a | b |\n> |---|---|\n    code", "code", false},
		{"definition then table", "[a]: https://x.y\n[a] | b\n---|---\n    code", "code", false},
		{"link header", "[a](https://x.y) | b\n---|---\n    code", "code", false},
		{"literal", "| a | b |\n|---|---|\n    **x**  \n      y\nnext", "**x**  \n  y", false},
		{"tab", "| a | b |\n|---|---|\n\t**x**", "**x**", false},
		{"quote", "> | a | b |\n> |---|---|\n>     **x**", "**x**", true},
		{"list", "- | a | b |\n  |---|---|\n      **x**", "**x**", false},
		{"nested", "> - | a | b |\n>   |---|---|\n>       **x**", "**x**", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mapped(t, tc.text, func(_ ansi.Method, doc Document) {
				var blocks []string
				var code []string
				for _, line := range doc.Lines {
					if line.Fence == FenceOpen {
						blocks = append(blocks, line.Block)
					}
					if line.Code {
						code = append(code, line.Text)
						if line.Quote != tc.quoted {
							t.Fatalf("code quote = %v, want %v", line.Quote, tc.quoted)
						}
					}
				}
				if len(blocks) != 1 || blocks[0] != tc.block || strings.Join(code, "\n") != tc.block {
					t.Fatalf("blocks %q, code %q, want %q", blocks, code, tc.block)
				}
			})
		})
	}
}

// A reference definition with pipes can look like a table header before
// the paragraph transformers run. It does not let code interrupt prose.
func TestDefinitionBeforeIndentedParagraph(t *testing.T) {
	mapped(t, "[a]: https://x.y/a|b\n---|---\n    code", func(_ ansi.Method, doc Document) {
		var kinds []string
		for _, line := range doc.Lines {
			kinds = append(kinds, lineKind(line))
		}
		if got := strings.Join(kinds, " "); got != "t t t" {
			t.Fatalf("line kinds %q, want t t t", got)
		}
	})
}
