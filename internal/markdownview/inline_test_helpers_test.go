package markdownview

import "github.com/leogr/yoloctl/internal/tui/spaceview"

// inlineMarkdownMap reads one line of inline Markdown with the shared
// grammar, as a table cell is read, for the unit tests written against the
// line reader's inline parser: its text and its pieces as spans, and, given
// src, the map back to the line.
func inlineMarkdownMap(line string, base spaceview.Style, theme spaceview.Theme, src *SourceMap, links LinkPolicy, images ImagePolicy) (string, []Span) {
	text, pieces, m := gmInlineText(line, base, theme, links, images, nil)
	if src != nil {
		*src = *m
	}
	spans := make([]Span, 0, len(pieces))
	for _, p := range pieces {
		spans = append(spans, Span{Start: p.Start, End: p.End, Style: p.Style, Code: p.Code, Act: p.Act, Classified: true, Strike: p.Strike, Auto: p.Auto, Opaque: p.Opaque, Echo: p.Echo})
	}
	return text, spans
}
