package markdownview

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// A link with no visible label shows its destination once as plain text with
// no action (PLAN §3, CommonMark 0.31.2 example 484): copy gives the
// destination, and Quote maps it back to the whole link. With no destination
// either, it shows nothing (example 487).
func TestEmptyLinkLabelShowsItsDestination(t *testing.T) {
	links := func(d string) Action { return Action{Kind: IntentURL, Value: d} }
	text := "see [](https://example.org/x) and []() end"
	doc := Parse(text, ParseOptions{Method: ansi.WcWidth, Links: links, MapSource: true})
	dl := doc.Lines[0]
	if dl.Text != "see https://example.org/x and  end" {
		t.Fatalf("text %q", dl.Text)
	}
	for _, p := range dl.Pieces {
		if p.Act.Kind != IntentNone {
			t.Fatalf("an empty label got an action: %+v", p)
		}
	}
	var copied strings.Builder
	for _, row := range Layout(doc, 80, LayoutOptions{Method: ansi.WcWidth}).Rows {
		for _, r := range row.Runs {
			if r.Copy {
				copied.WriteString(r.Text)
			}
		}
	}
	if copied.String() != dl.Text {
		t.Fatalf("copy %q", copied.String())
	}
	m := doc.Sources[0].Src
	k := strings.Index(dl.Text, "https")
	if from, to := m.StartOf(k), m.EndOf(k+len("https://example.org/x")-1); text[from:to] != "[](https://example.org/x)" {
		t.Fatalf("the destination maps to %q", text[from:to])
	}
}
