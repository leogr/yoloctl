package markdownview

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// costInputs are the plan's cost inputs (PLAN §6.3) and the review's three
// shapes, each of the last at two sizes so that a quadratic path shows as a
// fourfold cost for twice the input, plus nested markers filling chat's
// 1 MiB message limit.
func costInputs(b *testing.B) []struct{ name, text string } {
	follow, err := os.ReadFile("../../docs/specs/tui.md")
	if err != nil {
		b.Fatal(err)
	}
	table := func(rows, cols int) string {
		var s strings.Builder
		s.WriteString("|" + strings.Repeat(" h |", cols) + "\n|" + strings.Repeat("---|", cols) + "\n")
		for r := range rows {
			s.WriteString("|" + strings.Repeat("  |", cols-1) + fmt.Sprintf(" %d |\n", r))
		}
		return s.String()
	}
	logLines := func(n int) string {
		var s strings.Builder
		for i := range n {
			fmt.Fprintf(&s, "2026-12-15T03:%02d:%02dZ INFO worker %d finished step value=%d\n", i/60%60, i%60, i%16, i)
		}
		return s.String()
	}
	tables := func(n int) string {
		return strings.Repeat("h | h\n--|--\nx | x\nplain text line\n", n)
	}
	return []struct{ name, text string }{
		{"brackets-50000", strings.Repeat("[", 50000)},
		{"links-10000", strings.Repeat("[link](https://example.org/x) ", 10000)},
		{"wide-sparse-table-100x200", table(100, 200)},
		{"follow-docs-specs-tui.md", string(follow)},
		{"paragraph-10000-lines", logLines(10000)},
		{"paragraph-20000-lines", logLines(20000)},
		{"tables-in-a-paragraph-1000", tables(1000)},
		{"tables-in-a-paragraph-2000", tables(2000)},
		{"nested-markers-4000", strings.Repeat("- ", 4000) + "x\n"},
		{"nested-markers-8000", strings.Repeat("- ", 8000) + "x\n"},
		// Chat's 1 MiB message limit filled with nested markers (archyFable's
		// R2): 524,287 markers and one word, as one line of "- - x" nests;
		// markers alone would be one thematic break.
		{"nested-markers-1MiB", strings.Repeat("- ", 524287) + "x"},
		{"nested-quotes-1MiB", strings.Repeat("> ", 524287) + "x"},
	}
}

// BenchmarkParseCost is one Parse with source maps and the WcWidth method,
// as Chat and Follow parse a message or a file.
func BenchmarkParseCost(b *testing.B) {
	for _, in := range costInputs(b) {
		b.Run(in.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				Parse(in.text, ParseOptions{MapSource: true, Method: ansi.WcWidth})
			}
		})
	}
}
