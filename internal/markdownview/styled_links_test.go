package markdownview

import (
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

func TestStyledLinkAdmissionAndSource(t *testing.T) {
	const dest = "notes_(draft).md#heading"
	for _, tc := range []struct {
		marker               string
		bold, italic, strike bool
	}{
		{"**", true, false, false}, {"*", false, true, false},
		{"***", true, true, false}, {"~~", false, false, true},
	} {
		for _, admitted := range []bool{false, true} {
			var seen []string
			raw := tc.marker + "[notes](" + dest + ")" + tc.marker
			opts := ParseOptions{Theme: spaceview.NewTheme(true, nil, nil), MapSource: true, Links: func(value string) Action {
				seen = append(seen, value)
				if admitted {
					return Action{Kind: IntentLocalFile, Value: value}
				}
				return Action{Value: value}
			}}
			doc := Parse(raw, opts)
			want := "notes"
			if !admitted {
				want += " (" + dest + ")"
			}
			if got := RenderText(doc); got != want || len(seen) != 1 || seen[0] != dest {
				t.Fatalf("%q: text %q, policy %q", raw, got, seen)
			}
			for _, p := range doc.Lines[0].Pieces {
				if p.Style.Bold != tc.bold || p.Style.Italic != tc.italic || p.Strike != tc.strike || p.Act.Value != dest {
					t.Errorf("styled piece %+v in %s", p, raw)
				}
			}
			selection := SourceSelection{Lines: doc.Lines, Sources: doc.Sources, Text: raw, Render: func(s string) string { return RenderText(Parse(s, opts)) }}
			if got, ok := selection.Exact(0, 0, 0, len(want), true, true); !ok || got != raw {
				t.Errorf("quote %q exact=%t want %q", got, ok, raw)
			}
			table := Parse("| report |\n|---|\n| "+raw+" |", opts)
			if !strings.Contains(RenderText(table), want) {
				t.Errorf("table: %q, want %q", RenderText(table), want)
			}
		}
	}
	// A picture inside strike retains the entire literal reference, as the
	// existing renderer does. It must not start an ordinary link at '['.
	const raw = "~~![p](a.png) x~~"
	for _, images := range []ImagePolicy{nil, func(Picture) (Action, bool) { t.Error("struck picture was classified"); return Action{}, true }} {
		doc := Parse(raw, ParseOptions{Theme: spaceview.NewTheme(true, nil, nil), Images: images, Links: func(dest string) Action {
			t.Errorf("struck picture became a link: %s", dest)
			return Action{Kind: IntentLocalFile, Value: dest}
		}})
		if got := RenderText(doc); got != "![p](a.png) x" {
			t.Errorf("struck picture %q", got)
		}
		for _, p := range doc.Lines[0].Pieces {
			if !p.Strike || p.Act != (Action{}) {
				t.Errorf("struck picture piece %+v", p)
			}
		}
	}

}
