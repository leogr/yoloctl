package markdownview

import (
	"slices"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

func TestTableVS16DividerColumns(t *testing.T) {
	const input = "|Name|Stage|Detail|\n|---|---|---|\n" +
		"|one|▶️|alpha beta gamma delta epsilon zeta|\n" +
		"|two|▶️ ▶️|[target](https://example.test/target) eta theta iota kappa|\n" +
		"|bare|▶ ⏸ ⛔|下一行 and a Unicode continuation|\n" +
		"|pause|⏸️|lambda mu nu xi omicron pi rho|"
	for _, method := range []ansi.Method{ansi.WcWidth, ansi.GraphemeWidth} {
		options := documentOptions()
		options.Method = method
		for _, tc := range []struct {
			name    string
			width   int
			compact bool
		}{
			{"wide", 110, false},
			{"wrapped", 34, false},
			{"compact", 34, true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				source := input
				if tc.compact {
					source = strings.Replace(source, "lambda mu nu xi omicron pi rho", strings.Repeat("x", 160), 1)
				}
				doc := Parse(source, options)
				original := RenderText(doc)
				rows := Layout(doc, tc.width, LayoutOptions{Method: method, Theme: options.Theme, CompactTables: tc.compact, UnlimitedRows: true}).Rows
				var header []int
				var bodies, linkRows, closed int
				for _, row := range rows {
					if row.Decor {
						continue
					}
					buf := uv.NewScreenBuffer(tc.width, 1)
					buf.Method = method
					for _, run := range row.Runs {
						if run.Act == (Action{Kind: IntentURL, Value: "https://example.test/target"}) {
							linkRows++
						}
					}
					text := Paint(method, row.Runs, tc.width, 0, nil, spaceview.Style{})
					uv.NewStyledString(text).Draw(buf, buf.Bounds())
					var bars []int
					for x := 0; x < tc.width; x++ {
						c := buf.CellAt(x, 0)
						if c.Content == "│" {
							bars = append(bars, x)
						}
					}
					if row.Line == 0 {
						header = bars
						if len(header) != 2 {
							t.Fatalf("method=%v header has dividers %v: %q", method, header, text)
						}
					} else {
						bodies++
						if !slices.Equal(header, bars) {
							t.Fatalf("method=%v line %d has dividers %v, want %v", method, row.Line, bars, header)
						}
						if row.Closed {
							closed++
						}
					}
				}
				if bodies < 4 || linkRows == 0 || tc.name == "wrapped" && bodies == 4 || tc.compact && closed == 0 {
					t.Fatalf("method=%v body rows=%d link runs=%d compact rows=%d", method, bodies, linkRows, closed)
				}
				if text := RenderText(doc); text != original || !strings.Contains(text, "▶️ ▶️") {
					t.Fatal("layout changed the copyable graphemes")
				}
			})
		}
	}
}
