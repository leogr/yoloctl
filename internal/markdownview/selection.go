package markdownview

import (
	"regexp"
	"slices"
	"strings"
)

// SourceSelection is one parsed document and its lazily requested mappings.
// Render must use the same pure source/rendered mode as its display lines.
type SourceSelection struct {
	Lines   []DisplayLine
	Sources []LineSource
	Text    string
	Render  func(string) string
	// RenderContext gives the copyable rows of an excerpt, including its
	// original document references. Original is the excerpt before dedenting.
	RenderContext func(excerpt, original string, origin int) []DisplayLine
	OmitFormat    bool // omit marked runes from the selected source, for partial chat quotes
}

func (q SourceSelection) Blank(from, to int) bool {
	for n := from; n <= to; n++ {
		if q.Lines[n].Text != "" || q.Lines[n].Decor || strings.TrimSpace(q.Text[q.Sources[n].Start:q.Sources[n].End]) != "" {
			return false
		}
	}
	return true
}

func (q SourceSelection) Exact(la, oa, lb, ob int, startEdge, endEdge bool) (string, bool) {
	if q.Render == nil {
		return "", false
	}
	var parts []string
	var shown []DisplayLine
	var omitted []sourceEdit
	var clippedFence int
	for n := la; n <= lb; n++ {
		ls := q.Sources[n]
		if ls.DiagramClipped && ls.Fence != clippedFence {
			clippedFence = ls.Fence
			if FenceLine(q.Sources, clippedFence, true) < la || FenceLine(q.Sources, clippedFence, false) > lb {
				return "", false
			}
		}
		if q.Lines[n].Decor {
			continue
		}
		lo, hi := 0, len(q.Lines[n].Text)
		if n == la {
			lo = min(oa, hi)
		}
		if n == lb {
			hi = min(ob, hi)
		}
		line := q.Lines[n]
		parts = append(parts, line.CopyText(min(lo, hi), hi))
		shown = append(shown, DisplayLine{Text: parts[len(parts)-1], Code: line.Code})
		if source := q.Sources[n].Src; q.OmitFormat && source != nil {
			for _, p := range line.Pieces {
				if p.Act.Kind != IntentFormatMark || p.Start < lo || p.End > hi {
					continue
				}
				a, b := source.StartOf(p.Start), source.EndOf(p.End-1)
				if q.Text[a:b] != p.Act.Value {
					// An image caption maps to the whole reference. Locate
					// the marked rune in its alt text, leaving the target
					// and the Markdown syntax alone.
					if !strings.HasPrefix(q.Text[a:b], "![") {
						continue
					}
					end, _, alt, ok := pictureAt(q.Text[a:b], 0, b-a)
					if !ok || end != b-a {
						continue
					}
					b = a + 2 + len(alt)
					a += 2
					if len(omitted) > 0 {
						a = max(a, omitted[len(omitted)-1].to)
					}
					if a >= b {
						continue
					}
					at := strings.Index(q.Text[a:b], p.Act.Value)
					if at < 0 {
						continue
					}
					a += at
					b = a + len(p.Act.Value)
				}
				omitted = append(omitted, sourceEdit{a, b, ""})
			}
		}
	}
	// Line breaks at the highlight's own ends are the edges of lines
	// highlighted from their end or to their start: they quote nothing.
	want := strings.Join(parts, "\n")
	sb, se, okA := LineStart(q.Sources[la], oa)
	eb, ee, okB := LineEnd(q.Sources[lb], ob)
	// List indentation can be drawn narrower or wider than its source: an
	// edge inside it is the start of that row, or its first letter when the
	// indentation alone would make the quote code.
	if first := q.Sources[la]; !okA && oa <= first.ListIndent {
		sb = first.Start
		if row := q.Text[first.Start:first.End]; leadingColumns(row) >= 4 {
			sb += len(row) - len(strings.TrimLeft(row, " \t"))
		}
		se, okA = sb, true
	}
	if last := q.Sources[lb]; !okB && ob <= last.ListIndent {
		eb, ee, okB = last.Start, last.Start, true
	}
	if startEdge {
		want = strings.TrimLeft(want, "\n")
	} else {
		sb, se, okA = q.Sources[la].Start, q.Sources[la].Start, true
	}
	if endEdge {
		want = strings.TrimRight(want, "\n")
	} else {
		eb, ee, okB = q.Sources[lb].End, q.Sources[lb].End, true
	}
	if !okA || !okB {
		return "", false
	}
	// Angle autolink delimiters belong to the URL, even when the next
	// selection starts immediately after it (or ends immediately before it).
	// Keep any other adjacent markup eligible for the re-render check.
	if se < sb && q.Text[se] == '>' {
		for _, p := range q.Lines[la].Pieces {
			if p.Auto && p.End == oa {
				se++
				break
			}
		}
	}
	if eb < ee && q.Text[ee-1] == '<' {
		for _, p := range q.Lines[lb].Pieces {
			if p.Auto && p.Start == ob {
				ee--
				break
			}
		}
	}
	// A list can show other numbers than typed ("1. 1. 1."). A quote that
	// starts inside it keeps the numbers shown.
	rewrites := [][]sourceEdit{nil}
	if numbers := q.numbers(la, lb); numbers != nil {
		rewrites = append(rewrites, numbers)
	}
	// Markup touching the ends first, so whole spans keep their markers.
	for _, c := range [][2]int{{se, ee}, {sb, eb}} {
		s, e := c[0], c[1]
		for startEdge && s < e && q.Text[s] == '\n' {
			s++
		}
		for endEdge && e > s && q.Text[e-1] == '\n' {
			e--
		}
		if s >= e {
			continue
		}
		original := Fenced(q.Text, q.Sources, la, lb, s, e)
		for _, numbers := range rewrites {
			src := fenced(q.Text, q.Sources, la, lb, s, e, q.edited(s, e, numbers))
			matches, cut := q.Render(src) == want, 0
			if q.RenderContext != nil {
				listed := q.listed(la, lb)
				if !matches || listed {
					origin := s - len(fencePrefix(q.Text, q.Sources, la, s))
					for _, cut = range q.indentBefore(s) {
						excerpt := dedent(src, cut)
						_, content := quoteMarkers(excerpt)
						matches = sameRows(q.RenderContext(excerpt, original, origin), shown, listed && leadingColumns(content) < 4)
						if matches || !listed {
							break
						}
					}
				}
			}
			if matches {
				clean := q.edited(s, e, append(numbers, omitted...))
				return dedent(fenced(q.Text, q.Sources, la, lb, s, e, clean), cut), true
			}
		}
	}
	if want == "" {
		return "", true
	}
	return "", false
}

// sourceEdit replaces source bytes [from, to) in a quote.
type sourceEdit struct {
	from, to int
	text     string
}

// edited is the source [s, e) with the edits that lie inside it.
func (q SourceSelection) edited(s, e int, edits []sourceEdit) string {
	slices.SortStableFunc(edits, func(a, b sourceEdit) int { return a.from - b.from })
	var out strings.Builder
	at := s
	for _, r := range edits {
		if r.from >= at && r.to <= e {
			out.WriteString(q.Text[at:r.from] + r.text)
			at = r.to
		}
	}
	out.WriteString(q.Text[at:e])
	return out.String()
}

var shownNumber = regexp.MustCompile(`^[^\pL\pN]*([0-9]{1,9})[.)] `)

// numbers replaces the typed numbers of the selected list items by those shown.
func (q SourceSelection) numbers(la, lb int) []sourceEdit {
	var edits []sourceEdit
	for n := la; n <= lb; n++ {
		m := shownNumber.FindStringSubmatchIndex(q.Lines[n].Text)
		if m == nil || q.Sources[n].Src == nil || q.Lines[n].Code {
			continue
		}
		shown, from := q.Lines[n].Text[m[2]:m[3]], q.Sources[n].Src.StartOf(m[2])
		typed := len(q.Text[from:]) - len(strings.TrimLeft(q.Text[from:], "0123456789"))
		if typed > 0 && q.Text[from:from+typed] != shown {
			edits = append(edits, sourceEdit{from, from + typed, shown})
		}
	}
	return edits
}

// listed says whether a selected row is drawn inside a list item.
func (q SourceSelection) listed(la, lb int) bool {
	for i := la; i <= lb; i++ {
		if q.Sources[i].ListIndent > 0 {
			return true
		}
	}
	return false
}

// sameRows compares the text two sets of rows show, and which of it is code.
// A quote starts its own list, so with indented the rows outside code can
// start further left or right. Empty rows at the ends show nothing.
func sameRows(a, b []DisplayLine, indented bool) bool {
	a, b = trimRows(a), trimRows(b)
	return slices.EqualFunc(a, b, func(x, y DisplayLine) bool {
		if indented && !x.Code && !y.Code {
			return strings.TrimLeft(x.Text, " ") == strings.TrimLeft(y.Text, " ")
		}
		return x.Text == y.Text && x.Code == y.Code
	})
}

func trimRows(rows []DisplayLine) []DisplayLine {
	empty := func(l DisplayLine) bool { return strings.TrimLeft(l.Text, " ") == "" }
	for len(rows) > 0 && empty(rows[0]) {
		rows = rows[1:]
	}
	for len(rows) > 0 && empty(rows[len(rows)-1]) {
		rows = rows[:len(rows)-1]
	}
	return rows
}

// indentBefore lists what can come off the rows below a quote that starts at
// byte s: nothing, the spaces before its first row, or its list marker too.
func (q SourceSelection) indentBefore(s int) []int {
	line := q.Text[strings.LastIndexByte(q.Text[:s], '\n')+1 : s]
	spaces := len(line) - len(strings.TrimLeft(line, " "))
	return slices.Compact([]int{0, spaces, max(spaces, len(quoteMarker.FindString(line)))})
}

var quoteMarker = regexp.MustCompile(`^ *(?:[-*+]|[0-9]{1,9}[.)]) +`)

// dedent takes up to n leading spaces off every row after the first, so that
// they keep their place under a first row that lost as many.
func dedent(text string, n int) string {
	if n == 0 {
		return text
	}
	rows := strings.Split(text, "\n")
	for i := 1; i < len(rows); i++ {
		rows[i] = rows[i][min(n, len(rows[i])-len(strings.TrimLeft(rows[i], " "))):]
	}
	return strings.Join(rows, "\n")
}
