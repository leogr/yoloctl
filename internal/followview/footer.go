package followview

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/leogr/yoloctl/internal/markdownview"
)

// escClears is the copy notice's last part. It is offered only while there
// is a highlight for Esc to clear (escClearsHighlight).
const escClears = "Esc clears the highlight"

// escClearsHighlight reports whether Esc now clears a highlight: selected is
// View's nonempty selection (a click leaves equal ends, which is none), and
// no focused control or diagram takes Esc first.
func (m *Model) escClearsHighlight(selected bool) bool {
	if !selected || m.chipFocus.Kind != markdownview.IntentNone {
		return false
	}
	_, diagram := m.diagramPosition[m.diagramPan.ID]
	return m.diagramPan.ID == "" || !diagram || m.pasting || m.source // diagramKey's condition
}

// footerSegment is one piece of the footer after the byte range and mode.
// Only a segment that may shorten is cut, with "…", to the room left;
// nothing follows it then.
type footerSegment struct {
	text    string
	shorten bool
}

// footer is the status row: the byte range and the mode first, which only the
// pane's edge cuts, then whole segments in a fixed order up to the first that
// does not fit. The order: the mark of a hint with no row left; the notice,
// whose first part alone may shorten; the pointer's or the focused control's
// action, then its destination; f/End while it would change the mode; the
// format; then the keys. state is the mode; action and dest come from the
// hint, cut says the hint has no row, and selected that text is highlighted.
func (m *Model) footer(state, action, dest string, cut, selected bool) string {
	head := fmt.Sprintf("bytes %d–%d/%d · %s", m.snapshot.Start, m.snapshot.End, m.snapshot.Size, state)
	if m.snapshot.Key == "" {
		head = "Loading · " + head
	}
	var segs []footerSegment
	if cut {
		segs = append(segs, footerSegment{text: "▤ …"})
	}
	if m.notice != "" {
		for i, part := range strings.Split(m.notice, " · ") {
			if part == escClears && !m.escClearsHighlight(selected) {
				continue
			}
			segs = append(segs, footerSegment{text: part, shorten: i == 0})
		}
	}
	if action != "" {
		segs = append(segs, footerSegment{text: action})
		if dest != "" {
			segs = append(segs, footerSegment{text: dest})
		}
	}
	if state == "reading" || state == "loading start" {
		segs = append(segs, footerSegment{text: "f/End follow"})
	}
	format := "text"
	switch {
	case m.snapshot.Large:
		format = "plain 1 MiB window"
	case m.view != nil && m.view.markdown && m.source:
		format = "Markdown source"
	case m.view != nil && m.view.markdown:
		format = "Markdown"
	}
	segs = append(segs, footerSegment{text: format}, footerSegment{text: "q quit"})
	if !m.snapshot.Large {
		segs = append(segs, footerSegment{text: "Ctrl+S source"})
	}
	if m.view != nil && len(m.view.controls) > 0 && !m.source {
		segs = append(segs, footerSegment{text: "w expand/collapse"})
	}
	segs = append(segs, footerSegment{text: "y copy"}, footerSegment{text: "r refresh"})
	return fitFooter(m.method, m.width, head, segs)
}

// fitFooter joins head and the segments with " · " within width cells,
// measured with wm. It stops at the first segment that does not fit whole; a
// segment that may shorten takes the room left instead, ending with "…",
// unless not even the separator and "…" fit.
func fitFooter(wm ansi.Method, width int, head string, segs []footerSegment) string {
	const sep, ellipsis = " · ", "…"
	var b strings.Builder
	b.WriteString(head)
	used := wm.StringWidth(head)
	sepWidth := wm.StringWidth(sep)
	for _, s := range segs {
		text := strings.ReplaceAll(s.text, "\n", " ")
		if w := wm.StringWidth(text); used+sepWidth+w <= width {
			b.WriteString(sep + text)
			used += sepWidth + w
			continue
		}
		if room := width - used - sepWidth; s.shorten && room >= wm.StringWidth(ellipsis) {
			b.WriteString(sep + markdownview.Truncate(wm, text, room, ellipsis))
		}
		break
	}
	return b.String()
}
