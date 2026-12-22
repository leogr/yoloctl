package markdownview

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// A rule or setext-looking line right under a table must not undo the
// formatting of the paragraph above the table.
func TestRuleUnderTableKeepsTheParagraphAbove(t *testing.T) {
	links := func(dest string) Action { return Action{Kind: IntentURL, Value: dest} }
	for _, under := range []string{"***", "---", "===", "Next steps\n---"} {
		raw := "See [plan](https://example.org)\n| a | b |\n|---|---|\n| 1 | 2 |\n" + under + "\nend"
		doc := Parse(raw, ParseOptions{Method: ansi.GraphemeWidth, Theme: spaceview.NewTheme(true, nil, nil), Links: links})
		if got := doc.Lines[0].Text; strings.TrimSpace(got) != "See plan" {
			t.Errorf("under %q: first line %q, want %q", under, got, "See plan")
		}
		var label strings.Builder
		for _, p := range doc.Lines[0].Pieces {
			if p.Act == (Action{Kind: IntentURL, Value: "https://example.org"}) {
				label.WriteString(doc.Lines[0].Text[p.Start:p.End])
			}
		}
		if label.String() != "plan" || Summary(raw, SummaryOptions{}) != "See plan" {
			t.Errorf("under %q: link label %q, summary %q", under, label.String(), Summary(raw, SummaryOptions{}))
		}
	}
}
