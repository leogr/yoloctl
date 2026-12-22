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
		{"[literal `\\[x]`](/uri)", "literal \\[x]", []string{"literal ", "\\[x]"}},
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
	for _, tc := range []struct{ label, shown string }{
		{"show `a `` ] b` here", "show a `` ] b here"},
		{"show `a `` ] \\] b` here", "show a `` ] \\] b here"},
	} {
		for _, dest := range []string{"tree.md", "https://example.com/tree"} {
			raw := "[" + tc.label + "](" + dest + ")"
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
				want := tc.shown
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
					if got, ok := selection.Exact(0, 0, 0, len(tc.shown), true, true); !ok || got != raw {
						t.Fatalf("quote=%q exact=%t want %q", got, ok, raw)
					}
				}
			}
		}
	}
}

func TestBracketLinkAfterAutolink(t *testing.T) {
	for _, tc := range []struct{ auto, sep, suffix, shownSuffix string }{
		{"https://example.com/?q=[x](y", "", "", ""},
		{"https://example.com/?q=`", " ", " `done`", " done"},
	} {
		for _, dest := range []string{"tree.md", "https://example.com/tree"} {
			link := "[tree](" + dest + ")"
			raw := "<" + tc.auto + ">" + tc.sep + link + tc.suffix
			for _, admitted := range []bool{false, true} {
				var seen []string
				opts := ParseOptions{
					Theme: spaceview.NewTheme(true, nil, nil), MapSource: true,
					Links: func(value string) Action {
						seen = append(seen, value)
						if value == tc.auto || admitted {
							return bracketLinkPolicy(value)
						}
						return Action{Value: value}
					},
				}
				doc := Parse(raw, opts)
				label := "tree"
				if !admitted {
					label += " (" + dest + ")"
				}
				want := tc.auto + tc.sep + label + tc.shownSuffix
				if got := RenderText(doc); got != want || len(seen) != 2 || seen[0] != tc.auto || seen[1] != dest {
					t.Errorf("%q admitted=%t: text %q, policy %q; want %q and %q", raw, admitted, got, seen, want, dest)
					continue
				}
				row := doc.Lines[0]
				auto := 0
				var actionText strings.Builder
				for _, piece := range row.Pieces {
					if piece.Auto {
						auto++
						if row.Text[piece.Start:piece.End] != tc.auto || piece.Act != (Action{Kind: IntentURL, Value: tc.auto}) {
							t.Fatalf("incorrect autolink %+v", piece)
						}
					}
					if piece.Act.Value == dest {
						wantAction := Action{Value: dest}
						if admitted {
							wantAction = bracketLinkPolicy(dest)
						}
						if piece.Act != wantAction {
							t.Fatalf("sibling action %+v, want %+v", piece.Act, wantAction)
						}
						actionText.WriteString(row.Text[piece.Start:piece.End])
					}
				}
				if auto != 1 || actionText.String() != label {
					t.Fatalf("autolinks %d, sibling action text %q; want 1 and %q", auto, actionText.String(), label)
				}
				if admitted {
					selection := SourceSelection{
						Lines: doc.Lines, Sources: doc.Sources, Text: raw,
						Render: func(text string) string { return RenderText(Parse(text, opts)) },
					}
					start := len(tc.auto + tc.sep)
					if got, ok := selection.Exact(0, start, 0, start+len(label), true, true); !ok || got != link {
						t.Fatalf("quote=%q exact=%t want %q", got, ok, link)
					}
				}
			}
		}
	}
}

func TestBracketLinkOpaqueBoundaries(t *testing.T) {
	for _, tc := range []struct{ raw, shown, dest string }{
		// CommonMark example 526: the bracket inside the angle URL cannot close the label.
		{"[foo<https://example.com/?search=](uri)>", "[foohttps://example.com/?search=](uri)", "https://example.com/?search=](uri)"},
		{`\<https://example.com/?q=[tree](tree.md)>`, "<https://example.com/?q=tree>", "tree.md"},
		{`pre <!-- [x](y -->[tree](tree.md)`, "pre tree", "tree.md"},
		{`<span title="literal">[tree](tree.md)</span>`, `<span title="literal">tree</span>`, "tree.md"},
		{`\[x](y[tree](tree.md)`, "[x](ytree", "tree.md"},
		{`~~[x](y~~[tree](tree.md)`, "[x](ytree", "tree.md"},
		{`**[x](y**[tree](tree.md)`, "[x](ytree", "tree.md"},
		{`[FACT] **[x](y**[tree](tree.md)`, "[FACT] [x](ytree", "tree.md"},
		{`[literal **[x](y**[tree](tree.md)`, "[literal [x](ytree", "tree.md"},
		{`[label <https://example.com/?q=\[x\]>](tree.md)`, `label https://example.com/?q=\[x\]`, "tree.md"},
	} {
		var seen []string
		doc := Parse(tc.raw, ParseOptions{
			Theme: spaceview.NewTheme(true, nil, nil),
			Links: func(value string) Action {
				seen = append(seen, value)
				return bracketLinkPolicy(value)
			},
		})
		if got := RenderText(doc); got != tc.shown || strings.Join(seen, "|") != tc.dest {
			t.Errorf("%q: text %q, policy %q; want %q and %q", tc.raw, got, seen, tc.shown, tc.dest)
		}
	}
}

func TestBracketLinkQuoteBeforeAutolink(t *testing.T) {
	const link = "[tree](tree.md)"
	const angle = "<https://example.com/>"
	raw := link + angle
	opts := ParseOptions{Theme: spaceview.NewTheme(true, nil, nil), Links: bracketLinkPolicy, MapSource: true}
	doc := Parse(raw, opts)
	selection := SourceSelection{
		Lines: doc.Lines, Sources: doc.Sources, Text: raw,
		Render: func(text string) string { return RenderText(Parse(text, opts)) },
	}
	for _, tc := range []struct {
		start, end int
		want       string
	}{
		{0, len("tree"), link},
		{len("tree"), len(doc.Lines[0].Text), angle},
		{0, len(doc.Lines[0].Text), raw},
	} {
		if got, ok := selection.Exact(0, tc.start, 0, tc.end, true, true); !ok || got != tc.want {
			t.Errorf("quote=%q exact=%t want %q", got, ok, tc.want)
		}
	}
}
