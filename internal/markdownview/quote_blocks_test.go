package markdownview

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestQuotedTableAndNestedListFitTheirGutters(t *testing.T) {
	const text = "> | Name | State |\n> | --- | --- |\n> | Alpha | ready |\n" +
		">\n>> - an item with `inline code` and enough words to wrap\n\nOutside"
	mapped(t, text, func(wm ansi.Method, doc Document) {
		lines := doc.Lines
		if lines[0].Table == nil || lines[2].Table != lines[0].Table || lines[2].QuoteDepth != 1 ||
			lines[4].QuoteDepth != 2 || lines[4].List.Content == 0 || !strings.Contains(lines[4].Text, "inline code") {
			t.Fatalf("quoted table or list was not parsed: %+v", lines)
		}
		var inline bool
		for _, piece := range lines[4].Pieces {
			inline = inline || piece.Code && lines[4].Text[piece.Start:piece.End] == "inline code"
		}
		if !inline || lines[len(lines)-1].Quote {
			t.Fatal("inline code or the end of the quote was lost")
		}
		for _, width := range []int{8, 24, 80} {
			rows := Layout(doc, width, LayoutOptions{Method: wm}).Rows
			for _, row := range rows {
				assertStyledWidth(t, ParseOptions{Method: wm}, row, width)
				if !row.Decor && lines[row.Line].Quote && (len(row.Runs) == 0 || !strings.HasPrefix(row.Runs[0].Text, "│ ")) {
					t.Fatalf("width %d lost the bar at line %d: %+v", width, row.Line, row.Runs)
				}
			}
		}
	})
	source := RenderText(Parse(text, ParseOptions{Source: true}))
	if source != text {
		t.Fatalf("source view = %q", source)
	}
}

func TestQuotedFenceOwnsOnlyItsQuoteDepth(t *testing.T) {
	const text = "> ```go\n> > literal\nOutside\n```yoloctl\nbox list\n```"
	mapped(t, text, func(wm ansi.Method, doc Document) {
		lines := doc.Lines
		if lines[0].Block != "> literal\n" || !lines[0].Nested || !lines[1].Code ||
			lines[1].QuoteDepth != 1 || lines[1].Text != "> literal" || lines[2].Text != "Outside" || lines[2].Code {
			t.Fatalf("fence crossed its container or stripped literal code: %+v", lines)
		}
		selection := SourceSelection{Lines: lines, Sources: doc.Sources, Text: text,
			Render: func(s string) string { return RenderText(Parse(s, ParseOptions{Method: wm})) }}
		if got, ok := selection.Exact(1, 2, 1, len(lines[1].Text), true, true); !ok || got != "> ```go\n> literal\n> ```" {
			t.Fatalf("quote inside the unclosed fence = %q (%t)", got, ok)
		}
	})
	commands := CommandFences(text)
	if len(commands) != 1 || commands[0].Line != "box list" || commands[0].At != strings.Index(text, "```yoloctl") {
		t.Fatalf("command below the quote = %+v", commands)
	}
}

func TestQuoteDoesNotCloseTheEnclosingCommandList(t *testing.T) {
	const text = "- item\n  > quoted example\n  ```yoloctl\n  box list\n  ```"
	if got := CommandFences(text); len(got) != 0 {
		t.Fatalf("fence in a list became a command: %+v", got)
	}
}

func TestOrderedListAlignmentStopsAtQuoteDepthChange(t *testing.T) {
	doc := Parse("> 1. first\n>> 100. nested\n2. outside", ParseOptions{})
	for _, line := range doc.Lines {
		if !line.List.Ordered || line.List.Pad != 0 {
			t.Fatalf("list alignment crossed a quote boundary: %+v", line)
		}
	}
}
