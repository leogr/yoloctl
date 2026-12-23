package markdownview

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

func documentOptions() ParseOptions {
	return ParseOptions{Method: ansi.GraphemeWidth, Theme: spaceview.NewTheme(true, nil, nil)}
}

func TestPlainConsumerUsesTheSharedRendererWithoutChatResolution(t *testing.T) {
	options := documentOptions()
	text := "# Report\n@reader m:ERERESIiQzOERFVVVVVVVQ and [doc](https://example.org)\n| A | B |\n| --- | --- |\n| x | y |\n```go\nprintln(\"hi\")\n```"
	doc := Parse(text, options)
	if doc.Sources != nil {
		t.Fatal("ordinary parse eagerly materialized source mappings")
	}
	if !strings.Contains(RenderText(doc), "@reader m:ERERESIiQzOERFVVVVVVVQ") {
		t.Fatal("plain consumer changed context tokens")
	}
	url, table := false, false
	for _, line := range doc.Lines {
		table = table || line.Table != nil
		for _, piece := range line.Pieces {
			if piece.Act.Kind != IntentNone && piece.Act.Kind != IntentURL {
				t.Fatal("plain consumer resolved a caller-specific action", piece.Act)
			}
			url = url || piece.Act == (Action{Kind: IntentURL, Value: "https://example.org"})
		}
	}
	// Individual lexer classes are checked by the moved lexer corpus; here the
	// important boundary is that actual code/table/URL data shares one layout.
	if !url || !table {
		t.Fatal("generic parse did not preserve table/URL content")
	}
	layout := Layout(doc, 32, LayoutOptions{Method: options.Method, Theme: options.Theme})
	copyCode := false
	for _, row := range layout.Rows {
		painted := Paint(options.Method, row.Runs, 32, options.Theme.Surface, nil, spaceview.Style{})
		if options.Method.StringWidth(painted) != 32 {
			t.Fatal("shared painter width changed")
		}
		for _, run := range row.Runs {
			copyCode = copyCode || run.Act == (Action{Kind: IntentCopyCode, Value: "println(\"hi\")\n"})
		}
	}
	if layout.Limited || !copyCode {
		t.Fatal("layout lost the inert code-copy region", layout.Limited, copyCode)
	}
}

func TestSourceMapsAreExplicitAndUseTheOriginalSelectionAlgorithm(t *testing.T) {
	options := documentOptions()
	options.MapSource = true
	doc := Parse("intro **bold** end", options)
	if len(doc.Sources) != len(doc.Lines) || doc.Sources[0].Src == nil {
		t.Fatal("explicit source mapping unavailable")
	}
	selection := SourceSelection{Lines: doc.Lines, Sources: doc.Sources, Text: "intro **bold** end", Render: func(s string) string {
		return RenderText(Parse(s, options))
	}}
	start := strings.Index(doc.Lines[0].Text, "bold")
	if got, ok := selection.Exact(0, start, 0, start+4, true, true); !ok || got != "**bold**" {
		t.Fatal("whole formatted source selection changed", got, ok)
	}
}

func TestGenericReplacementPreservesWholeCopyAndPartialSourceRefusal(t *testing.T) {
	options := documentOptions()
	options.MapSource = true
	text := "before token after"
	// Like chat's reference decorator, a caller marks the replacement span
	// before changing its display text. The shared helper owns no resolver.
	options.Decorate = func(text string, pieces []Piece, theme spaceview.Theme, prose bool) []Piece {
		if text == "before token after" {
			return Overlay(pieces, 7, 12, func(p Piece) Piece {
				p.Act = Action{Kind: 42, Value: "caller target"}
				return p
			})
		}
		return pieces
	}
	doc := Parse(text, options)
	lines := ApplyReplacements(doc.Lines, [][]Replacement{{{Start: 7, End: 12, Text: "expanded preview", Act: Action{Kind: 42, Value: "caller target"}}}})
	line := lines[0]
	if line.CopyText(0, len(line.Text)) != text || line.Pieces[1].Act.Kind != 42 {
		t.Fatal("replacement changed whole copy or interpreted opaque action")
	}
	lo, hi := ReplacementBounds(line, 8, 10)
	if lo != 7 || hi != 23 {
		t.Fatal("replacement hit range did not remain whole", lo, hi)
	}
	sources := append([]LineSource(nil), doc.Sources...)
	sources[0].Src = ReplacementSourceMap(line).Then(sources[0].Src)
	selection := SourceSelection{Lines: lines, Sources: sources, Text: text, Render: func(s string) string {
		return RenderText(Parse(s, options))
	}}
	if got, ok := selection.Exact(0, 0, 0, len(line.Text), true, true); !ok || got != text {
		t.Fatal("whole replacement source changed", got, ok)
	}
	if got, ok := selection.Exact(0, 8, 0, 10, true, true); ok {
		t.Fatal("partial replacement unexpectedly became exact source", got)
	}
}

func TestLayoutReportsTheExistingRowLimit(t *testing.T) {
	options := documentOptions()
	doc := Parse(strings.Repeat("x\n", MaxBodyRows+2), options)
	layout := Layout(doc, 20, LayoutOptions{Method: options.Method, Theme: options.Theme})
	last := layout.Rows[len(layout.Rows)-1]
	if !layout.Limited || len(layout.Rows) != MaxBodyRows+1 || !last.Decor || !strings.Contains(last.Runs[0].Text, "display row limit") {
		t.Fatal("existing limit marker/metadata changed", layout.Limited, len(layout.Rows))
	}
}

func TestBareURLBoundaries(t *testing.T) {
	for _, tc := range []struct {
		text   string
		i, end int
		link   string
		ok     bool
	}{
		{"", 0, 0, "", false},
		{"plain text", 0, 0, "", false},
		{"http://a", 0, len("http://a"), "http://a", true},
		{"see https://a).,] next", 4, len("see https://a).,]"), "https://a", true},
		{"see https://a)\tnext url", 4, len("see https://a)"), "https://a", true},
		{"https://a\u00a0b", 0, len("https://a\u00a0b"), "https://a\u00a0b", true},
		{"https://a\xff>", 0, len("https://a\xff>"), "https://a\xff", true},
		{"~~https://example.org/a~~", 2, len("~~https://example.org/a~~"), "https://example.org/a", true},
		// Source mode of **[Team notes](https://example.org/a_(b))**.
		{"**[Team notes](https://example.org/a_(b))**", 15, len("**[Team notes](https://example.org/a_(b))**"), "https://example.org/a_(b)", true},
		// Source mode of a code span.
		{"open `https://example.org/a`, then", 6, len("open `https://example.org/a`,"), "https://example.org/a", true},
		{"(see https://x/Foo_(bar)).", 5, len("(see https://x/Foo_(bar))."), "https://x/Foo_(bar)", true},
	} {
		end, link, ok := URLAt(tc.text, tc.i)
		if end != tc.end || link != tc.link || ok != tc.ok {
			t.Errorf("URLAt(%q, %d) = (%d, %q, %t), want (%d, %q, %t)", tc.text, tc.i, end, link, ok, tc.end, tc.link, tc.ok)
		}
	}
}

func TestTrimURLTail(t *testing.T) {
	for _, tc := range []struct{ before, in, want string }{
		// The cases dev-co asked for: * and ~ always go, _ only when it
		// closes an opener before the URL or its [label](.
		{"**PR: ", "https://example.org/pull/12**", "https://example.org/pull/12"},
		{"see ", "https://docs.python.org/3/reference/datamodel.html#object.__init__", "https://docs.python.org/3/reference/datamodel.html#object.__init__"},
		{"", "https://x/a~", "https://x/a"},
		{"Read **[Team notes](", "https://example.org/a_(b))**", "https://example.org/a_(b)"},
		{"**", "https://x/a**", "https://x/a"},
		{"", "https://x/a*", "https://x/a"},
		{"~~", "https://example.org/a~~", "https://example.org/a"},
		{"_", "https://x/a_", "https://x/a"},
		{"__", "https://x/a__.", "https://x/a"},
		{"_**", "https://x/a**_", "https://x/a"},
		{"**_", "https://x/a_**.", "https://x/a"},
		{"Read _[notes](", "https://x/a_b)_", "https://x/a_b"},
		{"_", "https://x/a__", "https://x/a_"},
		{"", "https://x/a_", "https://x/a_"},
		{"_x_ ", "https://x/a_", "https://x/a_"},
		{"](", "https://x/a_", "https://x/a_"},
		{"", "https://x/a*b", "https://x/a*b"},
		{"", "https://en.wikipedia.org/wiki/Foo_(bar)", "https://en.wikipedia.org/wiki/Foo_(bar)"},
		{"", "https://x/a((b))", "https://x/a((b))"},
		{"", "https://x/a((b)))", "https://x/a((b))"},
		{"", "https://x/(a)(b))", "https://x/(a)(b)"},
		{"", "https://x/a)", "https://x/a"},
		{"", "https://x/a(b).", "https://x/a(b)"},
		{"", "https://x/a).,;:]>\"'", "https://x/a"},
		{"", "https://example.org/a?", "https://example.org/a"},
		{"", "https://example.org/a!", "https://example.org/a"},
		{"", "https://example.org/a?b=1", "https://example.org/a?b=1"},
		{"", "))", ""},
	} {
		if got := TrimURL(tc.before, tc.in); got != tc.want {
			t.Errorf("TrimURL(%q, %q) = %q, want %q", tc.before, tc.in, got, tc.want)
		}
	}
}

func TestTrimURLIsLinearInUnmatchedParentheses(t *testing.T) {
	// A recount per dropped ) would read about 10^12 bytes here.
	if got := TrimURL("", "https://x/"+strings.Repeat(")", 1<<20)); got != "https://x/" {
		t.Fatalf("TrimURL kept %d bytes", len(got))
	}
}
