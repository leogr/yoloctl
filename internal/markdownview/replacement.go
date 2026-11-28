package markdownview

import (
	"slices"
	"strings"

	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// Replacement is an ordered, nonoverlapping display range supplied by the
// caller, with endpoints aligned to piece boundaries. Its original bytes
// remain the whole-region copy/source value. An Atomic replacement in a
// table cell takes exactly its original's display width, and the table is
// measured on the original: its layout does not depend on the replacement.
type Replacement struct {
	Start, End int
	Text       string
	Style      spaceview.Style
	Act        Action
	Atomic     bool
}

// ApplyReplacements owns only byte/geometry updates. Choosing a preview,
// excluding table cells and resolving an action remain caller decisions.
func ApplyReplacements(base []DisplayLine, replacements [][]Replacement) []DisplayLine {
	out := make([]DisplayLine, len(base))
	for n, dl := range base {
		out[n] = dl
		if n >= len(replacements) || len(replacements[n]) == 0 {
			continue
		}
		var text strings.Builder
		var pieces []Piece
		var subs []TextSub
		// moved maps an offset of the original line to the new one: a
		// replacement moves what follows it, not what it starts at. Every
		// replacement is compared with the original offset.
		moved := func(o int) int {
			shift := 0
			for _, r := range replacements[n] {
				if r.End <= o && r.End > r.Start || r.End == r.Start && r.End < o {
					shift += len(r.Text) - (r.End - r.Start)
				}
			}
			return o + shift
		}
		// copyAt maps an offset of this line to its copy text, where an
		// earlier pass's ranges (dl.Subs) copy their own text.
		copyAt := func(o int) int {
			c := o
			for _, sub := range dl.Subs {
				if sub.End <= o {
					c += len(sub.Copy) - (sub.End - sub.Start)
				}
			}
			return c
		}
		at := 0
		for _, replacement := range replacements[n] {
			from, to := replacement.Start, replacement.End
			shift := text.Len() - at
			for _, p := range dl.Pieces {
				if p.Start >= at && p.End <= from {
					p.Start, p.End = p.Start+shift, p.End+shift
					pieces = append(pieces, p)
				}
			}
			text.WriteString(dl.Text[at:from])
			start := text.Len()
			text.WriteString(replacement.Text)
			pieces = append(pieces, Piece{Start: start, End: text.Len(), Style: replacement.Style, Act: replacement.Act})
			subs = append(subs, TextSub{Start: start, End: text.Len(), Base: copyAt(from), Copy: dl.Text[from:to], Atomic: replacement.Atomic})
			at = to
		}
		shift := text.Len() - at
		for _, p := range dl.Pieces {
			if p.Start >= at {
				p.Start, p.End = p.Start+shift, p.End+shift
				pieces = append(pieces, p)
			}
		}
		text.WriteString(dl.Text[at:])
		// An earlier pass's ranges that no replacement covers stay, moved
		// with the text, so a line keeps every range's copy (a file chip's
		// label beside an expanded message reference).
		for _, sub := range dl.Subs {
			covered := false
			for _, r := range replacements[n] {
				if sub.Start < r.End && r.Start < sub.End {
					covered = true
				}
			}
			if !covered {
				// Text inserted at the range's own start goes before it, so
				// the range moves past that insertion too.
				shift := 0
				for _, r := range replacements[n] {
					if r.End > r.Start && r.End <= sub.Start || r.End == r.Start && r.Start <= sub.Start {
						shift += len(r.Text) - (r.End - r.Start)
					}
				}
				sub.Start += shift
				sub.End += shift
				subs = append(subs, sub)
			}
		}
		// A defined order: by start, a range that ends first (an empty one)
		// first, and ranges at the same place by where their copy goes, so
		// the source map and copy walk them in order.
		slices.SortStableFunc(subs, func(a, b TextSub) int {
			if a.Start != b.Start {
				return a.Start - b.Start
			}
			if a.End != b.End {
				return a.End - b.End
			}
			return a.Base - b.Base
		})
		out[n].Text, out[n].Pieces, out[n].Subs = text.String(), pieces, subs
		// A table row's cell ranges and forced breaks follow the text. The
		// parsed row is cached, so these are new slices.
		if dl.Cells != nil {
			out[n].Cells = make([][2]int, len(dl.Cells))
			for c, cr := range dl.Cells {
				out[n].Cells[c] = [2]int{moved(cr[0]), moved(cr[1])}
			}
		}
		if dl.Breaks != nil {
			out[n].Breaks = make([]int, len(dl.Breaks))
			for k, b := range dl.Breaks {
				out[n].Breaks[k] = moved(b)
			}
		}
	}
	return out
}
