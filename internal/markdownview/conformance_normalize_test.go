package markdownview_test

import (
	"slices"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// The comparison normalizes some differences away on both sides and does
// not observe some properties at all. Each is listed in the variance record
// with the examples it affects, so what a reader sees and the record does
// not hold is still named, with its IDs.

type normalization struct {
	Name    string   `json:"name"`
	Summary string   `json:"summary"`
	IDs     []string `json:"ids"`
}

// normalizationSummaries are the normalizations and unobserved properties,
// in the order the record lists them.
var normalizationSummaries = []struct{ name, summary string }{
	{"soft-line-break", "Normalized: a soft line break shows as a line break on the terminal, which keeps source lines; a browser shows a space. Both sides record a line break."},
	{"hard-break", "Normalized: a hard line break is recorded as a line break, like a soft one, so a renderer that drew one as the other would still match."},
	{"whitespace-as-typed", "Normalized: the terminal shows prose whitespace as typed (several spaces, a tab, a line's indentation); the record folds it to one space or line break, as a browser shows it."},
	{"break-marks", "Normalized: a line break takes the marks its two neighbours share, so two links or emphases on two lines read as one across the break."},
	{"code-tabs", "Normalized: tabs in code expand at four-column stops on both sides."},
	{"destination-encoding", "Normalized: link and picture destinations are percent-encoded as the CommonMark reference renderer writes href and src."},
	{"heading-bold", "Normalized: bold inside a heading or header cell is the block's own appearance and is not recorded."},
	{"picture-caption", "Normalized: the picture caption glyph ▣ is a decoration and is not recorded."},
	{"list-delimiter", "Normalized: an ordered item's delimiter. The terminal shows the one its author wrote (. or ), leogr's 08:38 choice); the published HTML keeps none, so the record writes a full stop on both sides."},
	{"empty-block", "Normalized: a paragraph or heading without text shows only spacing in a browser and is not recorded."},
	{"encoded-line-feed", "Normalized: a line feed written as a character reference reads as the space a browser shows; the published HTML writes it like a soft break."},
	{"link-title", "Not observed: link and picture titles."},
	{"tight-loose", "Not observed: whether a list is tight or loose; a browser spaces a loose list's items, the terminal keeps the source's blank lines."},
	{"adjacent-lists", "Not observed: the boundary between two adjacent lists of the same kind."},
	{"container-order", "Not observed: the order of quote and list nesting, only their depths."},
	{"heading-appearance", "Not observed: how a heading looks. The record compares reported levels; the terminal shows levels 1 and 4 to 6 alike, and level 2 as bold body text."},
}

// normalizationsFrom lists, for every normalization, the examples it
// affects in this run.
func normalizationsFrom(runs []measured) []normalization {
	out := make([]normalization, 0, len(normalizationSummaries))
	for _, n := range normalizationSummaries {
		entry := normalization{Name: n.name, Summary: n.summary, IDs: []string{}}
		for _, m := range runs {
			if m.effects[n.name] {
				entry.IDs = append(entry.IDs, m.example.ID)
			}
		}
		out = append(out, entry)
	}
	return out
}

// exampleEffects names what applies to one example: the HTML's structure,
// the blocks on each side before their inline normalization, and the
// reader's own notes (effects, filled by observe).
func exampleEffects(ex conformanceExample, spaced bool, expected, actual []obsBlock, effects map[string]bool) error {
	if spaced {
		effects["encoded-line-feed"] = true
	} else {
		soft, err := expectHTML(ex.HTML, hasHeading, true)
		if err != nil {
			return err
		}
		if !slices.Equal(obsStrings(soft), obsStrings(expected)) {
			effects["soft-line-break"] = true
		}
	}
	for side, blocks := range [][]obsBlock{expected, actual} {
		for _, b := range blocks {
			texts := b.cells
			if len(b.text) > 0 {
				texts = append(texts, b.text)
			}
			for _, chars := range texts {
				if breakMarks(chars) {
					effects["break-marks"] = true
				}
				// The terminal draws every heading and header cell bold:
				// only bold the HTML puts inside one goes unrecorded.
				if side == 0 && (strings.HasPrefix(b.kind, "h") || b.kind == "th") && slices.ContainsFunc(chars, func(c obsChar) bool { return c.m.bold }) {
					effects["heading-bold"] = true
				}
			}
		}
	}
	nodes, err := html.ParseFragment(strings.NewReader(ex.HTML), &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body})
	if err != nil {
		return err
	}
	body := &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body}
	for _, n := range nodes {
		body.AppendChild(n) // so top-level blocks see their neighbours
	}
	for n := body.FirstChild; n != nil; n = n.NextSibling {
		htmlEffects(n, 0, 0, effects)
	}
	return nil
}

// breakMarks reports a line break whose own marks differ from those its two
// neighbours share: one normalizeInline gives its neighbours' marks.
func breakMarks(chars []obsChar) bool {
	kept := func(c obsChar) bool { return c.m.code && c.r != '\n' }
	for i := 0; i < len(chars); {
		if !asciiSpace(chars[i].r) || kept(chars[i]) {
			i++
			continue
		}
		j, newline := i, false
		own := chars[i].m
		for j < len(chars) && asciiSpace(chars[j].r) && !kept(chars[j]) {
			newline = newline || chars[j].r == '\n'
			own = sharedMarks(own, chars[j].m)
			j++
		}
		if newline && i > 0 && j < len(chars) {
			if around := sharedMarks(chars[i-1].m, chars[j].m); sharedMarks(own, around) != around {
				return true
			}
		}
		i = j
	}
	return false
}

// htmlEffects notes the structure a browser shows that the record does not
// observe or normalizes, below n; items and quotes count the enclosing
// list items and quotes.
func htmlEffects(n *html.Node, items, quotes int, effects map[string]bool) {
	if n.Type != html.ElementNode {
		return
	}
	switch n.DataAtom {
	case atom.Br:
		effects["hard-break"] = true
	case atom.A, atom.Img:
		for _, a := range n.Attr {
			switch {
			case a.Key == "title":
				effects["link-title"] = true
			case (a.Key == "href" || a.Key == "src") && a.Val != "" && normalizeDestination(a.Val) != a.Val:
				effects["destination-encoding"] = true
			}
		}
	case atom.Pre:
		if strings.Contains(htmlText(n), "\t") {
			effects["code-tabs"] = true
		}
	case atom.Li:
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if c.DataAtom == atom.P {
				effects["tight-loose"] = true
			}
		}
		items++
	case atom.Blockquote:
		quotes++
	case atom.Ul, atom.Ol:
		next := n.NextSibling
		for next != nil && next.Type == html.TextNode && strings.TrimSpace(next.Data) == "" {
			next = next.NextSibling
		}
		if next != nil && next.DataAtom == n.DataAtom {
			effects["adjacent-lists"] = true
		}
	case atom.H1, atom.H2, atom.H4, atom.H5, atom.H6:
		effects["heading-appearance"] = true
	}
	if items > 0 && quotes > 0 {
		effects["container-order"] = true
	}
	if n.DataAtom == atom.P || n.DataAtom == atom.H1 || n.DataAtom == atom.H2 || n.DataAtom == atom.H3 || n.DataAtom == atom.H4 || n.DataAtom == atom.H5 || n.DataAtom == atom.H6 {
		if blank(plainChars(htmlText(n), obsMarks{})) && !hasVisibleElement(n) {
			effects["empty-block"] = true
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		htmlEffects(c, items, quotes, effects)
	}
}

// hasVisibleElement is a picture or checkbox below n: shown without text.
func hasVisibleElement(n *html.Node) bool {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.DataAtom == atom.Img || c.DataAtom == atom.Input || hasVisibleElement(c) {
			return true
		}
	}
	return false
}
