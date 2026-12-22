package markdownview

import (
	"slices"
	"sort"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/chatimage"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// Piece styles display text [start, end) of one line.
type Piece struct {
	Start, End int
	Style      spaceview.Style
	Code       bool // inline code: never re-styled as a mention or URL
	Strike     bool
	Auto       bool // an angle autolink: likewise never re-styled
	// Opaque is text that is not plain prose: code, a link's label or
	// echo, an address, a picture caption, escaped punctuation, raw HTML or
	// a decoded entity. A caller decorates nothing inside it.
	Opaque bool
	// Echo is a link's destination shown dimmed after its label.
	Echo bool
	Act  Action
}

// DisplayLine is one logical line as shown: Markdown markers removed,
// bullets and tabs expanded. Its text is exactly what a drag selection
// copies; decorations (quote bars, fence frames) live outside it.
type DisplayLine struct {
	Text   string
	Pieces []Piece
	// BlockIndex numbers the source block this line shows (a paragraph,
	// list item, heading, quote paragraph, table or fence), from 1 in
	// source order; 0 on a line that shows no block's content.
	BlockIndex int
	// Heading is a heading line's level, 1 to 6 (0 on other lines).
	Heading int
	Quote   bool // quote bars precede every wrapped row
	// QuoteIndent is the blank columns before the quote bars: the content
	// column of the list items around a quote. Indent is the blank columns
	// after them before a code card, table or rule: the content column of
	// the list items around that block inside its quote. Prose carries its
	// own indentation in Text.
	QuoteIndent int
	Indent      int
	// QuoteDepth is a quote line's number of levels, one bar each (0
	// outside a quote).
	QuoteDepth int
	Decor      bool // a fence frame or table rule: shown, never copied
	Code       bool // fenced code: hard-wrapped inside its block's card
	Fence      FenceFrame
	// Nested is set on a fence opener inside a list item or quote.
	Nested bool
	// Command marks a command card's added rows (the command as typed and
	// its chip): decoration that wraps at the width instead of being cut,
	// and keeps its chip's action.
	Command bool
	// Card is the Watch of the command card this line belongs to (its fence
	// rows and its added rows; "" elsewhere): a view reports the cards it
	// shows by it.
	Card string
	// block is a fence opener's code, its source lines as its copy button
	// copies them ("" for an empty block, which shows no button).
	Block string
	// table is set on the rows and the rule of a rendered table; cells are
	// the byte ranges of a row's cell texts in text (nil on the rule).
	Table *TableInfo
	Cells [][2]int
	// Breaks are a table row's forced line breaks: offsets in Text of the
	// space a cell's <br> is shown as.
	Breaks []int
	// Subs record caller-supplied display replacements.
	Subs []TextSub
	// List is set on a list item's line (see ListItem).
	List ListItem
	// Rule is a horizontal rule (a Decor line without text): bodyRows draws
	// a thin line across the text width.
	Rule       bool
	TableLimit bool // rejected structural table: explain before literal text
	// Hidden is a line the view does not show (a setext underline, a
	// comment): it keeps its place and LineSource so indexes stay aligned,
	// is Decor so it is never copied, and gets no row, so it adds no blank
	// row and cannot be selected.
	Hidden bool
	// Diagram is the fence (1-based) whose drawing this Code line is a row
	// of, 0 otherwise.
	Diagram int
	// DiagramID identifies a scrollable drawing or its controls.
	DiagramID      string
	DiagramTileRow int // one-based for image cells, zero for ordinary rows
	DiagramCopy    string
}

// drawDiagram replaces the code lines of the fence opened at out[opener]
// with its drawing rows. Each row maps to the fence's whole content as one
// unit: a Quote that covers the drawing from its first row's start to its
// last row's end quotes the exact fence; anything partial is inexact.
func drawDiagram(out []DisplayLine, opener, fence int, diagram Diagram, theme spaceview.Theme, srcs *[]LineSource, openerSrcs, closerAt int) []DisplayLine {
	out = out[:opener+1]
	start, end := closerAt, closerAt
	if srcs != nil {
		*srcs = (*srcs)[:openerSrcs]
		start = (*srcs)[openerSrcs-1].End + 1
		end = max(start, closerAt-1)
	}
	style := spaceview.Style{FG: theme.Text, BG: CodeCard(theme)}
	for k, row := range diagram.Lines {
		display := DisplayLine{Text: row, Code: true, Diagram: fence, DiagramID: diagram.Controls.ID, Pieces: []Piece{{End: len(row), Style: style}}}
		if id := diagram.Image.ID; id != 0 {
			display.DiagramTileRow = k + 1
			display.Pieces[0].Style.FG = spaceview.RGB(uint8(id>>16), uint8(id>>8), uint8(id))
			if k == 0 {
				display.DiagramCopy = chatimage.DiagramChip(out[opener].Block)
			}
		}
		out = append(out, display)
		if srcs != nil {
			m := &SourceMap{Units: [][2]int{{start, end}}, Lo: start, Hi: end, At: make([]int, len(row))}
			for i := range m.At {
				m.At[i] = -1
			}
			*srcs = append(*srcs, LineSource{Start: start, End: end, Src: m, Fence: fence, DiagramFirst: k == 0 && !diagram.Clipped, DiagramLast: k == len(diagram.Lines)-1 && !diagram.Clipped, Diagram: true, DiagramClipped: diagram.Clipped})
		}
	}
	return out
}

// TableInfo is shared by the display lines of one rendered table: what
// bodyRows needs to fit its columns to the view.
type TableInfo struct {
	Align        []byte
	Natural      []int // widest cell per column: the aligned layout
	Floor        []int // narrowest a wrapped column may get
	WordFloor    []int // longest table-only unbreakable run
	CompactFloor []int // widest grapheme plus an ellipsis, capped by natural
	Source       int   // source bytes, for the wrapped layout's budget
	Unpadded     bool  // aligned representation exceeded the same byte budget
	// Breaks is set when a cell holds a <br>: the table always goes through
	// the fit, so its rows can be several lines high.
	Breaks bool
	// spaceBefore and spaceAfter ask bodyRows for an empty row between the
	// table and a neighbouring source line that is not blank. They are
	// display rows only: no logical line, source map or copied byte.
	SpaceBefore, SpaceAfter bool
}

// FenceFrame marks the decor line of a fence: the opener shows the info
// string (the language) as the card's label row, the closer its bottom
// padding row.
type FenceFrame int

const (
	FenceNone FenceFrame = iota
	FenceOpen
	FenceClose
)

// copyText returns the copyable bytes of text[lo:hi]: exactly what is
// shown with generated format markers omitted. A preview it covers whole
// is its reference token.
func (dl DisplayLine) CopyText(lo, hi int) string {
	if dl.DiagramTileRow > 0 {
		if lo < hi {
			return dl.DiagramCopy
		}
		return ""
	}
	var b strings.Builder
	pieces := dl.Pieces
	if !strings.Contains(dl.Text[lo:hi], FormatMark) {
		pieces = nil
	}
	write := func(from, to int) {
		for len(pieces) > 0 && pieces[0].Start < to {
			p := pieces[0]
			pieces = pieces[1:]
			if p.Act.Kind == IntentFormatMark && p.Start >= from && p.End <= to {
				b.WriteString(dl.Text[from:p.Start])
				from = p.End
			}
		}
		b.WriteString(dl.Text[from:to])
	}
	at := lo
	for _, s := range dl.Subs {
		if s.Start >= lo && s.End <= hi {
			write(at, s.Start)
			b.WriteString(s.Copy)
			at = s.End
		}
	}
	write(at, hi)
	return b.String()
}

// BodyRow is one wrapped row of a display line. A row of a wrapped table
// shows cell fragments that are not contiguous in the line: frags lists
// them, and [start, end) only bounds them.
type BodyRow struct {
	Line, Start, End int
	Runs             []Run
	Decor            bool
	Closed           bool // compact row: full cells remain available to logical copy
	Frags            [][2]int
}

// CodeCard is the background of code: a fenced block's card, as wide as the
// text beside its container's gutter, and every code span (leogr,
// 2026-12-15).
func CodeCard(t spaceview.Theme) spaceview.Color { return t.Code }

// maxBodyRows bounds the rows one message can occupy; the original text
// stays available to explicit copy.
const MaxBodyRows = 16384

// sourceLines is source mode: every line as it is written, TABs shown as
// spaces, decorated by the caller and mapped byte for byte. Plain(text) is
// read; no Markdown applies.
func sourceLines(wm ansi.Method, text string, theme spaceview.Theme, decorate Decorator, srcs *[]LineSource) []DisplayLine {
	var out []DisplayLine
	at := 0
	for _, line := range strings.Split(Plain(text), "\n") {
		var tabs *SourceMap
		if srcs != nil {
			tabs = &SourceMap{Hi: len(line)}
		}
		dl := DisplayLine{Text: ExpandTabsMap(wm, line, tabs)}
		dl.Pieces = decorateTokens(dl.Text, []Piece{{End: len(dl.Text), Style: spaceview.Style{FG: theme.Text}}}, theme, decorate, false)
		out = append(out, dl)
		if srcs != nil {
			lead := &SourceMap{Hi: len(line)}
			lead.Add(line, line, 0, len(line))
			m := tabs.Then(lead).Shift(at)
			m.Lo = at
			*srcs = append(*srcs, LineSource{Start: at, End: at + len(line), Src: m})
		}
		at += len(line) + 1
	}
	return out
}

// quoteMarkers strips a quote line's markers: up to 3 columns of
// indentation, then each '>' with one optional space after it, a further
// level's '>' allowed after up to 3 more spaces. It returns the number of
// levels (0 when line is no quote) and the text after them.
func quoteMarkers(line string) (int, string) {
	return quoteMarkersUpTo(line, 0)
}

// A limit greater than zero keeps any further markers in the content.
func quoteMarkersUpTo(line string, limit int) (int, string) {
	col, i := 0, 0
	for ; i < len(line) && (line[i] == ' ' || line[i] == '\t'); i++ {
		if line[i] == '\t' {
			col += 4 - col%4
		} else {
			col++
		}
	}
	if col > 3 || i == len(line) || line[i] != '>' {
		return 0, line
	}
	depth := 0
	for i < len(line) && line[i] == '>' {
		depth++
		i++
		if i < len(line) && line[i] == ' ' {
			i++
		}
		if depth == limit {
			break
		}
		next := i
		for next < len(line) && next-i < 3 && line[next] == ' ' {
			next++
		}
		if next < len(line) && line[next] == '>' {
			i = next
		}
	}
	return depth, line[i:]
}

// tableCell renders one table cell's text: inline Markdown and the inline
// tags of C1, a <br> shown as one space recorded as a forced break.
func tableCell(text string, st spaceview.Style, theme spaceview.Theme, links LinkPolicy, images ImagePolicy, record *gmRecord) struct {
	text   string
	pieces []Piece
	breaks []int
} {
	var out struct {
		text   string
		pieces []Piece
		breaks []int
	}
	strip := stripTags(text)
	text, spaced := strip.inlineText()
	var m *SourceMap
	out.text, out.pieces, m = gmInlineText(text, st, theme, links, images, record)
	if strip.tags {
		styles := make([]tagStyle, len(strip.styles))
		for i, ts := range strip.styles {
			ts.start += spacesBefore(strip.breaks, ts.start, true)
			ts.end += spacesBefore(strip.breaks, ts.end, false)
			styles[i] = ts
		}
		out.pieces = styleTags(out.pieces, m, styles, theme)
		// segments cuts each break's byte out of the text, so a break is
		// made only on its own space: the shown byte copied from it. A link
		// shown by its label alone maps the label as one unit, so a <br>
		// inside it has no such byte and stays a space in the label.
		for _, k := range spaced {
			if at := displayAt(m, k); at < len(m.At) && m.At[at] == k {
				out.breaks = append(out.breaks, at)
			}
		}
	}
	return out
}

// spacesBefore counts the break spaces inserted before stripped offset o: at
// a break exactly there, before it for a range start and not for an end.
func spacesBefore(breaks []int, o int, start bool) int {
	n := 0
	for _, k := range breaks {
		if k < o || start && k == o {
			n++
		}
	}
	return n
}

// segments splits text at its forced breaks, leaving out each break's space.
func segments(text string, breaks []int) [][2]int {
	var out [][2]int
	from := 0
	for _, k := range breaks {
		out = append(out, [2]int{from, k})
		from = k + 1
	}
	return append(out, [2]int{from, len(text)})
}

// cellBreaks are a row's forced breaks inside cell cr, relative to its start.
func cellBreaks(breaks []int, cr [2]int) []int {
	var out []int
	for _, k := range breaks {
		if k >= cr[0] && k < cr[1] {
			out = append(out, k-cr[0])
		}
	}
	return out
}

// splitAtBreaks splits a display line at the display offsets of its <br>
// tags. Each part keeps the line's quote and heading style; only the first
// is the list item. Each part has its own LineSource over its part of the
// source, the tag's bytes a hidden unit at the end of the part before it.
func splitAtBreaks(dl DisplayLine, ls LineSource, breaks []int, mapped bool) ([]DisplayLine, []LineSource) {
	if len(breaks) == 0 {
		if !mapped {
			return []DisplayLine{dl}, nil
		}
		return []DisplayLine{dl}, []LineSource{ls}
	}
	var parts []DisplayLine
	var srcs []LineSource
	bounds := append(append([]int{0}, breaks...), len(dl.Text))
	for k := 0; k+1 < len(bounds); k++ {
		a, b := bounds[k], bounds[k+1]
		part := dl
		part.Text = dl.Text[a:b]
		part.Pieces = nil
		for _, p := range dl.Pieces {
			empty := p.Start == p.End && p.Start >= a && p.Start <= b
			if (p.End <= a || p.Start >= b) && !empty {
				continue
			}
			p.Start, p.End = max(p.Start, a)-a, min(p.End, b)-a
			part.Pieces = append(part.Pieces, p)
		}
		if len(part.Pieces) == 0 && len(dl.Pieces) > 0 {
			part.Pieces = []Piece{{Style: dl.Pieces[0].Style}}
		}
		part.Subs = nil
		if k > 0 {
			part.List = ListItem{}
		}
		parts = append(parts, part)
		if !mapped {
			continue
		}
		m := ls.Src
		sub := &SourceMap{At: append([]int(nil), m.At[a:b]...), Units: m.Units, Lo: m.Lo, Hi: m.Hi}
		if k > 0 {
			sub.Lo = m.After(a)
		}
		if k+2 < len(bounds) {
			sub.Hi = m.After(b)
		}
		srcs = append(srcs, LineSource{Start: sub.Lo, End: sub.Hi, Src: sub, Fence: ls.Fence, ListIndent: max(min(ls.ListIndent-a, b-a), 0)})
	}
	return parts, srcs
}

// commentLine is a line of a comment block: hidden, unless it is the last
// line and text follows its "-->", which is shown literally (no inline
// Markdown, no tags). The hidden comment is a unit before that text.
func commentLine(wm ansi.Method, line string, first, last bool, at int, theme spaceview.Theme, srcs *[]LineSource) DisplayLine {
	suffix, from := "", len(line)
	if last {
		// The block closes at the first "-->" after its opener: on the
		// opening line after its "<!--", on a later line from its start.
		start := 0
		if first {
			_, text := indentCols(line)
			start = text + len("<!--")
		}
		from = start + strings.Index(line[start:], "-->") + 3
		for from < len(line) && (line[from] == ' ' || line[from] == '\t') {
			from++ // whitespace after the comment is not shown
		}
		suffix = line[from:]
	}
	if strings.TrimSpace(suffix) == "" {
		if srcs != nil {
			*srcs = append(*srcs, LineSource{Start: at, End: at + len(line)})
		}
		return DisplayLine{Decor: true, Hidden: true, Pieces: []Piece{{Style: spaceview.Style{FG: theme.Text}}}}
	}
	var tabs, lead *SourceMap
	if srcs != nil {
		tabs = &SourceMap{Hi: len(suffix)}
		lead = &SourceMap{Hi: len(line)}
		lead.Add(suffix, line, from, len(line))
	}
	dl := DisplayLine{Text: ExpandTabsMap(wm, suffix, tabs)}
	dl.Pieces = []Piece{{End: len(dl.Text), Style: spaceview.Style{FG: theme.Text}}}
	if srcs != nil {
		*srcs = append(*srcs, LineSource{Start: at, End: at + len(line), Src: tabs.Then(lead).Shift(at)})
	}
	return dl
}

// HeadingColor is the text colour of a heading of level n (1–6), shown bold
// at the terminal's cell size: the accent for level 1, body text for level 2,
// the softer label colour for level 3; levels 4–6 keep the accent.
func HeadingColor(theme spaceview.Theme, n int) spaceview.Color {
	switch n {
	case 2:
		return theme.Text
	case 3:
		return theme.Label
	}
	return theme.Brand
}

// linked reports whether a Markdown link already targets part of
// [start, end): a reference never replaces its destination.
func Linked(pieces []Piece, start, end int) bool {
	for _, p := range pieces {
		if (p.Act.Kind == IntentURL || p.Act.Kind == IntentLocalFile || p.Act.Kind == IntentNone && p.Act.Value != "") && p.Start < end && p.End > start {
			return true
		}
	}
	return false
}

// overlay applies f to the parts of pieces inside [start, end), splitting
// pieces at the boundaries. Ranges touching inline code or an angle
// autolink stay unchanged.
func Overlay(pieces []Piece, start, end int, f func(Piece) Piece) []Piece {
	for _, p := range pieces {
		if (p.Code || p.Auto || p.Opaque) && p.Start < end && p.End > start {
			return pieces
		}
	}
	var out []Piece
	for _, p := range pieces {
		if p.End <= start || p.Start >= end {
			out = append(out, p)
			continue
		}
		if p.Start < start {
			left := p
			left.End = start
			out = append(out, left)
		}
		mid := p
		mid.Start, mid.End = max(p.Start, start), min(p.End, end)
		out = append(out, f(mid))
		if p.End > end {
			right := p
			right.Start = end
			out = append(out, right)
		}
	}
	return out
}

// bodyRows wraps display lines into rows at most width cells wide. A table
// that borders a non-blank line gets an empty decor row on that side, once
// per table whatever its layout. A spacer belongs to the logical line it
// borders on the far side (the table's first line before it, the line after
// the table after it), so a press on one selects from that line's start.
// Muted table dividers sit between logical body rows, after wrapped fragments.
// Every added row counts toward maxBodyRows: the row that reaches it is
// followed only by the limit notice.
func bodyRows(wm ansi.Method, lines []DisplayLine, width int, theme spaceview.Theme, limited *bool, options LayoutOptions, refused *[]TableRowID) []BodyRow {
	rowLimit := MaxBodyRows
	if options.UnlimitedRows {
		rowLimit = int(^uint(0) >> 1)
	}
	var rows []BodyRow
	cards := CodeCards(lines, width)
	tableIndex := -1
	var fitted [][]BodyRow // the current table's rows, nil when it renders as text
	var rowRule []Run      // shared decorative divider between logical body rows
	first := 0
	limit := func(n, at int) []BodyRow {
		if limited != nil {
			*limited = true
		}
		return append(rows, BodyRow{Line: n, Start: at, End: at, Decor: true, Runs: []Run{Deco("[display row limit; Copy message retains the entire original]", spaceview.Style{FG: theme.Bad})}})
	}
	for n, dl := range lines {
		if dl.Hidden {
			continue
		}
		before, bars, after := gutterColumns(dl, width)
		gutter := before + bars + after
		contentWidth := width - gutter
		var bar Run
		if gutter > 0 {
			text := strings.Repeat("│ ", bars/2)
			if bars == 1 {
				text = "│"
			}
			bar = Deco(strings.Repeat(" ", before)+text+strings.Repeat(" ", after), spaceview.Style{FG: theme.Frame})
		}
		appendRow := func(row BodyRow) {
			if gutter > 0 {
				row.Runs = append([]Run{bar}, row.Runs...)
			}
			rows = append(rows, row)
		}
		tbl := dl.Table
		if dl.TableLimit {
			appendRow(tableNotice(wm, n, contentWidth, theme, "Table over the display limit; showing its text."))
			if len(rows) >= rowLimit {
				return limit(n, 0)
			}
		}
		if tbl != nil && (n == 0 || lines[n-1].Table != tbl) {
			tableIndex++
			if tbl.SpaceBefore {
				appendRow(BodyRow{Line: n, Decor: true})
				if len(rows) >= rowLimit {
					return limit(n, 0)
				}
			}
			after := 0
			if tbl.SpaceAfter {
				after = 1 // the spacer after the table needs a row too
			}
			var reason TableFitReason
			var denied []TableRowID
			fitted, reason, denied = fitTableInView(wm, lines[n:], n, tableIndex, contentWidth, rowLimit-len(rows)-after, theme, options)
			*refused = append(*refused, denied...)

			first = n
			if reason != TableFits && reason != TableLaidOut {
				fitted = labelledTable(wm, lines[n:], n, contentWidth, rowLimit-len(rows)-after, theme, reason)
				if fitted == nil {
					appendRow(tableNotice(wm, n, contentWidth, theme, "Table over the display limit; showing its text."))
					if len(rows) >= rowLimit {
						return limit(n, 0)
					}
				}
			}
			rowRule = nil
			if (reason == TableFits || reason == TableLaidOut) && n+1 < len(lines) && lines[n+1].Table == tbl && lines[n+1].Decor {
				rule := lines[n+1].Text
				if fitted != nil {
					rule = ""
					for _, run := range fitted[1][0].Runs {
						rule += run.Text
					}
				}
				rowRule = TableRowRule(wm, rule, contentWidth, theme)
			}
		}
		if tbl != nil && rowRule != nil && n > first+2 && dl.Cells != nil {
			appendRow(BodyRow{Line: n, Decor: true, Runs: rowRule})
			if len(rows) >= rowLimit {
				return limit(n, 0)
			}
		}
		var prefix, suffix []Run
		textWidth := contentWidth
		if cards[n] > 0 {
			// Every row of a fenced block, frames included, fills its card.
			bg := spaceview.Style{BG: CodeCard(theme)}
			pad := CardPad(contentWidth)
			textWidth = max(cards[n]-2*pad, 1)
			prefix = []Run{Deco(strings.Repeat(" ", pad), bg)}
			suffix = []Run{Deco("", bg)}
		}
		switch {
		case tbl != nil && fitted != nil:
			for _, row := range fitted[n-first] {
				appendRow(row)
			}
		case dl.Command || dl.Fence == FenceNone && dl.Decor && dl.DiagramID != "":
			// Wrapped, never cut; not copyable text; the chip keeps its action.
			for _, r := range WrapRanges(wm, dl.Text, textWidth, true) {
				runs := CloneRuns(prefix)
				for _, p := range dl.Pieces {
					if s, e := max(p.Start, r[0]), min(p.End, r[1]); s < e {
						runs = append(runs, Run{Text: dl.Text[s:e], Style: p.Style, Act: p.Act})
					}
				}
				appendRow(BodyRow{Line: n, Runs: PadCard(wm, append(runs, suffix...), cards[n]), Decor: true})
				if len(rows) >= rowLimit {
					return limit(n, 0)
				}
			}
		case dl.Decor:
			text := dl.Text
			if dl.Fence != FenceNone {
				text = Truncate(wm, text, textWidth, "…")
			}
			if dl.Rule {
				text = strings.Repeat("─", textWidth)
			}
			runs := append(CloneRuns(prefix), formatLabelRuns(dl, text)...)
			if button := CopyButtonRuns(wm, dl, textWidth, theme); button != nil {
				runs = append(CloneRuns(prefix), button...)
			}
			runs = append(runs, suffix...)
			appendRow(BodyRow{Line: n, Runs: PadCard(wm, runs, cards[n]), Decor: true})
			if len(rows) >= rowLimit {
				return limit(n, 0)
			}
		default:
			ranges, pad, hang, ok := listRanges(wm, dl, textWidth)
			if !ok {
				ranges = WrapRanges(wm, dl.Text, textWidth, !dl.Code)
			}
			seek := len(ranges) >= minSeekFragments && canSeekPieces(dl.Pieces)
			cursor := 0
			for k, r := range ranges {
				runs := CloneRuns(prefix)
				gutter := hang
				if k == 0 {
					gutter = pad
				}
				if gutter > 0 {
					runs = append(runs, Deco(strings.Repeat(" ", gutter), spaceview.Style{}))
				}
				pieces := dl.Pieces
				if seek {
					pieces = piecesAt(pieces, &cursor, r[0], r[1])
				}
				for _, p := range pieces {
					s, e := max(p.Start, r[0]), min(p.End, r[1])
					if s < e {
						runs = append(runs, Run{Text: dl.Text[s:e], Style: p.Style, Copy: true, Start: s, Act: p.Act, Strike: p.Strike})
					}
				}
				runs = PadCard(wm, append(runs, suffix...), cards[n])
				appendRow(BodyRow{Line: n, Start: r[0], End: r[1], Runs: runs})
				if len(rows) >= rowLimit {
					return limit(n, r[1])
				}
			}
		}
		if tbl != nil && tbl.SpaceAfter && (n+1 == len(lines) || lines[n+1].Table != tbl) {
			appendRow(BodyRow{Line: n + 1, Decor: true})
			if len(rows) >= rowLimit {
				return limit(n+1, 0)
			}
		}
	}
	return rows
}

// Quote bars leave at least one cell for content. At width two the single
// bar gives up its following space.
func quoteColumns(line DisplayLine, width int) int {
	before, bars, after := gutterColumns(line, width)
	return before + bars + after
}

// gutterColumns splits a line's gutter: the list indentation before its
// quote bars, the bars, and the list indentation after them. A view too
// narrow to keep listMinText beside the indentation drops it, as a list
// item's hanging indent does.
func gutterColumns(line DisplayLine, width int) (before, bars, after int) {
	if line.Quote {
		bars = 1
		if width != 2 {
			bars = 2 * min(max(line.QuoteDepth, 1), max(width-1, 0)/2)
		}
	}
	if pad := line.QuoteIndent + line.Indent; pad > 0 && width-bars-pad >= listMinText {
		before, after = line.QuoteIndent, line.Indent
		if !line.Quote {
			before, after = 0, pad
		}
	}
	return before, bars, after
}

// listMinText is the narrowest text column a list item keeps beside its
// gutter; in a narrower view the item wraps from the row start as before.
const listMinText = 8

// listRanges wraps a list item so that its continuation rows align under
// its text: the item's text wraps to the width left beside the marker and
// its Pad, and the first row also holds the indentation and marker. pad is
// the decorative cells before the first row, hang those before the others.
// ok is false for other lines and when the text column would be narrower
// than listMinText.
func listRanges(wm ansi.Method, dl DisplayLine, textWidth int) (ranges [][2]int, pad, hang int, ok bool) {
	li := dl.List
	if li.Content == 0 || li.Content > len(dl.Text) || dl.Code {
		return nil, 0, 0, false
	}
	hang = li.Pad + wm.StringWidth(dl.Text[:li.Content])
	if textWidth-hang < listMinText {
		return nil, 0, 0, false
	}
	ranges = WrapRanges(wm, dl.Text[li.Content:], textWidth-hang, true)
	for k := range ranges {
		ranges[k][0], ranges[k][1] = ranges[k][0]+li.Content, ranges[k][1]+li.Content
	}
	ranges[0][0] = 0
	return ranges, li.Pad, hang, true
}

// CodeCards sizes each fenced block, from its opener through its closer, to
// the full width beside its container's gutter, as GitHub draws one. Other
// lines get 0.
func CodeCards(lines []DisplayLine, width int) []int {
	cards := make([]int, len(lines))
	for n := 0; n < len(lines); {
		if lines[n].Fence != FenceOpen {
			n++
			continue
		}
		contentWidth := width - quoteColumns(lines[n], width)
		end := n + 1
		for end < len(lines) && (lines[end].Code || lines[end].Fence == FenceNone && lines[end].Decor && lines[end].DiagramID != "") {
			end++
		}
		if end < len(lines) && lines[end].Fence == FenceClose {
			end++
		}
		for k := n; k < end; k++ {
			cards[k] = contentWidth
		}
		n = end
	}
	return cards
}

// copyLabel is a fenced block's copy button, right-aligned on its label row.
const CopyLabel = "copy"

// copyGap separates a block's language label from its copy button.
func CopyGap(label string) int {
	if label == "" {
		return 0
	}
	return 2
}

// appendCommandRows adds a command fence's rows after its card: the command
// as it would be typed, when it differs from what the fence says, and the
// chip. Both are shown, never copied as message text.
func appendCommandRows(out []DisplayLine, srcs *[]LineSource, at int, c CommandCard, theme spaceview.Theme) []DisplayLine {
	add := func(dl DisplayLine) {
		out = append(out, dl)
		if srcs != nil {
			*srcs = append(*srcs, LineSource{Start: at, End: at})
		}
	}
	if c.Line != "" {
		text := CommandArrow + c.Line
		add(DisplayLine{Text: text, Decor: true, Command: true, Pieces: []Piece{{End: len(text), Style: spaceview.Style{FG: theme.Dim}, Code: true}}})
	}
	if c.Label != "" && (c.Chip.Kind != IntentNone || c.Chip.Value != "") {
		add(DisplayLine{Text: c.Label, Decor: true, Command: true, Pieces: []Piece{{End: len(c.Label), Style: spaceview.Style{FG: theme.Label}, Act: c.Chip}}})
	}
	if c.Note != "" {
		add(DisplayLine{Text: c.Note, Decor: true, Command: true, Pieces: []Piece{{End: len(c.Note), Style: spaceview.Style{FG: theme.Dim, Italic: true}}}})
	}
	return out
}

func fenceLine(block string) string {
	line, _ := singleLine(block)
	return line
}

// CommandArrow starts the row that shows a command as it would be typed.
const CommandArrow = "↳ "

// copyButtonRuns renders a fence opener with code as its label, truncated
// first, and the copy button flush right within textWidth. It is nil when
// the block is empty or the card is too narrow for the button: the row then
// shows the label alone and Alt+C still copies the first block.
func CopyButtonRuns(wm ansi.Method, dl DisplayLine, textWidth int, theme spaceview.Theme) []Run {
	button := wm.StringWidth(CopyLabel)
	if dl.Fence != FenceOpen || dl.Block == "" || textWidth < button {
		return nil
	}
	label, room := "", textWidth-button-CopyGap(dl.Text)
	if room > 0 {
		label = Truncate(wm, dl.Text, room, "…")
	}
	bg := spaceview.Style{BG: CodeCard(theme)}
	return append(formatLabelRuns(dl, label),
		Deco(strings.Repeat(" ", textWidth-button-wm.StringWidth(label)), bg),
		Run{Text: CopyLabel, Style: spaceview.Style{FG: theme.Label, BG: CodeCard(theme)}, Act: Action{Kind: IntentCopyCode, Value: dl.Block}},
	)
}

// cardPad is a card's padding on each side: one cell, none on views too
// narrow to spare it.
func CardPad(width int) int { return min(width/3, 1) }

// padCard widens a code row's last run, its card padding, so the row
// fills its card exactly; other rows are unchanged.
func PadCard(wm ansi.Method, runs []Run, card int) []Run {
	if gap := card - RunsWidth(wm, runs); card > 0 && gap > 0 {
		runs[len(runs)-1].Text += strings.Repeat(" ", gap)
	}
	return runs
}

// Table bounds. Padding columns to their widest cell can multiply a skewed
// table's size, so a table over these bounds, or whose aligned rendering
// would exceed twice its source plus tableSlack bytes, stays literal text.
// The same budget bounds a table wrapped to the view (see fitTable).
const (
	MaxTableColumns = 32
	MaxTableRows    = 512
	TableSlack      = 4 << 10
	TableFloor      = 4 // cells a wrapped column keeps, if it is that wide
)

// tableLines renders a Markdown table at the start of lines: a header row, a
// delimiter row with the same number of cells, then body rows until a blank
// line or another block (TableRow). Columns align to their widest cell, as the delimiter row
// asks; bodyRows narrows them to a smaller view (see fitTable). The delimiter
// becomes a frame line that is never copied; cells copy as laid out here,
// separators and padding included, whatever the view's width.
// n is the number of source lines the table spans, 0 when lines does not
// start one. A table over its bounds returns no lines but still its span,
// which the caller then shows as text without detecting a table inside it,
// so every line is examined a bounded number of times. Its cells show
// picture references as images classifies them, caption only (cellPictures).
func tableLines(wm ansi.Method, lines []string, theme spaceview.Theme, decorate Decorator, links LinkPolicy, images ImagePolicy, markFormat bool, record *gmRecord) (out []DisplayLine, n int) {
	images = cellPictures(images)
	if len(lines) < 2 {
		return nil, 0
	}
	header, ok := TableCells(lines[0])
	align, delim := TableAlign(lines[1])
	if !ok || !delim || len(align) != len(header) {
		return nil, 0
	}
	n = 2
	for n < len(lines) && TableRow(lines[n]) {
		n++
	}
	if len(header) > MaxTableColumns || n-2 > MaxTableRows {
		return nil, n
	}
	rows := [][]string{header}
	source := len(lines[0]) + len(lines[1]) + 2
	for _, line := range lines[2:n] {
		cells := TableBodyCells(line)
		cells = append(cells, make([]string, max(len(header)-len(cells), 0))...)
		rows, source = append(rows, cells[:len(header)]), source+len(line)+1
	}
	type cell struct {
		text, raw string
		pieces    []Piece
		breaks    []int // forced line breaks: offsets of their spaces in text
	}
	shown := make([][]cell, len(rows))
	widths := make([]int, len(header))
	breaks := false
	for r, cells := range rows {
		st := spaceview.Style{FG: theme.Text, Bold: r == 0}
		for c, raw := range cells {
			cl := tableCell(ExpandTabs(wm, raw), st, theme, links, images, record)
			text := cl.text
			if markFormat {
				text = strings.Map(func(r rune) rune {
					if IsReorderingControl(r) {
						return '⟐'
					}
					return r
				}, text)
			}
			shown[r] = append(shown[r], cell{text, cl.text, cl.pieces, cl.breaks})
			breaks = breaks || len(cl.breaks) > 0
			for _, seg := range segments(text, cl.breaks) {
				widths[c] = max(widths[c], wm.StringWidth(text[seg[0]:seg[1]]))
			}
			if len(cl.breaks) > 0 {
				// Room for the first line and the … of a collapsed row.
				widths[c] = max(widths[c], wm.StringWidth(text[:cl.breaks[0]])+wm.StringWidth("…"))
			}
		}
	}
	// The exact size of the aligned rows and rule, checked before any
	// padding is allocated.
	sep := len(" │ ") * (len(widths) - 1)
	total := len("─┼─") * (len(widths) - 1)
	for _, w := range widths {
		total += w * len("─")
	}
	for _, cells := range shown {
		total += sep
		for c, cl := range cells {
			total += len(cl.text) + widths[c] - wm.StringWidth(cl.text)
		}
	}
	unpadded := total > 2*source+TableSlack
	if unpadded {
		logical := len("─┼─") * (len(widths) - 1)
		for _, cells := range shown {
			logical += sep
			for _, cl := range cells {
				logical += len(cl.text)
			}
		}
		if logical > 2*source+TableSlack {
			return nil, n
		}
	}
	tbl := &TableInfo{Align: align, Natural: widths, Floor: make([]int, len(widths)), WordFloor: make([]int, len(widths)), CompactFloor: make([]int, len(widths)), Source: source, Unpadded: unpadded, Breaks: breaks}
	for c, w := range widths {
		for _, cells := range shown {
			tbl.WordFloor[c] = max(tbl.WordFloor[c], tableRunWidth(wm, cells[c].text))
			tbl.CompactFloor[c] = max(tbl.CompactFloor[c], WidestGrapheme(wm, cells[c].text)+wm.StringWidth("…"))
		}
		tbl.CompactFloor[c] = min(w, tbl.CompactFloor[c])
		// A wrapped column keeps a few cells, and always its widest
		// grapheme, which cannot break.
		tbl.Floor[c] = min(w, TableFloor)
		if w > TableFloor {
			for _, cells := range shown {
				tbl.Floor[c] = max(tbl.Floor[c], WidestGrapheme(wm, cells[c].text))
			}
		}
	}
	frame := spaceview.Style{FG: theme.Frame}
	for r, cells := range shown {
		dl := DisplayLine{Table: tbl, Cells: make([][2]int, len(cells))}
		var b strings.Builder
		add := func(text string, sp Span) {
			start := b.Len()
			b.WriteString(text)
			if text != "" {
				dl.Pieces = append(dl.Pieces, Piece{Start: start + sp.Start, End: start + sp.End, Style: sp.Style, Code: sp.Code, Strike: sp.Strike})
			}
		}
		for c, cl := range cells {
			if c > 0 {
				add(" │ ", Span{End: len(" │ "), Style: frame})
			}
			// A cell with forced breaks is wider than its column's natural
			// (widest segment) width; such a table is always fitted.
			gap := max(widths[c]-wm.StringWidth(cl.text), 0)
			if unpadded {
				gap = 0
			}
			left := 0
			switch align[c] {
			case 'r':
				left = gap
			case 'c':
				left = gap / 2
			}
			add(strings.Repeat(" ", left), Span{End: left, Style: spaceview.Style{FG: theme.Text}})
			start := b.Len()
			b.WriteString(cl.raw)
			dl.Cells[c] = [2]int{start, b.Len()}
			for _, p := range cl.pieces {
				p.Start, p.End = start+p.Start, start+p.End
				dl.Pieces = append(dl.Pieces, p)
			}
			for _, k := range cl.breaks {
				dl.Breaks = append(dl.Breaks, start+k)
			}
			add(strings.Repeat(" ", gap-left), Span{End: gap - left, Style: spaceview.Style{FG: theme.Text}})
		}
		dl.Text = strings.TrimRight(b.String(), " ")
		for c, cr := range dl.Cells {
			// Trimming can only shorten the last cell's own trailing spaces.
			end := min(cr[1], len(dl.Text))
			dl.Cells[c] = [2]int{min(cr[0], end), end}
		}
		var kept []Piece
		for _, p := range dl.Pieces {
			if p.Start < len(dl.Text) {
				p.End = min(p.End, len(dl.Text))
				kept = append(kept, p)
			}
		}
		dl.Pieces = decorateTokens(dl.Text, kept, theme, decorate, true)
		if markFormat {
			dl = MarkFormats(dl, theme.Warn)
		}
		out = append(out, dl)
		if r == 0 {
			parts := make([]string, len(widths))
			for c, w := range widths {
				if !unpadded {
					parts[c] = strings.Repeat("─", w)
				}
			}
			rule := strings.Join(parts, "─┼─")
			out = append(out, DisplayLine{Text: rule, Decor: true, Pieces: []Piece{{End: len(rule), Style: frame}}, Table: tbl})
		}
	}
	return out, n
}

// FitTableLayout lays out the table whose display lines start lines when its
// aligned rows are wider than width: the columns share the view (waterFill)
// and each cell wraps inside its column, so separators stay in place and the
// rule matches. first is the index of lines[0] in the message. It returns
// the rows of each table line and a reason. Natural fit remains unchanged;
// squeezed columns below 16 cells request labelled output. Refusal also occurs when the
// layout would exceed the table's budget (twice its source plus tableSlack
// bytes) or the rows left. Everything is counted before a row is built. A
// row's fragments keep their exact bytes, hanging spaces included, so copy,
// selection and the reading position all see the same logical line.
func FitTableLayout(wm ansi.Method, lines []DisplayLine, first, width, rowsLeft int, theme spaceview.Theme) ([][]BodyRow, TableFitReason) {
	return fitTableColumns(wm, lines, first, width, rowsLeft, theme, lines[0].Table.Floor, true, false)
}

func fitTableColumns(wm ansi.Method, lines []DisplayLine, first, width, rowsLeft int, theme spaceview.Theme, floor []int, cutoff, clipHeader bool) ([][]BodyRow, TableFitReason) {
	tbl := lines[0].Table
	k := 1
	for k < len(lines) && lines[k].Table == tbl {
		k++
	}
	lines = lines[:k]
	cols := len(tbl.Natural)
	avail := width - 3*(cols-1) // a separator takes three cells
	natural := 0
	for _, w := range tbl.Natural {
		natural += w
	}
	if natural <= avail && !tbl.Unpadded && !tbl.Breaks {
		return nil, TableFits
	}
	alloc, ok := WaterFill(tbl.Natural, floor, avail)
	if !ok {
		return nil, TableTooNarrow
	}
	for c, w := range alloc {
		if cutoff && w < tbl.Natural[c] && w < 16 {
			return nil, TableTooNarrow
		}
	}
	budget := tableLayoutBudget(tbl, width)
	used := len("─┼─") * (cols - 1)
	for _, w := range alloc {
		used += w * len("─")
	}
	frags := make([][][][2]int, len(lines)) // per line, cell and row
	heights := make([]int, len(lines))
	clippedHeader := make([]bool, cols)
	visual := max(len(lines)-3, 0) // one divider between consecutive body rows
	for i, dl := range lines {
		heights[i] = 1
		if dl.Cells != nil {
			frags[i] = make([][][2]int, cols)
			for c, cr := range dl.Cells {
				if cr[0] == cr[1] {
					continue
				}
				text := dl.Text[cr[0]:cr[1]]
				var rs [][2]int
				if clipHeader && i == 0 && tableRunWidth(wm, text) > alloc[c] {
					end := len(Truncate(wm, text, max(alloc[c]-wm.StringWidth("…"), 0), ""))
					rs = [][2]int{{0, end}}
					clippedHeader[c] = true
				} else {
					// Forced breaks first, then each segment wraps as before.
					for _, seg := range segments(text, cellBreaks(dl.Breaks, cr)) {
						keep := atomicIn(dl, cr[0]+seg[0], cr[0]+seg[1])
						for _, r := range tableWrapRanges(wm, text[seg[0]:seg[1]], alloc[c], keep) {
							rs = append(rs, [2]int{r[0] + seg[0], r[1] + seg[0]})
						}
					}
				}
				for j := range rs {
					rs[j][0], rs[j][1] = rs[j][0]+cr[0], rs[j][1]+cr[0]
				}
				frags[i][c], heights[i] = rs, max(heights[i], len(rs))
			}
			for v := range heights[i] {
				used += len(" │ ") * (cols - 1)
				for c := range cols {
					if v >= len(frags[i][c]) {
						if c < cols-1 {
							used += alloc[c]
						}
						continue
					}
					f := frags[i][c][v]
					e := DrawnEnd(wm, dl.Text, f, alloc[c])
					shown := wm.StringWidth(dl.Text[f[0]:e])
					if i == 0 && clippedHeader[c] {
						shown += wm.StringWidth("…")
						used += len("…")
					}
					if shown > alloc[c] {
						return nil, TableTooNarrow // never left to paint's truncation
					}
					left, right := CellGaps(tbl.Align[c], alloc[c]-shown, c == cols-1)
					used += e - f[0] + left + right
				}
				if used > budget {
					return nil, TableOverBudget
				}
			}
		}
		if visual += heights[i]; visual >= rowsLeft {
			return nil, TableNoRows
		}
	}

	frame, plainStyle := spaceview.Style{FG: theme.Frame}, spaceview.Style{FG: theme.Text}
	out := make([][]BodyRow, len(lines))
	var cursors [MaxTableColumns]int
	for i, dl := range lines {
		if dl.Cells == nil {
			parts := make([]string, cols)
			for c, w := range alloc {
				parts[c] = strings.Repeat("─", w)
			}
			out[i] = []BodyRow{{Line: first + i, Runs: []Run{Deco(strings.Join(parts, "─┼─"), frame)}, Decor: true}}
			continue
		}
		seek := (heights[i] >= minSeekFragments || cols >= minSeekFragments) &&
			cols <= len(cursors) && len(dl.Cells) == cols && canSeekPieces(dl.Pieces) && cellsInOrder(dl.Cells)
		if seek {
			// Visual rows interleave columns. Seed each column from the same
			// ordered stream, then let its fragments advance independently.
			cursor := 0
			for c, cr := range dl.Cells {
				cursor = skipPieces(dl.Pieces, cursor, cr[0])
				cursors[c] = cursor
			}
		}
		for v := range heights[i] {
			row := BodyRow{Line: first + i, Start: len(dl.Text)}
			for c := range cols {
				if c > 0 {
					row.Runs = append(row.Runs, Deco(" │ ", frame))
				}
				if v >= len(frags[i][c]) {
					if c < cols-1 {
						row.Runs = append(row.Runs, Deco(strings.Repeat(" ", alloc[c]), plainStyle))
					}
					continue
				}
				f := frags[i][c][v]
				e := DrawnEnd(wm, dl.Text, f, alloc[c])
				shown := wm.StringWidth(dl.Text[f[0]:e])
				if i == 0 && clippedHeader[c] {
					shown += wm.StringWidth("…")
				}
				left, right := CellGaps(tbl.Align[c], alloc[c]-shown, c == cols-1)
				if left > 0 {
					row.Runs = append(row.Runs, Deco(strings.Repeat(" ", left), plainStyle))
				}
				pieces := dl.Pieces
				if seek {
					pieces = piecesAt(pieces, &cursors[c], f[0], e)
				}
				for _, p := range pieces {
					if s, pe := max(p.Start, f[0]), min(p.End, e); s < pe {
						row.Runs = append(row.Runs, Run{Text: dl.Text[s:pe], Style: p.Style, Copy: true, Start: s, Act: p.Act, Strike: p.Strike})
					}
				}
				if i == 0 && clippedHeader[c] {
					row.Runs = append(row.Runs, Run{Text: "…", Style: spaceview.Style{FG: theme.Dim}, Tail: dl.Cells[c][1]})
				}
				if right > 0 {
					row.Runs = append(row.Runs, Deco(strings.Repeat(" ", right), plainStyle))
				}
				row.Frags = append(row.Frags, f)
				row.Start, row.End = min(row.Start, f[0]), max(row.End, f[1])
			}
			if row.Frags == nil { // a row of empty cells
				row.Start, row.End = 0, len(dl.Text)
			}
			out[i] = append(out[i], row)
		}
	}
	return out, TableLaidOut
}

// waterFill divides avail cells among columns of the given natural widths
// and floors (floor <= natural): every column gets the highest common level
// that fits, clamped to [floor, natural], so a column under that level keeps
// its natural width; cells still left go one each, left to right, to the
// columns at the level. ok is false when the floors alone do not fit.
func WaterFill(natural, floor []int, avail int) (alloc []int, ok bool) {
	at := func(c, level int) int { return min(natural[c], max(floor[c], level)) }
	sum := func(level int) int {
		total := 0
		for c := range natural {
			total += at(c, level)
		}
		return total
	}
	if sum(0) > avail {
		return nil, false
	}
	lo, hi := 0, slices.Max(natural)
	for lo < hi { // the highest level whose columns fit
		if mid := (lo + hi + 1) / 2; sum(mid) <= avail {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	alloc, extra := make([]int, len(natural)), avail-sum(lo)
	for c := range natural {
		alloc[c] = at(c, lo)
		if extra > 0 && alloc[c] == lo && lo < natural[c] {
			alloc[c]++
			extra--
		}
	}
	return alloc, true
}

// cellGaps splits the cells a fragment leaves free in its column into
// padding before and after it, by the column's alignment; the last column
// needs none after.
func CellGaps(align byte, gap int, last bool) (before, after int) {
	switch align {
	case 'r':
		before = gap
	case 'c':
		before = gap / 2
	}
	if last {
		return before, 0
	}
	return before, gap - before
}

// drawnEnd is where fragment f of text stops being drawn: a space that
// wrapRanges left hanging at the column's edge stays in the fragment's
// bytes, which copy, but is not drawn.
func DrawnEnd(wm ansi.Method, text string, f [2]int, width int) int {
	e := f[1]
	for e > f[0] && text[e-1] == ' ' && wm.StringWidth(text[f[0]:e]) > width {
		e--
	}
	return e
}

// widestGrapheme returns the width of the widest grapheme cluster in s.
func WidestGrapheme(wm ansi.Method, s string) int {
	widest := 0
	for o := 0; o < len(s); {
		g, w := ansi.FirstGraphemeCluster(s[o:], wm)
		widest, o = max(widest, w), o+len(g)
	}
	return widest
}

// TableRow reports whether a line continues a table's body. As in GFM
// (examples 201 and 202), only a blank line or the start of another block
// (indented code, a fence, heading, quote or list item) ends a table, so a
// line without a separator pipe is a one-cell row.
func TableRow(line string) bool {
	if indent := leadingColumns(line); indent >= 4 {
		return false
	}
	trim := strings.TrimLeft(line, " \t")
	if trim == "" {
		return false
	}
	bullet := len(trim) >= 2 && strings.IndexByte("-*+", trim[0]) >= 0 && trim[1] == ' '
	return FenceMarker(trim) == "" && !strings.HasPrefix(trim, "#") && !strings.HasPrefix(trim, ">") && !bullet && !OrderedItem(trim)
}

// tableSeparators calls sep with the index of each pipe of t that separates
// table cells, in order, until sep returns false: a pipe that is neither
// escaped nor inside a code span on the line. A code span pairs a backtick
// run with a later run of the same length, as inlineMarkdown pairs them:
// the first later run at least as long must be exactly as long, otherwise
// the opening backticks are literal. Backslashes inside a span are literal.
// The runs are found in one pass and each run's closer by a binary search,
// so no suffix of t is scanned again.
func tableSeparators(t string, sep func(int) bool) {
	var runs [][2]int   // each maximal backtick run: start, length
	var closer [][2]int // per run, the closing run of an opener of its length (or one less, after an escaped backtick); -1 for none
	if strings.IndexByte(t, '`') >= 0 {
		for i := 0; i < len(t); {
			if t[i] != '`' {
				i++
				continue
			}
			n := countRun(t[i:], '`')
			runs, i = append(runs, [2]int{i, n}), i+n
		}
		closer = make([][2]int, len(runs))
		// stair holds the runs after k that are longer than every run
		// between k and them, nearest last: their lengths strictly decrease
		// along the slice. The first later run at least want long is on it.
		var stair []int
		for k := len(runs) - 1; k >= 0; k-- {
			for d := range 2 {
				closer[k][d] = -1
				want := runs[k][1] - d
				if want <= 0 {
					continue
				}
				if p := sort.Search(len(stair), func(x int) bool { return runs[stair[x]][1] < want }); p > 0 && runs[stair[p-1]][1] == want {
					closer[k][d] = stair[p-1]
				}
			}
			for len(stair) > 0 && runs[stair[len(stair)-1]][1] <= runs[k][1] {
				stair = stair[:len(stair)-1]
			}
			stair = append(stair, k)
		}
	}
	r := 0 // the run at or after i
	for i := 0; i < len(t); i++ {
		switch t[i] {
		case '\\':
			i++ // an escaped character, a backtick included, is literal
		case '|':
			if !sep(i) {
				return
			}
		case '`':
			for runs[r][0]+runs[r][1] <= i {
				r++
			}
			end := runs[r][0] + runs[r][1] // past the opening backticks
			if d := i - runs[r][0]; d < 2 && closer[r][d] >= 0 {
				c := runs[closer[r][d]]
				end = c[0] + c[1] // past the closing backticks
			}
			i = end - 1
		}
	}
}

// orderedItem reports whether a line starts an ordered list item ("1. ").
func OrderedItem(trim string) bool {
	digits := len(trim) - len(strings.TrimLeft(trim, "0123456789"))
	return digits > 0 && digits < 10 && (strings.HasPrefix(trim[digits:], ". ") || strings.HasPrefix(trim[digits:], ") "))
}

// tableCells splits a table row on its separator pipes (see
// tableSeparators), dropping one leading and one trailing pipe. One scan
// decides every pipe, so an escaped backslash before a pipe (\\|) leaves that
// pipe a separator, and a pipe inside a code span stays in its cell. An
// escaped character stays in its cell; inline Markdown unescapes it. ok is
// false for a line without a separator pipe.
func TableCells(line string) ([]string, bool) {
	t := strings.TrimSpace(line)
	var cells []string
	start, last := 0, -1 // last is the index of the last separator pipe
	tableSeparators(t, func(i int) bool {
		cells = append(cells, t[start:i])
		start, last = i+1, i
		return len(cells) <= MaxTableColumns+2 // too many columns for a table either way
	})
	if len(cells) > MaxTableColumns+2 {
		return cells, true
	}
	if last < 0 {
		return nil, false
	}
	cells = append(cells, t[start:])
	if t[0] == '|' {
		cells = cells[1:]
	}
	if len(cells) > 1 && last == len(t)-1 {
		cells = cells[:len(cells)-1]
	}
	for i := range cells {
		cells[i] = strings.TrimSpace(cells[i])
	}
	return cells, true
}

// leadingColumns is the width of line's leading spaces and TABs, a TAB
// advancing to the next multiple of 4. With stop false it measures a whole
// container prefix instead, counting each other byte as one column.
func leadingColumns(line string) int { return columns(line, true) }

func columns(line string, stop bool) int {
	col := 0
	for _, c := range []byte(line) {
		switch {
		case c == ' ':
			col++
		case c == '\t':
			col += 4 - col%4
		case stop:
			return col
		default:
			col++
		}
	}
	return col
}

// TableBodyCells splits a body row into its cells. A row without a separator
// pipe is one cell (GFM 202).
func TableBodyCells(line string) []string {
	if cells, ok := TableCells(line); ok {
		return cells
	}
	return []string{strings.TrimSpace(line)}
}

// tableAlign parses a delimiter row such as "| :--- | :---: | ---: |" into
// one alignment per column: 'l', 'c' or 'r'.
func TableAlign(line string) ([]byte, bool) {
	cells, ok := TableCells(line)
	if !ok {
		return nil, false
	}
	align := make([]byte, len(cells))
	for i, c := range cells {
		dashes := strings.TrimSuffix(strings.TrimPrefix(c, ":"), ":")
		if dashes == "" || strings.Trim(dashes, "-") != "" {
			return nil, false
		}
		switch {
		case strings.HasPrefix(c, ":") && strings.HasSuffix(c, ":"):
			align[i] = 'c'
		case strings.HasSuffix(c, ":"):
			align[i] = 'r'
		default:
			align[i] = 'l'
		}
	}
	return align, true
}
