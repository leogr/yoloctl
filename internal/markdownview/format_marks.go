package markdownview

import (
	"slices"
	"strings"

	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// FormatMark replaces a format control in a chat rendering.
const FormatMark = "⟐"

// IsReorderingControl identifies the embedding, override and isolate controls
// masked in chat message text.
func IsReorderingControl(r rune) bool {
	return r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069
}

// MarkFormats changes rendered text after Markdown classification. The mark
// and each of these controls have the same UTF-8 length, so source offsets,
// action arguments and existing copy ranges keep their meaning.
func MarkFormats(dl DisplayLine, color spaceview.Color) DisplayLine {
	if !strings.ContainsFunc(dl.Text, IsReorderingControl) {
		return dl
	}
	text := []byte(dl.Text)
	var marks []Piece
	for i, r := range dl.Text {
		if IsReorderingControl(r) {
			end := i + len(FormatMark)
			copy(text[i:end], FormatMark)
			marks = append(marks, Piece{Start: i, End: end, Act: Action{Kind: IntentFormatMark, Value: string(r)}})
		}
	}
	var pieces []Piece
	emit := func(mark Piece, st spaceview.Style) {
		mark.Style = st
		mark.Style.FG = color
		pieces = append(pieces, mark)
	}
	i := 0
	for _, p := range dl.Pieces {
		for i < len(marks) && marks[i].Start < p.End {
			mark := marks[i]
			if mark.Start < p.Start {
				emit(mark, spaceview.Style{})
			} else {
				if mark.Start > p.Start {
					left := p
					left.End = mark.Start
					pieces = append(pieces, left)
				}
				emit(mark, p.Style)
				p.Start = mark.End
			}
			i++
		}
		if p.Start < p.End {
			pieces = append(pieces, p)
		}
	}
	for ; i < len(marks); i++ {
		emit(marks[i], spaceview.Style{})
	}
	dl.Text, dl.Pieces = string(text), pieces
	return dl
}

// formatLabelRuns keeps generated marks in decorative labels such as fence
// titles. The trailing ellipsis, if supplied by the layout, is decoration.
func formatLabelRuns(dl DisplayLine, label string) []Run {
	style := dl.Pieces[0].Style
	if !slices.ContainsFunc(dl.Pieces, func(p Piece) bool { return p.Act.Kind == IntentFormatMark }) {
		return []Run{Deco(label, style)}
	}
	text, clipped := label, false
	if !strings.HasPrefix(dl.Text, label) {
		text, clipped = strings.CutSuffix(label, "…")
	}
	var runs []Run
	for _, p := range dl.Pieces {
		end := min(p.End, len(text))
		if p.Start < end {
			runs = append(runs, Run{Text: text[p.Start:end], Style: p.Style, Act: p.Act})
		}
	}
	if clipped {
		runs = append(runs, Deco("…", style))
	}
	return runs
}
