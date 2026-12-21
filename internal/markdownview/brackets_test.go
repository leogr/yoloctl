package markdownview

import (
	"os"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

func bracketLinkPolicy(destination string) Action {
	if strings.HasPrefix(destination, "https://") {
		return Action{Kind: IntentURL, Value: destination}
	}
	return Action{Kind: IntentLocalFile, Value: destination}
}

func TestBracketedEvidenceMessage(t *testing.T) {
	// Exact message supplied for the reported plain-line and table-cell defect.
	raw, err := os.ReadFile("testdata/brackets-message.txt")
	if err != nil {
		t.Fatal(err)
	}
	doc := Parse(string(raw), ParseOptions{
		Theme:     spaceview.NewTheme(true, nil, nil),
		Links:     bracketLinkPolicy,
		MapSource: true,
	})
	text := RenderText(doc)
	if strings.Count(text, "[FACT]") != 5 || !strings.Contains(text, "[INFERENCE]") {
		t.Fatalf("literal evidence markers lost:\n%s", text)
	}
	want := []string{"Static evidence", "Catalog", "Rust constant", "load lists ahead of time", "expire after 15 minutes", "Adapter paths"}
	var got []string
	for _, line := range doc.Lines {
		for _, piece := range line.Pieces {
			if piece.Act.Kind == IntentLocalFile || piece.Act.Kind == IntentURL {
				got = append(got, line.Text[piece.Start:piece.End])
			}
		}
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("action labels = %q, want %q", got, want)
	}
}

func TestLiteralBracketLinks(t *testing.T) {
	// CommonMark 0.31.2 examples 511–515 and 518 exercise the label
	// boundary, including the nested and escaped bracket rules.
	for _, tc := range []struct {
		raw, shown string
		labels     []string
	}{
		{"[FACT] The [embedded tree](tree.md)", "[FACT] The embedded tree", []string{"embedded tree"}},
		{"[link] (/uri)", "[link] (/uri)", nil},                                        // 511
		{"[link [foo [bar]]](/uri)", "link [foo [bar]]", []string{"link [foo [bar]]"}}, // 512
		{"[link] bar](/uri)", "[link] bar](/uri)", nil},                                // 513
		{"[link [bar](/uri)", "[link bar", []string{"bar"}},                            // 514
		{`[link \[bar](/uri)`, "link [bar", []string{"link [bar"}},                     // 515
		{"[foo [bar](/uri)](/uri)", "[foo bar](/uri)", []string{"bar"}},                // 518
		{"[literal `\\[x]`](/uri)", "literal `\\[x]`", []string{"literal `\\[x]`"}},
		{"[FACT] [ONE] [label](a.md) [TWO] [other](b.md)", "[FACT] [ONE] label [TWO] other", []string{"label", "other"}},
	} {
		opts := ParseOptions{Theme: spaceview.NewTheme(true, nil, nil), Links: bracketLinkPolicy, MapSource: true}
		doc := Parse(tc.raw, opts)
		if got := RenderText(doc); got != tc.shown {
			t.Errorf("%q: got %q; want %q", tc.raw, got, tc.shown)
			continue
		}
		var labels []string
		for _, line := range doc.Lines {
			for _, p := range line.Pieces {
				if p.Act.Kind == IntentLocalFile || p.Act.Kind == IntentURL {
					labels = append(labels, line.Text[p.Start:p.End])
				}
			}
		}
		if strings.Join(labels, "|") != strings.Join(tc.labels, "|") {
			t.Errorf("%q: labels %q want %q", tc.raw, labels, tc.labels)
		}
		opts.Source = true
		if got := RenderText(Parse(tc.raw, opts)); got != tc.raw {
			t.Errorf("source mode changed %q to %q", tc.raw, got)
		}
	}
}

func TestBracketedRelativeLinkAdmissions(t *testing.T) {
	const path = ".yolo-team/tasks/research-competitor-pncrm/2026-12-21-model-names/REPORT.md"
	const label = "REPORT.md"
	for _, fragment := range []string{"", "#heading"} {
		dest := path + fragment
		for _, prefix := range []string{"", "[FACT] "} {
			link := "[" + label + "](" + dest + ")"
			for _, table := range []bool{false, true} {
				raw := prefix + link
				if table {
					raw = "| report |\n|---|\n| " + raw + " |"
				}
				for _, admitted := range []bool{false, true} {
					var seen []string
					policy := func(value string) Action {
						seen = append(seen, value)
						if admitted {
							return Action{Kind: IntentLocalFile, Value: value}
						}
						return Action{Value: value}
					}
					doc := Parse(raw, ParseOptions{Theme: spaceview.NewTheme(true, nil, nil), Links: policy, MapSource: true})
					if len(seen) != 1 || seen[0] != dest {
						t.Fatalf("%q: policy received %q, want %q", raw, seen, dest)
					}
					want := prefix + label
					if !admitted {
						want += " (" + dest + ")"
					}
					found := false
					for _, row := range doc.Lines {
						if !strings.Contains(row.Text, want) {
							continue
						}
						var actionText strings.Builder
						for _, piece := range row.Pieces {
							if piece.Act.Value == dest {
								if (piece.Act.Kind == IntentLocalFile) != admitted {
									t.Fatalf("%q: incorrect admission %+v", raw, piece.Act)
								}
								actionText.WriteString(row.Text[piece.Start:piece.End])
							}
						}
						if actionText.String() != strings.TrimPrefix(want, prefix) {
							t.Fatalf("%q: action text %q, want %q", raw, actionText.String(), strings.TrimPrefix(want, prefix))
						}
						found = true
					}
					if !found {
						t.Fatalf("%q: missing rendered cell/line %q in %q", raw, want, RenderText(doc))
					}
				}
			}
		}
	}
}

func TestBracketLinkQuoteKeepsItsOwnSource(t *testing.T) {
	raw := "[FACT] The [embedded tree](tree.md)"
	opts := ParseOptions{Theme: spaceview.NewTheme(true, nil, nil), Links: bracketLinkPolicy, MapSource: true}
	doc := Parse(raw, opts)
	selection := SourceSelection{
		Lines: doc.Lines, Sources: doc.Sources, Text: raw,
		Render: func(text string) string { return RenderText(Parse(text, opts)) },
	}
	const start = len("[FACT] The ")
	end := start + len("embedded tree")
	if got, ok := selection.Exact(0, start, 0, end, true, true); !ok || got != "[embedded tree](tree.md)" {
		t.Fatalf("quote=%q exact=%t", got, ok)
	}
}

func TestBracketLinkCodeRuns(t *testing.T) {
	// CommonMark 0.31.2 gives code spans precedence within link labels.
	// A longer run and brackets inside a single-backtick span are literal.
	for _, label := range []string{
		"show `a `` ] b` here",
		"show `a `` ] \\] b` here",
	} {
		for _, dest := range []string{"tree.md", "https://example.com/tree"} {
			raw := "[" + label + "](" + dest + ")"
			for _, admitted := range []bool{false, true} {
				var seen []string
				opts := ParseOptions{
					Theme: spaceview.NewTheme(true, nil, nil), MapSource: true,
					Links: func(value string) Action {
						seen = append(seen, value)
						if admitted {
							return bracketLinkPolicy(value)
						}
						return Action{Value: value}
					},
				}
				doc := Parse(raw, opts)
				want := label
				if !admitted {
					want += " (" + dest + ")"
				}
				if got := RenderText(doc); got != want || len(seen) != 1 || seen[0] != dest {
					t.Fatalf("%q admitted=%t: text %q, policy %q; want %q and %q", raw, admitted, got, seen, want, dest)
				}
				var actionText strings.Builder
				for _, piece := range doc.Lines[0].Pieces {
					if piece.Act.Value == dest {
						if (piece.Act.Kind != IntentNone) != admitted {
							t.Fatalf("unexpected action %+v", piece.Act)
						}
						actionText.WriteString(doc.Lines[0].Text[piece.Start:piece.End])
					}
				}
				if actionText.String() != want {
					t.Fatalf("action text %q, want %q", actionText.String(), want)
				}
				if admitted {
					selection := SourceSelection{
						Lines: doc.Lines, Sources: doc.Sources, Text: raw,
						Render: func(text string) string { return RenderText(Parse(text, opts)) },
					}
					if got, ok := selection.Exact(0, 0, 0, len(label), true, true); !ok || got != raw {
						t.Fatalf("quote=%q exact=%t want %q", got, ok, raw)
					}
				}
			}
		}
	}
}
