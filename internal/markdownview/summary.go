package markdownview

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// SummaryOptions lets a caller supply its verified presentation of a choices
// outcome. A used empty string omits that fence; an unused result keeps its
// literal body. Occurrence has the same meaning as ChoiceOutcome.Occurrence.
type SummaryOptions struct {
	Outcome func(occurrence int) (text string, use bool)
}

// Summary projects the first visible block into plain words. It uses the
// rendered document's structure and label-only links without performing I/O,
// decorating tokens, following references, or activating pictures.
func Summary(text string, options SummaryOptions) string {
	if strings.TrimSpace(text) == "" {
		return ""
	}
	lines := Parse(text, ParseOptions{
		Method: ansi.GraphemeWidth,
		Links: func(destination string) Action {
			return Action{Kind: IntentURL, Value: destination}
		},
		Images: func(Picture) (Action, bool) { return Action{}, true },
	}).Lines
	fold := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	occurrence := 0
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if line.Fence == FenceOpen {
			body := line.Block
			if IsChoiceOutcomeFence(line.Text) {
				if !line.Nested && options.Outcome != nil {
					if label, use := options.Outcome(occurrence); use {
						body = label
					}
				}
				occurrence++
			}
			if summary := fold(body); summary != "" {
				return summary
			}
			for i+1 < len(lines) && lines[i+1].Code {
				i++
			}
			continue
		}
		if line.Hidden || line.Decor || line.Command || strings.TrimSpace(line.Text) == "" {
			continue
		}
		if line.Table != nil {
			var words []string
			rows := 0
			for ; i < len(lines) && lines[i].Table == line.Table && rows < 2; i++ {
				row := lines[i]
				if row.Cells == nil {
					continue
				}
				rows++
				for _, cell := range row.Cells {
					words = append(words, row.Text[cell[0]:cell[1]])
				}
			}
			if summary := fold(strings.Join(words, " ")); summary != "" {
				return summary
			}
			i--
			continue
		}
		var words []string
		for j := i; j < len(lines); j++ {
			row := lines[j]
			if row.Hidden {
				continue
			}
			if row.Decor || row.Command || row.Table != nil || row.Heading != line.Heading || row.QuoteDepth != line.QuoteDepth || strings.TrimSpace(row.Text) == "" || j > i && row.List.Content > 0 {
				break
			}
			from := 0
			if row.List.Content > 0 && !row.List.Ordered {
				from = row.List.Content
			}
			words = append(words, row.Text[from:])
			if row.HeadingEnd {
				break
			}
		}
		if summary := fold(strings.Join(words, " ")); summary != "" {
			return summary
		}
	}
	return ""
}
