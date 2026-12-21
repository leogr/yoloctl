package markdownview

import "strings"

// SourceSelection is one parsed document and its lazily requested mappings.
// Render must use the same pure source/rendered mode as its display lines.
type SourceSelection struct {
	Lines      []DisplayLine
	Sources    []LineSource
	Text       string
	Render     func(string) string
	OmitFormat bool // omit marked runes from the selected source, for partial chat quotes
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
	var omitted [][2]int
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
						a = max(a, omitted[len(omitted)-1][1])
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
				omitted = append(omitted, [2]int{a, b})
			}
		}
	}
	// Line breaks at the highlight's own ends are the edges of lines
	// highlighted from their end or to their start: they quote nothing.
	want := strings.Join(parts, "\n")
	sb, se, okA := LineStart(q.Sources[la], oa)
	eb, ee, okB := LineEnd(q.Sources[lb], ob)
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
		src := Fenced(q.Text, q.Sources, la, lb, s, e)
		if q.Render(src) == want {
			if len(omitted) == 0 {
				return src, true
			}
			var clean strings.Builder
			at := s
			for _, r := range omitted {
				if r[0] >= at && r[1] <= e {
					clean.WriteString(q.Text[at:r[0]])
					at = r[1]
				}
			}
			clean.WriteString(q.Text[at:e])
			return fenced(q.Text, q.Sources, la, lb, s, e, clean.String()), true
		}
	}
	if want == "" {
		return "", true
	}
	return "", false
}
