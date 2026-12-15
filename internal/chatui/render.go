package chatui

import (
	"fmt"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/chatimage"
	"github.com/leogr/yoloctl/internal/hostintegration"
	"github.com/leogr/yoloctl/internal/markdownview"
)

// draftRow is one wrapped composer row: its draft bytes [start, end), the
// cells it shows as text and chip parts, and the cursor stops on it with
// their columns, shared by rendering, vertical movement and clicks.
type draftRow struct {
	text       string
	start, end int
	parts      []draftPart
	stops      []draftStop
}

// draftPart is a run of draft text, or a collapsed paste's chip when fold is
// a fold index (otherwise -1). col is its first cell.
type draftPart struct {
	text      string
	fold, col int
}

type draftStop struct{ offset, col int }

// stopAt is the last cursor stop on the row at or before cell col.
func (r draftRow) stopAt(col int) int {
	at := r.start
	for _, s := range r.stops {
		if s.col > col {
			break
		}
		at = s.offset
	}
	return at
}

// chipLabel is a collapsed paste's or an image's chip, shortened to fit
// width cells.
func chipLabel(wm ansi.Method, f fold, text string, width int) string {
	if f.img != nil {
		return fitLabel(wm, []string{imageLabel(f.n), "[…]"}, width)
	}
	body := text[f.start:f.end]
	lines := strings.Count(body, "\n")
	if !strings.HasSuffix(body, "\n") {
		lines++
	}
	unit := "lines"
	if lines == 1 {
		unit = "line"
	}
	labels := []string{
		fmt.Sprintf("[Pasted #%d · %d %s · %s]", f.n, lines, unit, byteCount(len(body))),
		fmt.Sprintf("[Pasted #%d · %d %s]", f.n, lines, unit),
		fmt.Sprintf("[Pasted #%d]", f.n),
		"[…]",
	}
	return fitLabel(wm, labels, width)
}

// fitLabel is the first label that fits width cells.
func fitLabel(wm ansi.Method, labels []string, width int) string {
	for _, label := range labels {
		if wm.StringWidth(label) <= width {
			return label
		}
	}
	return "…"
}

type viewAnchor struct {
	key          string
	line, offset int
}

// cachedBody keeps a message's display lines (dependent on the width method) and
// their rows at the last width.
type cachedBody struct {
	links  markdownview.LinkPolicy
	images markdownview.ImagePolicy
	// text and rest are the cache key: the drawn text, and the chips,
	// preview ID, Show, chip states and chip width it was drawn with.
	text, rest, me string
	choiceOutcomes []outcomePresentation
	// refs: base holds a message reference, so previews may apply.
	refs bool
	// commandSource is the text command fences are decided on (see body).
	commandSource string
	source        bool
	// base is the lines before reference previews; keys are the previews
	// lines shows (see previewKeys).
	base  []displayLine
	keys  []string
	lines []displayLine
	// proposed are the previews previewKeys chose; keys differ only where
	// a table's previews were dropped to keep its shape (keepTableShapes).
	proposed   []string
	proposedAt string // the width and opened rows they were checked at
	// baseRows are the rows of base at baseWidth with the opened table
	// rows baseOpen: where a cell preview may show.
	baseRows  []bodyRow
	baseWidth int
	baseOpen  string
	width     int
	rows      []bodyRow
	closed    map[int]bool
	// Closed mermaid fences, by occurrence (mermaid.go): source, outcome
	// shown, class when built, and whether an eligible drawing was missing;
	// fenceAt maps display lines to occurrences; drawWidth is the body width
	// the outcomes are for.
	fences     []string
	outcomes   []markdownview.Diagram
	class      []int8
	pending    []bool
	transient  []bool // showing a busy/unavailable/internal answer
	fenceAt    []int
	drawWidth  int
	drawHeight int
	// stale: rebuild at the next layout (dropBody); the old lines stay
	// until then so a reading position can be carried over.
	stale bool
}

func messageKey(msg Message) string {
	if msg.ClientID != "" {
		return "client:" + msg.ClientID
	}
	return "server:" + msg.ID
}

// oneLine neutralizes text for single-row chrome: names, notices, labels.
// An image cell in it (a topic or nick set by a participant) becomes one
// space, as in message bodies: chrome never shows a preview.
func oneLine(s string) string {
	oneLineOnce.Do(func() { oneLineSpaces = strings.NewReplacer("\n", " ", "\t", " ") })
	return oneLineSpaces.Replace(chatimage.NeutralizeText(plain(s)))
}

// oneLineSpaces is built once, at first use, so a command that shows no
// chat never builds it.
var (
	oneLineOnce   sync.Once
	oneLineSpaces *strings.Replacer
)

// draftLayout wraps the draft into composer rows of width cells. A fold is
// one unbreakable chip that moves to the next row rather than splitting. It
// returns the rows and the cursor's row and column.
func draftLayout(wm ansi.Method, text string, folds []fold, cursor, width int) ([]draftRow, int, int) {
	width = max(width, 1)
	var rows []draftRow
	var b strings.Builder
	var row draftRow
	start, offset, col := 0, 0, 0
	part := func(text string, fold int) {
		n := len(row.parts)
		if fold >= 0 || n == 0 || row.parts[n-1].fold >= 0 {
			row.parts = append(row.parts, draftPart{text: text, fold: fold, col: col})
			b.WriteString(text)
			return
		}
		// A plain cell extends the plain part before it, whose bytes end
		// the row so far: its text becomes those bytes, not a new copy.
		from := b.Len() - len(row.parts[n-1].text)
		b.WriteString(text)
		row.parts[n-1].text = b.String()[from:]
	}
	flush := func(end int) {
		row.text, row.start, row.end = b.String(), start, end
		if len(row.parts) > 1 {
			// An earlier part can hold an outgrown buffer of the builder:
			// cut every part from the finished row instead.
			from := 0
			for k := range row.parts {
				n := len(row.parts[k].text)
				row.parts[k].text = row.text[from : from+n]
				from += n
			}
		}
		row.stops = append(row.stops, draftStop{offset: end, col: col})
		rows = append(rows, row)
		b.Reset()
		row, col = draftRow{}, 0
	}
	next := 0 // index of the next fold
	for offset < len(text) {
		for next < len(folds) && folds[next].end <= offset {
			next++
		}
		// A fold whose start fell inside a grapheme still shows as a chip
		// from the first boundary in it.
		if next < len(folds) && folds[next].start <= offset {
			f := folds[next]
			label := chipLabel(wm, f, text, width)
			w := wm.StringWidth(label)
			if col+w > width && col > 0 {
				flush(offset)
				start = offset
			}
			row.stops = append(row.stops, draftStop{offset: offset, col: col})
			part(label, next)
			col += w
			offset, next = f.end, next+1
			continue
		}
		g, w := ansi.FirstGraphemeCluster(text[offset:], wm)
		if g == "\n" {
			flush(offset)
			offset += len(g)
			start = offset
			continue
		}
		if g == "\t" {
			w = 4 - col%4
		} else if ch, n := utf8.DecodeRuneInString(g); n == len(g) && markdownview.IsReorderingControl(ch) {
			w = wm.StringWidth(markdownview.FormatMark)
		}
		if col+w > width && col > 0 {
			flush(offset)
			start = offset
			if g == "\t" {
				w = 4
			}
		}
		shown := g
		if g == "\t" {
			w = min(w, width)
			shown = strings.Repeat(" ", w)
		} else if w > width {
			shown, w = "�", 1
		}
		row.stops = append(row.stops, draftStop{offset: offset, col: col})
		part(shown, -1)
		col += w
		offset += len(g)
	}
	if col == width {
		flush(offset)
		start = offset
	}
	flush(offset) // includes a cursor cell after a full final row
	at, atCol := 0, 0
	for i, r := range rows {
		if cursor < r.start || cursor > r.end {
			continue
		}
		at, atCol = i, 0
		for _, s := range r.stops {
			if s.offset <= cursor {
				atCol = s.col
			}
		}
	}
	return rows, at, min(atCol, width)
}

func (m *Model) messageCode(msg *Message) (string, bool) {
	first, ok := markdownview.FirstCodeBlock(msg.Text)
	if !ok || m.source || first.Nested || first.Text != markdownview.CommandInfo {
		return first.Block, ok
	}
	for _, line := range m.body(msg, max(m.lastTextWidth, 1)).lines {
		if line.Fence != markdownview.FenceOpen {
			continue
		}
		// A rendered command card copies the pinned command, like its button.
		if !line.Nested && line.Text == markdownview.CommandInfo && line.Block != "" {
			return line.Block, true
		}
		break
	}
	return first.Block, true
}

// firstLink is the first valid http(s) URL in a whitespace-separated word of
// text, trimmed as the views trim it, given the text before it on its line.
func firstLink(text string) string {
	notSpace := func(r rune) bool { return !unicode.IsSpace(r) }
	for start := 0; ; {
		skip := strings.IndexFunc(text[start:], notSpace)
		if skip < 0 {
			return ""
		}
		start += skip
		end := strings.IndexFunc(text[start:], unicode.IsSpace)
		if end < 0 {
			end = len(text)
		} else {
			end += start
		}
		word := text[start:end]
		for _, scheme := range []string{"https://", "http://"} {
			if i := strings.Index(word, scheme); i >= 0 {
				at := start + i
				line := strings.LastIndexByte(text[:at], '\n') + 1
				link := markdownview.TrimURL(text[line:at], word[i:])
				if hostintegration.ValidateURL(link) == nil {
					return link
				}
			}
		}
		start = end
	}
}

func (m *Model) moveScroll(delta int) {
	if m.follow {
		m.scroll = max(m.lastRows-m.lastBodyHeight, 0)
	}
	m.scroll = min(max(m.scroll+delta, 0), max(m.lastRows-m.lastBodyHeight, 0))
	// A window's bottom is not the live tail: the reader stays behind the
	// latest, with unread kept, until the window gives way (window.go).
	m.follow = m.win == nil && m.scroll == max(m.lastRows-m.lastBodyHeight, 0)
	m.diagrams.moves++ // a new screen for diagram counts
	m.anchor = nil
	if m.follow {
		m.unread, m.unreadMentions = 0, 0
	}
}

func (m *Model) captureAnchor() {
	if !m.follow && m.anchor == nil && m.scroll < len(m.lastTranscript) {
		row := m.lastTranscript[m.scroll]
		m.anchor = &viewAnchor{key: row.key, line: row.line, offset: row.offset}
	}
}
