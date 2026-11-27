package markdownview

import (
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// isPrepend reports whether r has Grapheme_Cluster_Break=Prepend under the
// segmenter of the pinned x/ansi: such a rune joins the letter after it.
func isPrepend(r rune) bool {
	joined := string(r) + "a"
	cluster, _ := ansi.FirstGraphemeCluster(joined, ansi.GraphemeWidth)
	return cluster == joined
}

var styledWidthCases = []string{"\u0601", "x \u06DD", "\u0D4E", "```\n\u0DDA\n```", "> \u0DDA", "a **\u0DDA**"}

// Put the sentinel after the actual painted styling. Measuring stripped
// text can join clusters across style boundaries that the grid keeps apart.
func assertStyledWidth(t *testing.T, options ParseOptions, row BodyRow, width int) {
	t.Helper()
	const sentinel = "§"
	line := Paint(options.Method, row.Runs, width, options.Theme.Surface, nil, spaceview.Style{})
	screen := uv.NewWindow(width+2, 1, options.Method)
	uv.NewStyledString(line+ansi.ResetStyle+sentinel).Draw(screen, screen.Bounds())
	if c := screen.CellAt(width, 0); c == nil || c.Content != sentinel {
		t.Fatalf("row has no sentinel at column %d: %q", width, line)
	}
}

func TestStyledGraphemeRenderWidth(t *testing.T) {
	for _, method := range []ansi.Method{ansi.WcWidth, ansi.GraphemeWidth} {
		options := documentOptions()
		options.Method = method
		for _, text := range styledWidthCases {
			rows := Layout(Parse(text, options), 20, LayoutOptions{Method: method, Theme: options.Theme}).Rows
			for _, row := range rows {
				assertStyledWidth(t, options, row, 20)
			}
		}
	}
}

// Prepended concatenation marks such as the Arabic year sign (U+0601), the
// end of ayah (U+06DD) and the Syriac abbreviation mark (U+070F) are visible
// text kept by Parse and copy.
func TestPrependMarksArePreserved(t *testing.T) {
	for _, r := range []rune{0x0601, 0x06DD, 0x070F} {
		if !isPrepend(r) {
			t.Fatalf("U+%04X is not Prepend", r)
		}
		text := "x " + string(r) + "12 y"
		if Plain(text) != text {
			t.Fatalf("Plain changed U+%04X: %q", r, Plain(text))
		}
		for _, wm := range []ansi.Method{ansi.WcWidth, ansi.GraphemeWidth} {
			options := documentOptions()
			options.Method = wm
			doc := Parse(text, options)
			found := false
			for _, line := range doc.Lines {
				if strings.ContainsRune(line.Text, r) {
					found = true
					if got := line.CopyText(0, len(line.Text)); got != text {
						t.Fatalf("U+%04X copy %q, want %q", r, got, text)
					}
				}
			}
			if !found {
				t.Fatalf("U+%04X missing after Parse with method %v", r, wm)
			}
		}
	}
}
