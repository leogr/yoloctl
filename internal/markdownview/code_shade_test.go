package markdownview

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// Every code span, one of spaces only included, is drawn on the code shade
// and nothing else in prose is; the shade adds no cells, follows a wrapped
// span onto each row and gives way to a selection.
func TestCodeSpansAreShaded(t *testing.T) {
	for _, dark := range []bool{true, false} {
		theme := spaceview.NewTheme(dark, nil, nil)
		shade := CodeCard(theme)
		if shade == 0 || shade == theme.Text {
			t.Fatalf("dark %v: code shade %v", dark, shade)
		}
		doc := Parse("run `go test` and `  ` then `a long code span that wraps`", ParseOptions{Method: ansi.WcWidth, Theme: theme})
		rows := Layout(doc, 24, LayoutOptions{Method: ansi.WcWidth, Theme: theme}).Rows
		var shaded []string
		for _, row := range rows {
			for _, run := range row.Runs {
				if run.Style.BG == shade {
					shaded = append(shaded, run.Text)
				} else if run.Style.BG != 0 {
					t.Fatalf("dark %v: run %q has background %v", dark, run.Text, run.Style.BG)
				}
			}
		}
		if got := strings.Join(shaded, "|"); got != "go test|  |a long code span that |wraps" {
			t.Fatalf("dark %v: shaded runs %q", dark, got)
		}
		if got := rowText(rows[0]); !strings.HasPrefix(got, "run go test and    then") {
			t.Fatalf("dark %v: padding cells added: %q", dark, got)
		}
		sel := spaceview.Style{BG: theme.Label}
		painted := Paint(ansi.WcWidth, rows[0].Runs, 24, 0, func(Run) (int, int) { return 0, 1 << 20 }, sel)
		if !strings.Contains(painted, spaceview.StyleText("go test", sel)) {
			t.Fatalf("dark %v: the shade survives a selection: %q", dark, painted)
		}
	}
}

// A fenced block's card fills the width beside its container's gutter on
// every row, its label row and frames included.
func TestCodeCardsFillTheTextWidth(t *testing.T) {
	theme := spaceview.NewTheme(true, nil, nil)
	for _, c := range []struct {
		in    string
		width int
	}{
		{"```go\nx := 1\n```", 40},
		{"> ```\n> x\n> ```", 40},
		{"- item\n\n  ```\n  x\n  ```", 40},
	} {
		doc := Parse(c.in, ParseOptions{Method: ansi.WcWidth, Theme: theme})
		rows := Layout(doc, c.width, LayoutOptions{Method: ansi.WcWidth, Theme: theme}).Rows
		cards := 0
		for _, row := range rows {
			dl := doc.Lines[row.Line]
			if !dl.Code && dl.Fence == FenceNone {
				continue
			}
			cards++
			if w := RunsWidth(ansi.WcWidth, row.Runs); w != c.width {
				t.Fatalf("%q: card row %q is %d cells, want %d", c.in, rowText(row), w, c.width)
			}
			if last := row.Runs[len(row.Runs)-1]; last.Style.BG != CodeCard(theme) {
				t.Fatalf("%q: card row %q ends unshaded", c.in, rowText(row))
			}
		}
		if cards == 0 {
			t.Fatalf("%q: no card rows", c.in)
		}
	}
}

// A terminal with only the 16 basic colors would draw the derived shade as
// the background itself; the theme then shades code with the basic gray
// beside it.
func TestBasicColorsCodeShade(t *testing.T) {
	for _, c := range []struct {
		dark bool
		want spaceview.Color
	}{{true, spaceview.PaletteColor(8)}, {false, spaceview.PaletteColor(7)}} {
		theme := spaceview.NewTheme(c.dark, nil, nil).BasicColors()
		if got := CodeCard(theme); got != c.want {
			t.Fatalf("dark %v: basic code shade %v, want %v", c.dark, got, c.want)
		}
		if theme.Popup != spaceview.NewTheme(c.dark, nil, nil).Popup {
			t.Fatalf("dark %v: BasicColors changed other backgrounds", c.dark)
		}
	}
}
