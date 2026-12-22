package markdownview

import (
	"fmt"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// pictures admits img/*.png, asks admission for pending/*, refuses the
// rest of the local paths, and leaves web addresses links.
func pictures(p Picture) (Action, bool) {
	switch dest := p.Destination; {
	case strings.HasPrefix(dest, "http"):
		return Action{}, false
	case strings.HasPrefix(dest, "img/"):
		return Action{Kind: IntentLocalFile, Value: dest}, true
	case strings.HasPrefix(dest, "pending/"):
		return Action{Kind: IntentNone, Value: dest}, true
	}
	return Action{}, true
}

func showOf(spans []Span) (Action, bool) {
	for _, sp := range spans {
		if sp.Act.Kind == IntentImage {
			return sp.Act, true
		}
	}
	return Action{}, false
}

// A picture reference from the original Markdown shows as its caption, with
// Show only when the view's policy admits the picture.
func TestPictureReferences(t *testing.T) {
	for _, c := range []struct {
		line, want string
		show       string
	}{
		{"see ![Build flow](img/flow.png) here", "see ▣ Build flow [Show] here", "img/flow.png"},
		{"![](img/flow.png)", "▣ Image [Show]", "img/flow.png"},
		{"![ ](img/flow.png)", "▣ Image [Show]", "img/flow.png"},
		{"![x](pending/a.png)", "▣ x", ""},
		{"![x](../../etc/passwd.png)", "▣ x", ""},
		{"![x](/abs/a.png)", "▣ x", ""},
		{"![chart](https://example.com/c.png)", "!chart (https://example.com/c.png)", ""},
		{"`![x](img/a.png)`", "![x](img/a.png)", ""},
		// \! escapes the '!' (CommonMark 0.31.2, Backslash escapes): what
		// follows is a link.
		{`\![x](img/a.png)`, `!x (img/a.png)`, ""},
		{"![x] (img/a.png)", "![x] (img/a.png)", ""},
		{"![x](img/a b.png)", "![x](img/a b.png)", ""},
	} {
		got, spans := inlineMarkdownMap(c.line, spaceview.Style{}, spaceview.Theme{}, nil, nil, pictures)
		if got != c.want {
			t.Errorf("%q: %q, want %q", c.line, got, c.want)
		}
		act, ok := showOf(spans)
		if (c.show != "") != ok || ok && act.Value != c.show {
			t.Errorf("%q: Show %+v %v, want %q", c.line, act, ok, c.show)
		}
	}
	// A pending picture carries its destination for admission, as a link would.
	_, spans := inlineMarkdownMap("![x](pending/a.png)", spaceview.Style{}, spaceview.Theme{}, nil, nil, pictures)
	if len(spans) != 1 || spans[0].Act != (Action{Kind: IntentNone, Value: "pending/a.png"}) {
		t.Fatalf("pending admission: %+v", spans)
	}
	// Without an image policy nothing changes.
	if got, _ := inlineMarkdownMap("![x](img/a.png)", spaceview.Style{}, spaceview.Theme{}, nil, nil, nil); got != "!x (img/a.png)" {
		t.Fatalf("no policy: %q", got)
	}
}

// The caption and Show stand for the whole reference: copy and Quote give
// back the original Markdown.
func TestPictureReferenceMapsToItsSource(t *testing.T) {
	line := "a ![Build flow](img/flow.png) b"
	src := &SourceMap{Hi: len(line)}
	got, _ := inlineMarkdownMap(line, spaceview.Style{}, spaceview.Theme{}, src, nil, pictures)
	for _, word := range []string{"▣ Build flow", "[Show]"} {
		k := strings.Index(got, word)
		if from, to := src.StartOf(k), src.EndOf(k+len(word)-1); line[from:to] != "![Build flow](img/flow.png)" {
			t.Fatalf("%q maps to %q", word, line[from:to])
		}
	}
}

// Through Parse: a document's prose gets pictures, numbered in document
// order whatever the policy says; a table cell shows the caption alone, with
// no Show and no link, and is not numbered.
func TestPictureReferencesInADocument(t *testing.T) {
	text := "Intro ![Flow](img/flow.png) ![Wait](pending/w.png)\n\n| a | b |\n|---|---|\n| ![T](img/t.png) | x |\n\n![Web](https://example.com/c.png) and **bold ![Last](img/last.png)**\n"
	var seen []Picture
	doc := Parse(text, ParseOptions{Images: func(p Picture) (Action, bool) {
		seen = append(seen, p)
		return pictures(p)
	}})
	var lines []string
	cell := false
	for _, l := range doc.Lines {
		lines = append(lines, l.Text)
		for _, p := range l.Pieces {
			if strings.Contains(l.Text[p.Start:p.End], "▣ T") {
				cell = true
				if p.Act != (Action{}) {
					t.Fatalf("a table cell's caption acts: %+v", p.Act)
				}
			}
		}
	}
	all := strings.Join(lines, "\n")
	if !strings.Contains(all, "Intro ▣ Flow [Show] ▣ Wait") || !strings.Contains(all, "bold ▣ Last [Show]") || !cell || strings.Contains(all, "▣ T [Show]") {
		t.Fatalf("document:\n%s", all)
	}
	var numbered []string
	for _, p := range seen {
		if !p.InTable {
			numbered = append(numbered, fmt.Sprintf("%d %s %s", p.N, p.Alt, p.Destination))
		}
	}
	if got := strings.Join(numbered, ", "); got != "0 Flow img/flow.png, 1 Wait pending/w.png, 2 Web https://example.com/c.png, 3 Last img/last.png" {
		t.Fatalf("numbered %s", got)
	}
}

// A picture shown now keeps its caption, which carries the action that
// hides it, and offers no Show.
func TestPictureShownOffersNoShow(t *testing.T) {
	act := Action{Kind: IntentImage, Value: "img/a.png", Extra: "k"}
	got, spans := inlineMarkdownMap("see ![A](img/a.png)", spaceview.Style{}, spaceview.Theme{}, nil, nil, func(Picture) (Action, bool) { return act, true })
	if got != "see ▣ A" {
		t.Fatalf("got %q", got)
	}
	for _, sp := range spans {
		if got[sp.Start:sp.End] == "▣ A" && sp.Act != act {
			t.Fatalf("the caption acts %+v", sp.Act)
		}
	}
}

func TestLinkedPictureUsesOuterLink(t *testing.T) {
	const raw = "[![chart](inside.png)](outside.md)"
	opts := ParseOptions{
		Theme: spaceview.NewTheme(true, nil, nil), MapSource: true,
		Links: func(dest string) Action {
			if dest != "outside.md" {
				t.Errorf("unexpected link destination %q", dest)
			}
			return Action{Kind: IntentLocalFile, Value: dest}
		},
		Images: func(p Picture) (Action, bool) {
			t.Errorf("image inside a link was independently classified: %+v", p)
			return Action{Kind: IntentLocalFile, Value: p.Destination}, true
		},
	}
	doc := Parse(raw, opts)
	if got := RenderText(doc); got != "▣ chart" {
		t.Fatalf("shown %q", got)
	}
	for _, p := range doc.Lines[0].Pieces {
		if p.Act != (Action{Kind: IntentLocalFile, Value: "outside.md"}) {
			t.Errorf("picture caption action %+v", p.Act)
		}
	}
	selection := SourceSelection{Lines: doc.Lines, Sources: doc.Sources, Text: raw, Render: func(text string) string { return RenderText(Parse(text, opts)) }}
	if got, ok := selection.Exact(0, 0, 0, len("▣ chart"), true, true); !ok || got != raw {
		t.Fatalf("quote=%q exact=%t want %q", got, ok, raw)
	}
}
