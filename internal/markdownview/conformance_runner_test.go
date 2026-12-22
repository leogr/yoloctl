package markdownview_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// These tests check the conformance runner itself on hand-written inputs,
// so a blind spot in it cannot pass as agreement.

func TestConformanceExpectHTML(t *testing.T) {
	for _, tc := range []struct {
		html  string
		exact bool
		want  []string
		// spaced reads text line feeds as spaces (an encoded line feed).
		spaced bool
	}{
		{`<ol start="3"><li><p>a</p><blockquote><p>b <em>c</em></p></blockquote></li><li></li></ol>`, true,
			[]string{"3. p: a", "> · p: b *c*", "4. empty"}, false},
		{"<ul>\n<li>a\n<ul>\n<li>b</li>\n</ul>\n</li>\n</ul>", true,
			[]string{"- p: a", "· - p: b"}, false},
		{"<p><a href=\"/a b\">x<img src=\"i.png\" alt=\"\"></a> y<br />\nz  <code> k </code></p>", true,
			[]string{"p: [x![](<i.png>)](</a%20b>) y⏎z ` k `"}, false},
		{"<p><strong>a\nb</strong> <del>c</del> 2*3</p>", true,
			[]string{"p: **a⏎b** ~~c~~ 2\\*3"}, false},
		{`<table><thead><tr><th align="center">a</th><th>b</th></tr></thead><tbody><tr><td align="center">c</td><td><code>|</code></td></tr></tbody></table>`, true,
			[]string{"th[cl]: | a | b |", "td[cl]: | c | `|` |"}, false},
		{"<pre><code class=\"language-go\">x\ty\n\n</code></pre><pre><code></code></pre><hr />", true,
			[]string{`code[go]: "x   y\n"`, "code: (no lines)", "hr"}, false},
		{"<h2>A <strong>b</strong></h2><h5>c</h5>", true, []string{"h2: A b", "h5: c"}, false},
		{"<h2>A</h2><h5>c</h5>", false, []string{"h2: A", "h1/4-6: c"}, false},
		{"<!-- hidden --><div>\n<p>x</p>\n</div><script>y</script><p>z <a href=\"w\"></a></p>", true, []string{"p: x", "p: z"}, false},
		// An empty heading or paragraph shows only spacing: no block.
		{"<h1></h1><p><a href=\"\"></a></p><ul><li><p></p></li></ul>", true, []string{"- empty"}, false},
		// A line break takes the marks its neighbours share (CM 505).
		{"<p><a href=\"/u\">a</a>\n<a href=\"/u\">b</a> <a href=\"/u\">c</a></p>", true, []string{"p: [a⏎b](</u>) [c](</u>)"}, false},
		// An encoded line feed is the space a browser shows (CM 39).
		{"<p>foo\n\nbar<br />\nbaz</p>", true, []string{"p: foo bar⏎baz"}, true},
	} {
		blocks, err := expectHTML(tc.html, tc.exact, tc.spaced)
		if err != nil {
			t.Fatal(err)
		}
		if got := obsStrings(blocks); !slices.Equal(got, tc.want) {
			t.Errorf("%q:\n got %q\nwant %q", tc.html, got, tc.want)
		}
	}
}

func TestConformanceReadsRenderer(t *testing.T) {
	theme := spaceview.NewTheme(true, nil, nil)
	for _, tc := range []struct {
		markdown string
		want     []string
	}{
		{"- a **b**\n\n  c [d](/e)\n\n> q\n\n```go\nx\n```\n", []string{"- p: a **b**", "· p: c [d](</e>)", "> p: q", `code[go]: "x"`}},
		// An item whose marker shows no block is empty.
		{"-\n- a\n", []string{"- empty", "- p: a"}},
		// A marker alone on its source line: its text shows on the marker's
		// row (leogr's 08:39 choice); code follows on the next row.
		{"-\n  foo\n", []string{"- p: foo"}},
		{"-\n      foo\n", []string{`-⏎ code: "foo"`}},
		// A list that opens an item shows both markers on one row.
		{"- - foo\n1. - 2. bar\n", []string{"- - p: foo", "1. - 2. p: bar"}},
		// Code at the margin after a list is outside it (CM 257); code
		// and a quote drawn at the item's column are inside it.
		{" -    one\n\n     two\n", []string{"- p: one", `code: " two"`}},
		// An item opening with a fence keeps its marker alone on its row.
		{"- a\n\n      b\n\n  > c\n\n- ```\n  d\n  ```\n", []string{"- p: a", `· code: "b"`, "> · p: c", `-⏎ code: "d"`}},
		// A quote at the margin after a list leaves it.
		{"- a\n\n> b\n", []string{"- p: a", "> p: b"}},
		// A hard break inside emphasis keeps it across the break (CM 638).
		{"*foo  \nbar*\n", []string{"p: *foo⏎bar*"}},
	} {
		if got := obsStrings(observeRenderer(tc.markdown, theme)); !slices.Equal(got, tc.want) {
			t.Errorf("%q:\n got %q\nwant %q", tc.markdown, got, tc.want)
		}
	}
}

// List shapes the shared grammar does not produce today: the reader must
// still report each as a browser shows it, so its examples could match.
func TestConformanceReadsListShapes(t *testing.T) {
	item := markdownview.ListItem{Content: len("• ")}
	code := func(open markdownview.DisplayLine) []markdownview.DisplayLine {
		open.Fence, open.Decor = markdownview.FenceOpen, true
		return []markdownview.DisplayLine{open, {Text: "x", Code: true}, {Fence: markdownview.FenceClose, Decor: true}}
	}
	for _, tc := range []struct {
		name  string
		lines []markdownview.DisplayLine
		want  []string
	}{
		{"item opening with code", code(markdownview.DisplayLine{Text: "• ", List: item}), []string{`- code: "x"`}},
		{"item opening with a rule", []markdownview.DisplayLine{{Text: "• ", List: item, Rule: true, Decor: true}}, []string{"- hr"}},
		{"item opening with a table", []markdownview.DisplayLine{{Text: "• a", List: item, Table: &markdownview.TableInfo{Align: []byte("l")}, Cells: [][2]int{{len("• "), len("• a")}}}}, []string{"- th[l]: | a |"}},
		{"code at the margin after a list", append([]markdownview.DisplayLine{{Text: "• a", List: item}}, code(markdownview.DisplayLine{})...), []string{"- p: a", `code: "x"`}},
		{"empty item in a quote", []markdownview.DisplayLine{{Text: "•", List: markdownview.ListItem{Content: len("•")}, Quote: true, QuoteDepth: 1}, {Text: "c"}}, []string{"> - empty", "p: c"}},
	} {
		r := &reader{lines: tc.lines}
		r.read()
		if got := obsStrings(r.blocks); !slices.Equal(got, tc.want) {
			t.Errorf("%s:\n got %q\nwant %q", tc.name, got, tc.want)
		}
	}
}

func TestConformancePaintCheck(t *testing.T) {
	link := markdownview.Action{Kind: markdownview.IntentURL, Value: "https://example.org"}
	dl := markdownview.DisplayLine{Text: "see doc", Pieces: []markdownview.Piece{{Start: 0, End: 4}, {Start: 4, End: 7, Act: link}}}
	for _, tc := range []struct {
		name string
		runs []markdownview.Run
		want string // a substring of the one finding; "" for none
	}{
		{"agrees", []markdownview.Run{{Text: "see ", Copy: true}, {Text: "doc", Copy: true, Start: 4, Act: link}}, ""},
		{"hit outside the label", []markdownview.Run{{Text: "see ", Copy: true, Act: link}, {Text: "doc", Copy: true, Start: 4, Act: link}}, "byte 0 shows action"},
		{"decoration opens", []markdownview.Run{{Text: "• ", Act: link}, {Text: "see ", Copy: true}, {Text: "doc", Copy: true, Start: 4, Act: link}}, "decoration"},
		{"wrong bytes", []markdownview.Run{{Text: "sea ", Copy: true}, {Text: "doc", Copy: true, Start: 4, Act: link}}, "is not its bytes"},
		{"text missing", []markdownview.Run{{Text: "see ", Copy: true}}, "not painted"},
	} {
		r := &reader{lines: []markdownview.DisplayLine{dl}}
		r.paint([]markdownview.BodyRow{{Line: 0, End: 7, Runs: tc.runs}}, ansi.GraphemeWidth)
		var findings []string
		for _, b := range r.blocks {
			findings = append(findings, b.info)
		}
		switch {
		case tc.want == "" && len(findings) > 0:
			t.Errorf("%s: unexpected findings %q", tc.name, findings)
		case tc.want != "" && (len(findings) == 0 || !strings.Contains(findings[0], tc.want)):
			t.Errorf("%s: findings %q, want one with %q", tc.name, findings, tc.want)
		}
	}
}

func TestConformanceRecordCheck(t *testing.T) {
	run := func(id, exp, act string) measured {
		return measured{example: conformanceExample{ID: id, Section: "S"}, expected: []string{exp}, actual: []string{act}}
	}
	runs := []measured{run("CM 1", "p: a", "p: a"), run("CM 2", "p: a", "p: b"), run("CM 3", "p: a", "p: c")}
	runs[1].effects = map[string]bool{"hard-break": true}
	good := varianceRecord{
		Reasons: []reason{{Reason: "r", Status: statusDefect, Summary: "s", IDs: []string{"CM 2", "CM 3"}}},
		Variances: []variance{
			{N: 1, ID: "CM 2", Section: "S", Expected: []string{"p: a"}, Actual: []string{"p: b"}},
			{N: 2, ID: "CM 3", Section: "S", Expected: []string{"p: a"}, Actual: []string{"p: c"}},
		},
		Normalizations: normalizationsFrom(runs),
	}
	theme := spaceview.NewTheme(true, nil, nil)
	if problems := good.check(runs, theme); len(problems) != 0 {
		t.Fatalf("a matching record has problems: %q", problems)
	}
	for _, tc := range []struct {
		name   string
		change func(*varianceRecord)
		want   string
	}{
		{"unexplained", func(r *varianceRecord) { r.Variances = r.Variances[:1]; r.Reasons[0].IDs = r.Reasons[0].IDs[:1] }, "CM 3 differs and is not recorded"},
		{"changed", func(r *varianceRecord) { r.Variances[1].Actual = []string{"p: d"} }, "CM 3: the renderer's result changed"},
		{"expectation", func(r *varianceRecord) { r.Variances[1].Expected = []string{"p: z"} }, "CM 3: the expectation changed"},
		{"stale", func(r *varianceRecord) {
			r.Variances = append([]variance{{N: 1, ID: "CM 1", Expected: []string{"p: a"}, Actual: []string{"p: x"}}}, r.Variances...)
			r.Variances[1].N, r.Variances[2].N = 2, 3
			r.Reasons[0].IDs = append(r.Reasons[0].IDs, "CM 1")
		}, "CM 1 now matches"},
		{"duplicate", func(r *varianceRecord) { r.Variances = append(r.Variances, r.Variances[1]); r.Variances[2].N = 3 }, "CM 3 is recorded twice"},
		{"unknown", func(r *varianceRecord) { r.Reasons[0].IDs = append(r.Reasons[0].IDs, "CM 9") }, "CM 9, which is not a published example"},
		{"two reasons", func(r *varianceRecord) {
			r.Reasons = append(r.Reasons, reason{Reason: "q", Status: statusPending, Summary: "s", IDs: []string{"CM 3"}})
		}, "CM 3 is listed under both"},
		{"no reason", func(r *varianceRecord) { r.Reasons[0].IDs = r.Reasons[0].IDs[:1] }, "CM 3 differs and has no reason"},
		{"unclassified", func(r *varianceRecord) { r.Reasons[0].Reason = unclassified }, "unclassified"},
		{"unapproved limit", func(r *varianceRecord) { r.Reasons[0].Status = statusLimit }, "no approval reference"},
		{"numbering", func(r *varianceRecord) { r.Variances[1].N = 5 }, "numbered 5"},
		{"unknown status", func(r *varianceRecord) { r.Reasons[0].Status = "approved" }, `status "approved"`},
		{"decision without an example", func(r *varianceRecord) { r.Reasons[0].Status = statusProposed }, "shows no example"},
		{"defect with an example", func(r *varianceRecord) { r.Reasons[0].Example = &reasonExample{ID: "CM 2"} }, "only a decision shows one"},
		{"example changed", func(r *varianceRecord) {
			r.Reasons[0].Status = statusPending
			r.Reasons[0].Example = &reasonExample{ID: "CM 2", Terminal: []string{"old"}}
		}, "no longer shows as recorded"},
		{"normalization stale", func(r *varianceRecord) {
			r.Normalizations = slices.Clone(r.Normalizations)
			r.Normalizations[1].IDs = nil
		}, "normalization hard-break affects 1 examples"},
	} {
		rec := good
		rec.Reasons = slices.Clone(good.Reasons)
		rec.Reasons[0].IDs = slices.Clone(good.Reasons[0].IDs)
		rec.Variances = slices.Clone(good.Variances)
		tc.change(&rec)
		problems := rec.check(runs, theme)
		if !slices.ContainsFunc(problems, func(p string) bool { return strings.Contains(p, tc.want) }) {
			t.Errorf("%s: problems %q, want one with %q", tc.name, problems, tc.want)
		}
	}
}

// Update mode keeps a defect's reason when its result changes, but sends a
// held example (pending, proposed or approved) whose result or expectation
// changed back to unclassified, so no decision stands beside a result
// nobody saw.
func TestConformanceRecordUpdate(t *testing.T) {
	run := func(id, exp, act string) measured {
		return measured{example: conformanceExample{ID: id, Section: "S"}, expected: []string{exp}, actual: []string{act}}
	}
	old := varianceRecord{
		Reasons: []reason{
			{Reason: "d", Status: statusDefect, Summary: "s", IDs: []string{"CM 1"}},
			{Reason: "l", Status: statusLimit, Summary: "s", Approval: "m:x", IDs: []string{"CM 2", "CM 3", "CM 4"}},
		},
		Variances: []variance{
			{N: 1, ID: "CM 1", Expected: []string{"p: a"}, Actual: []string{"p: b"}},
			{N: 2, ID: "CM 2", Expected: []string{"p: a"}, Actual: []string{"p: b"}},
			{N: 3, ID: "CM 3", Expected: []string{"p: a"}, Actual: []string{"p: b"}},
			{N: 4, ID: "CM 4", Expected: []string{"p: a"}, Actual: []string{"p: b"}},
		},
	}
	runs := []measured{run("CM 1", "p: a", "p: c"), run("CM 2", "p: a", "p: b"), run("CM 3", "p: a", "p: c"), run("CM 4", "p: z", "p: b")}
	rec, _ := old.updated(runs, spaceview.NewTheme(true, nil, nil))
	got := map[string][]string{}
	for _, r := range rec.Reasons {
		got[r.Reason] = r.IDs
	}
	want := map[string][]string{"d": {"CM 1"}, "l": {"CM 2"}, unclassified: {"CM 3", "CM 4"}}
	if len(got) != len(want) {
		t.Fatalf("reasons %q, want %q", got, want)
	}
	for k, ids := range want {
		if !slices.Equal(got[k], ids) {
			t.Errorf("%s: %q, want %q", k, got[k], ids)
		}
	}
}

// A finished candidate keeps only approved limits.
func TestConformanceFinalCandidate(t *testing.T) {
	rec := varianceRecord{Reasons: []reason{
		{Reason: "l", Status: statusLimit, IDs: []string{"CM 1"}},
		{Reason: "d", Status: statusDefect, IDs: []string{"CM 2"}},
		{Reason: "p", Status: statusPending, IDs: []string{"CM 3"}},
		{Reason: "q", Status: statusProposed, IDs: []string{"CM 4"}},
	}}
	problems := rec.finalProblems()
	if len(problems) != 3 || slices.ContainsFunc(problems, func(p string) bool { return strings.Contains(p, "reason l ") }) {
		t.Errorf("problems %q, want one each for d, p and q", problems)
	}
}
