package chatimage

import (
	"strings"

	"github.com/charmbracelet/x/ansi/kitty"
)

// A shown picture is drawn in a rounded frame, with ✕ at its top right and
// an optional caption on its bottom border:
//
//	╭───── ✕ ─╮
//	│ ▒▒▒▒▒▒▒ │
//	╰──── GIF ─╯
//
// The layout is shared by every view that shows pictures; each view styles
// the segments and gives ✕ and the cells its own action.

// SegmentKind says what part of the frame a segment draws.
type SegmentKind int

const (
	// SegmentBorder is frame lines, corners and the padding inside them.
	SegmentBorder SegmentKind = iota
	// SegmentClose is the ✕ that hides the picture.
	SegmentClose
	// SegmentCells is one row of placeholder cells in the image's colour.
	SegmentCells
	// SegmentCaption is the caption on the bottom border.
	SegmentCaption
)

// GIFCaption is an animated GIF's caption on its frame: the picture is its
// first frame.
const GIFCaption = "GIF · first frame"

// Reason is an error code's plain words, as chat and Follow say them.
func Reason(code string) string {
	switch code {
	case "unsupported":
		return "this terminal cannot show images"
	case "busy":
		return "another image is loading; try again"
	case "not_png":
		return "the file is not a PNG, JPEG or GIF image"
	case "too_large":
		return "the image is too large"
	case "denied":
		return "you cannot read this file"
	case "stale":
		return "the display changed; try again"
	}
	return "the image could not be read"
}

// Segment is one styled piece of a frame row.
type Segment struct {
	Kind SegmentKind
	Text string
}

// FramedRows lays out a picture of cols×rows cells: the top border with ✕,
// one row per cell row, and the bottom border with caption, whose display
// width is captionWidth. The frame is at least three cells wide inside, and
// wide enough for the caption.
func FramedRows(cols, rows int, caption string, captionWidth int) [][]Segment {
	inner := max(cols, 3)
	if caption != "" {
		inner = max(inner, captionWidth+2)
	}
	line := func(n int) string { return strings.Repeat("─", max(n, 0)) }
	out := [][]Segment{{
		{SegmentBorder, "╭" + line(inner-2) + " "},
		{SegmentClose, "✕"},
		{SegmentBorder, " ─╮"},
	}}
	for r := range rows {
		out = append(out, []Segment{
			{SegmentBorder, "│ "},
			{SegmentCells, PlaceholderRow(r, cols)},
			{SegmentBorder, strings.Repeat(" ", inner-cols) + " │"},
		})
	}
	if caption == "" {
		return append(out, []Segment{{SegmentBorder, "╰" + line(inner+2) + "╯"}})
	}
	return append(out, []Segment{
		{SegmentBorder, "╰" + line(inner+2-captionWidth-3) + " "},
		{SegmentCaption, caption},
		{SegmentBorder, " ─╯"},
	})
}

// PlaceholderRow is row r of a picture cols cells wide: each cell is the
// Kitty placeholder with diacritics naming its row and column.
func PlaceholderRow(r, cols int) string {
	var b strings.Builder
	for c := range cols {
		b.WriteRune(kitty.Placeholder)
		b.WriteRune(kitty.Diacritic(r))
		b.WriteRune(kitty.Diacritic(c))
	}
	return b.String()
}

// RecreateNotice is the host controller's verified remedy for a legacy chat server.
type RecreateNotice string

func (n RecreateNotice) Error() string { return string(n) }
