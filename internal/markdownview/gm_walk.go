package markdownview

import (
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
	"github.com/yuin/goldmark/v2/ast"
	east "github.com/yuin/goldmark/v2/extension/ast"
	"github.com/yuin/goldmark/v2/text"
	"github.com/yuin/goldmark/v2/util"
)

// gmWalker turns one parse into display lines: one per source line, in
// source order, as the old line reader did, with the structure Goldmark
// read. A line no block claims is shown as it is, so nothing is lost.
type gmWalker struct {
	wm         ansi.Method
	theme      spaceview.Theme
	decorate   Decorator
	links      LinkPolicy
	images     ImagePolicy
	diagrams   func(string) (Diagram, bool)
	cards      map[int]CommandCard
	markFormat bool
	srcs       *[]LineSource

	src        string
	b          []byte // src, once, for the parser's segments
	rec        *gmRecord
	references *ReferenceContext
	starts     []int // each source line's first byte
	next       int   // the next source line to show
	out        []DisplayLine
	fences     int  // fenced blocks so far (LineSource.Fence)
	blocks     int  // leaf blocks so far (DisplayLine.BlockIndex)
	cell       bool // the text is one table cell
	// The first definition of a name owns its rows. Hide them after all
	// blocks have reported which references actually carry actions.
	definitionRows     map[string]gmDefinitionRows
	definitionItemEnds map[*ast.ListItem]int
	definitionTextRows map[int]*ast.ListItem

	// tabWidths holds the drawn width of each list item with a TAB after
	// its marker once read; colAt and colOf are the last column read on a
	// line, so a line of many such markers is read once (see itemWidth).
	tabWidths map[*ast.ListItem]int
	numbers   map[*ast.ListItem]int // ordered items' shown numbers (see number)
	// markerRow maps the first line of an item's text to the line of its
	// marker when that marker stands alone: the text shows on the marker's
	// row (leogr's 08:39 choice).
	markerRow    map[int]int
	colAt, colOf int
}

// gmInlineText reads one table cell's text as inline Markdown with the
// document's grammar: its text, pieces and map back to the cell text.
func gmInlineText(text string, st spaceview.Style, theme spaceview.Theme, links LinkPolicy, images ImagePolicy, record *gmRecord) (string, []Piece, *SourceMap) {
	m := &SourceMap{Hi: len(text), At: []int{}, Units: [][2]int{}}
	if strings.TrimSpace(text) == "" {
		return "", nil, m
	}
	raw := []byte(text)
	if record == nil {
		record = &gmRecord{}
	}
	doc, rec := gmParseCell(raw, record.definitions)
	rec.usedDefinitions = record.usedDefinitions
	w := &gmWalker{theme: theme, links: links, images: images, src: text, b: raw, rec: rec, starts: []int{0}, cell: true}
	par := doc.FirstChild()
	if par == nil {
		return "", nil, m
	}
	// The cell's own leading and trailing spaces (a <br> at either end is
	// one) stay shown, as the line reader showed them.
	lead := 0
	if segs := par.(*ast.Paragraph).Source(); len(segs) > 0 {
		lead = segs[0].Start
	}
	var b strings.Builder
	var pieces []Piece
	if lead > 0 {
		b.WriteString(text[:lead])
		m.Add(text[:lead], text, 0, lead)
		pieces = append(pieces, Piece{End: lead, Style: st})
	}
	if lines, _ := w.inlines(par, st, 0); lines[0] != nil {
		lb := lines[0]
		off := b.Len()
		b.WriteString(lb.text.String())
		for _, sp := range lb.spans {
			pieces = append(pieces, sp.piece(off))
		}
		m.At = append(m.At, shiftUnits(lb.m, len(m.Units))...)
		m.Units = append(m.Units, lb.m.Units...)
	}
	if tail := len(strings.TrimRight(text, " \t")); tail < len(text) && mappedEnd(m) <= tail {
		pieces = append(pieces, Piece{Start: b.Len(), End: b.Len() + len(text) - tail, Style: st})
		b.WriteString(text[tail:])
		m.Add(text[tail:], text, tail, len(text))
	}
	return b.String(), mergePieces(pieces), m
}

// gmParseLines is the rendered display of text. preserve reads the text as
// it is, controls included, for the checks that decide on the original
// bytes; the display always reads Plain(text).
func gmParseLines(wm ansi.Method, text string, theme spaceview.Theme, decorate Decorator, srcs *[]LineSource, diagrams func(string) (Diagram, bool), links LinkPolicy, images ImagePolicy, cards map[int]CommandCard, markFormat, preserve bool, references *ReferenceContext) []DisplayLine {
	if !preserve {
		text = Plain(text)
	}
	w := &gmWalker{wm: wm, theme: theme, decorate: decorate, links: links, images: numberPictures(images), diagrams: diagrams, cards: cards, markFormat: markFormat, srcs: srcs, src: text, references: references}
	w.starts = []int{0}
	for i := 0; i < len(text); i++ {
		if text[i] == '\n' {
			w.starts = append(w.starts, i+1)
		}
	}
	w.b = []byte(text)
	doc, rec := gmParse(w.b, references)
	w.rec = rec
	w.children(doc)
	w.gap(len(w.starts))
	w.hideUsedDefinitions()
	alignOrdered(w.out)
	return w.out
}

// lineOf is the source line holding byte off.
func (w *gmWalker) lineOf(off int) int {
	return max(sort.Search(len(w.starts), func(i int) bool { return w.starts[i] > off })-1, 0)
}

// lineEnd is the end of line k, before its newline.
func (w *gmWalker) lineEnd(k int) int {
	if k+1 < len(w.starts) {
		return w.starts[k+1] - 1
	}
	return len(w.src)
}

func (w *gmWalker) raw(k int) string { return w.src[w.starts[k]:w.lineEnd(k)] }

func (w *gmWalker) emit(dl DisplayLine, ls LineSource) {
	w.out = append(w.out, dl)
	if w.srcs != nil {
		*w.srcs = append(*w.srcs, normalSource(ls))
	}
}

// normalSource gives a map empty slices rather than nil ones, as the line
// reader's maps had.
func normalSource(ls LineSource) LineSource {
	if m := ls.Src; m != nil {
		if m.At == nil {
			m.At = []int{}
		}
		if m.Units == nil {
			m.Units = [][2]int{}
		}
	}
	return ls
}

// mergePieces joins neighbouring pieces that differ in nothing but their
// place, so a line paints as one run where it reads as one.
func mergePieces(pieces []Piece) []Piece {
	out := pieces[:0]
	for _, p := range pieces {
		if n := len(out); n > 0 && out[n-1].End == p.Start && p.Start < p.End {
			q := out[n-1]
			q.End = p.End
			if q == p || (func() bool { r := p; r.Start, r.End = q.Start, q.End; return r == q })() {
				out[n-1] = q
				continue
			}
		}
		out = append(out, p)
	}
	return out
}

// gap shows the lines before line upTo that no block took: blank lines (and
// quote-only lines) as empty lines, anything else as it is written.
func (w *gmWalker) gap(upTo int) {
	for ; w.next < upTo && w.next < len(w.starts); w.next++ {
		k := w.next
		raw := w.raw(k)
		depth, rest := quoteMarkers(raw)
		start, end := w.starts[k], w.lineEnd(k)
		st := spaceview.Style{FG: w.theme.Text}
		dl := DisplayLine{Quote: depth > 0, QuoteDepth: depth}
		if strings.TrimSpace(rest) == "" {
			w.emit(dl, LineSource{Start: start, End: end, Src: &SourceMap{Lo: start, Hi: end}})
			continue
		}
		var tabs *SourceMap
		if w.srcs != nil {
			tabs = &SourceMap{Hi: len(rest)}
		}
		dl.Text = ExpandTabsMap(w.wm, rest, tabs)
		dl.Pieces = []Piece{{End: len(dl.Text), Style: st}}
		ls := LineSource{Start: start, End: end}
		if tabs != nil {
			ls.Src = tabs.Shift(end - len(rest))
			ls.Src.Lo = start
		}
		w.emit(dl, ls)
	}
}

// children shows the blocks inside root in document order. It follows the
// tree's links instead of recursing, so a line of nested markers (a list
// and an item for each marker) adds no stack frame per level.
func (w *gmWalker) children(root ast.Node) {
	n := root.FirstChild()
	for n != nil {
		if w.block(n) {
			if c := n.FirstChild(); c != nil {
				n = c
				continue
			}
		}
		for n != root && n.NextSibling() == nil {
			n = n.Parent()
		}
		if n == root {
			return
		}
		n = n.NextSibling()
	}
}

// block shows leaf n, or reports that n is a container whose blocks are
// shown next.
func (w *gmWalker) block(n ast.Node) (container bool) {
	switch n.(type) {
	case *ast.ThematicBreak, *ast.CodeBlock, *ast.HTMLBlock, *gmTable, *ast.Paragraph, *ast.Heading:
		from := len(w.out)
		defer func() {
			w.indent(n, w.out[from:])
			w.trackDefinitionItem(n, from)
		}()
	}
	switch n := n.(type) {
	case *ast.Blockquote, *ast.List:
		return true
	case *ast.ListItem:
		if !n.HasChildren() {
			w.emptyItem(n)
			return false
		}
		// An item whose content starts on a later line shows its marker
		// on its own line, unless that content is text: then the text's
		// first line shows on the marker's row, and a block that cannot
		// share a row (code, a table, a rule, raw HTML) starts on the next.
		if k, c := w.lineOf(max(n.Pos(), 0)), n.FirstChild(); k >= w.next && c.Pos() >= 0 && w.lineOf(c.Pos()) > k {
			if text, ok := firstTextLine(c); ok && w.lineOf(text) == k+1 {
				w.gap(k)
				if w.markerRow == nil {
					w.markerRow = map[int]int{}
				}
				w.markerRow[k+1] = k
				w.next = k + 1
				return true
			}
			w.emptyItem(n)
		}
		return true
	case *ast.Paragraph:
		w.prose(n, n.Source(), 0)
	case *ast.Heading:
		w.prose(n, n.Source(), n.Level)
	case *ast.ThematicBreak:
		w.rule(n)
	case *ast.CodeBlock:
		if n.CodeBlockKind == ast.CodeBlockKindFenced {
			w.fence(n)
		} else {
			w.indented(n)
		}
	case *ast.HTMLBlock:
		w.html(n)
	case *ast.LinkReferenceDefinition:
		w.definition(n)
	case *gmTable:
		w.table(n)
	}
	return false
}

// indent gives the lines of leaf n the columns of the list items around
// it: before the quote bars for the items around its outermost quote, after
// them for the items inside its innermost quote, on the lines that draw no
// text of their own there (a card, a table, a rule). Items between two
// quotes cannot be drawn between the bars and are left out.
func (w *gmWalker) indent(n ast.Node, lines []DisplayLine) {
	outer, inner, quoted := 0, 0, false
	for p := n.Parent(); p != nil; p = p.Parent() {
		switch p := p.(type) {
		case *ast.Blockquote:
			quoted, outer = true, 0
		case *ast.ListItem:
			if quoted {
				outer += w.itemWidth(p)
			} else {
				inner += w.itemWidth(p)
			}
		}
	}
	if outer == 0 && inner == 0 {
		return
	}
	for i := range lines {
		dl := &lines[i]
		if dl.Quote {
			dl.QuoteIndent = outer
		}
		if dl.Code || dl.Fence != FenceNone || dl.Table != nil || dl.Rule || dl.DiagramID != "" {
			dl.Indent = inner
		}
	}
}

// quoteDepth is the number of block quotes around n.
func quoteDepth(n ast.Node) int {
	d := 0
	for p := n.Parent(); p != nil; p = p.Parent() {
		if p.Kind() == ast.KindBlockquote {
			d++
		}
	}
	return d
}

func inContainer(n ast.Node) bool {
	for p := n.Parent(); p != nil; p = p.Parent() {
		if k := p.Kind(); k == ast.KindBlockquote || k == ast.KindListItem {
			return true
		}
	}
	return false
}

// contentStart is where line k's text starts after its first depth quote
// markers.
func (w *gmWalker) contentStart(k, depth int) int {
	raw := w.raw(k)
	if depth == 0 {
		return w.starts[k]
	}
	d, rest := quoteMarkersUpTo(raw, depth)
	if d == depth {
		return w.lineEnd(k) - len(rest)
	}
	// A quote inside a list item: its markers follow the item's
	// indentation, which QuoteIndent shows.
	at, i := -1, 0
	for range depth {
		for i < len(raw) && (raw[i] == ' ' || raw[i] == '\t') {
			i++
		}
		if i == len(raw) || raw[i] != '>' {
			break
		}
		i++
		if i < len(raw) && raw[i] == ' ' {
			i++
		}
		at = i
	}
	if at < 0 {
		if d == 0 {
			return w.starts[k]
		}
		return w.lineEnd(k) - len(rest)
	}
	return w.starts[k] + at
}

// itemMarkers are the list items around n whose marker is on line k, with
// their list: the first line of those items.
func (w *gmWalker) itemMarkers(n ast.Node, k int) (marks []int, ordered bool) {
	for p := n; p != nil; p = p.Parent() {
		item, ok := p.(*ast.ListItem)
		if !ok || item.Pos() < 0 || !w.markerOn(item.Pos(), k) {
			continue
		}
		if len(marks) == 0 {
			if list, ok := item.Parent().(*ast.List); ok {
				ordered = list.IsOrdered()
			}
		}
		marks = append(marks, item.Pos())
	}
	sort.Ints(marks)
	return marks, ordered
}

// markerOn reports whether the marker at pos shows on line k: it is on k,
// or alone on the line before the text that k starts (see markerRow).
func (w *gmWalker) markerOn(pos, k int) bool {
	at := w.lineOf(pos)
	if at == k {
		return true
	}
	row, ok := w.markerRow[k]
	return ok && at == row
}

// itemsAt are the list items around n whose markers are at marks, in order
// (nil where none is).
func (w *gmWalker) itemsAt(n ast.Node, marks []int) []*ast.ListItem {
	items := make([]*ast.ListItem, len(marks))
	for p := n; p != nil; p = p.Parent() {
		if item, ok := p.(*ast.ListItem); ok {
			if i, found := slices.BinarySearch(marks, item.Pos()); found {
				items[i] = item
			}
		}
	}
	return items
}

// innerItems are the list items around n inside its innermost quote,
// outermost first: the items its lines draw in their own text.
func innerItems(n ast.Node) []*ast.ListItem {
	var items []*ast.ListItem
	for p := n.Parent(); p != nil && p.Kind() != ast.KindBlockquote; p = p.Parent() {
		if item, ok := p.(*ast.ListItem); ok {
			items = append(items, item)
		}
	}
	slices.Reverse(items)
	return items
}

// markerWidth is the bytes of the marker at pos: a bullet or an ordered
// item's digits and delimiter.
func (w *gmWalker) markerWidth(pos int) int {
	if pos < len(w.src) && strings.IndexByte("-*+", w.src[pos]) >= 0 {
		return 1
	}
	end := pos
	for end < len(w.src) && w.src[end] >= '0' && w.src[end] <= '9' {
		end++
	}
	return end - pos + 1
}

// number is the number an ordered item shows: its list's start number plus
// the items before it (CommonMark 5.3, leogr's 08:38 choice). A list's
// items are numbered once, on the first request.
func (w *gmWalker) number(item *ast.ListItem) int {
	if n, ok := w.numbers[item]; ok {
		return n
	}
	list, ok := item.Parent().(*ast.List)
	if !ok {
		return 0
	}
	if w.numbers == nil {
		w.numbers = map[*ast.ListItem]int{}
	}
	n := list.Start
	for c := list.FirstChild(); c != nil; c = c.NextSibling() {
		if li, ok := c.(*ast.ListItem); ok {
			w.numbers[li] = n
			n++
		}
	}
	return w.numbers[item]
}

// drawnMarker is the marker item shows: • for a bullet, an ordered item's
// number with the delimiter its author wrote.
func (w *gmWalker) drawnMarker(item *ast.ListItem) string {
	pos := item.Pos()
	if pos < 0 || strings.IndexByte("-*+", w.src[pos]) >= 0 {
		return "•"
	}
	return strconv.Itoa(w.number(item)) + string(w.src[pos+w.markerWidth(pos)-1])
}

// drawnWidth is the columns of item's drawn marker.
func (w *gmWalker) drawnWidth(item *ast.ListItem) int {
	if pos := item.Pos(); pos < 0 || strings.IndexByte("-*+", w.src[pos]) >= 0 {
		return 1
	}
	return len(w.drawnMarker(item))
}

// itemWidth is the columns item draws at its depth: its drawn marker and the
// spaces Goldmark counts before its content (1 to 4; 1 when they are more
// or the item has no text on its marker line). The indentation typed before
// the marker is not drawn: siblings share one column (CommonMark 5.2,
// leogr's choice 4.4).
func (w *gmWalker) itemWidth(item *ast.ListItem) int {
	pos := item.Pos()
	if pos < 0 {
		return item.Offset()
	}
	end := pos + w.markerWidth(pos)
	i, gap := end, 0
	for ; i < len(w.src) && w.src[i] == ' '; i++ {
		gap++
	}
	if i < len(w.src) && w.src[i] == '\t' {
		if width, ok := w.tabWidths[item]; ok {
			return width
		}
		// A TAB reaches the next stop: count from the marker's column.
		from := w.column(end)
		col := from
		for i = end; i < len(w.src) && (w.src[i] == ' ' || w.src[i] == '\t'); i++ {
			col = advanceCol(col, w.src[i])
		}
		gap = col - from
		if i == len(w.src) || w.src[i] == '\n' || w.src[i] == '\r' || gap > 4 {
			gap = 1
		}
		if w.tabWidths == nil {
			w.tabWidths = map[*ast.ListItem]int{}
		}
		w.tabWidths[item] = w.drawnWidth(item) + gap
		return w.tabWidths[item]
	}
	if i == len(w.src) || w.src[i] == '\n' || w.src[i] == '\r' || gap > 4 {
		gap = 1
	}
	return w.drawnWidth(item) + gap
}

// column is the column of byte at on its line, TABs expanded. It reads on
// from the last column it read when that was earlier on the same line.
func (w *gmWalker) column(at int) int {
	start := w.starts[w.lineOf(at)]
	i, col := start, 0
	if w.colAt > start && w.colAt <= at {
		i, col = w.colAt, w.colOf
	}
	for ; i < at; i++ {
		col = advanceCol(col, w.src[i])
	}
	w.colAt, w.colOf = at, col
	return col
}

// advanceCol is the column after c at col, a TAB reaching the next stop.
func advanceCol(col int, c byte) int {
	if c == '\t' {
		return col + 4 - col%4
	}
	return col + 1
}

// prefix is the text shown before a block's content on line k: the items
// inside n's innermost quote drawn at their parsed depth, each with its
// width (see itemWidth), a bullet marker shown as •, an ordered one as
// written. Markers of items outside that quote that line k still holds
// before the quote are shown from the source as before. The last marker
// sets the line's list geometry.
func (w *gmWalker) prefix(n ast.Node, k, lineStart, from int, m *SourceMap) (string, ListItem) {
	items := innerItems(n)
	if from <= lineStart && len(items) == 0 {
		return "", ListItem{}
	}
	marks, ordered := w.itemMarkers(n, k)
	// The inner items with their marker on line k are the innermost ones.
	marked := len(items)
	for marked > 0 && items[marked-1].Pos() >= 0 && w.markerOn(items[marked-1].Pos(), k) {
		marked--
	}
	cut := from
	if marked < len(items) {
		cut = items[marked].Pos()
	}
	outer := marks[:0:0]
	for _, at := range marks {
		if at < cut {
			outer = append(outer, at)
		}
	}
	var outerItems []*ast.ListItem
	if len(outer) > 0 {
		outerItems = w.itemsAt(n, outer)
	}
	var b strings.Builder
	// A marker and its space show as "• ", twice their bytes: room for
	// that once, so a line of many markers does not grow the text and its
	// map step by step.
	b.Grow(2 * max(from-lineStart, 0))
	if m != nil {
		m.At = slices.Grow(m.At, 2*max(from-lineStart, 0))
		m.Units = slices.Grow(m.Units, len(marks))
	}
	var item ListItem
	if len(outer) > 0 {
		w.outerMarkers(&b, m, &item, outer, outerItems, lineStart, cut)
	}
	if blank := 0; marked > 0 || len(outer) == 0 {
		for _, it := range items[:marked] {
			blank += w.itemWidth(it)
		}
		if blank > 0 {
			spaces := strings.Repeat(" ", blank)
			b.WriteString(spaces)
			if len(outer) > 0 {
				m.Add(spaces, w.src, cut, cut)
			} else {
				// The typed indentation, drawn as the items' columns.
				m.Add(spaces, w.src, lineStart, max(cut, lineStart))
			}
		}
	}
	for i, it := range items[marked:] {
		pos := it.Pos()
		end := from
		if marked+i+1 < len(items) {
			end = items[marked+i+1].Pos()
		}
		mw := w.markerWidth(pos)
		item.Marker = b.Len()
		pad := w.itemWidth(it) - w.drawnWidth(it)
		if strings.IndexByte("-*+", w.src[pos]) >= 0 {
			if pos+1 < end && w.src[pos+1] == ' ' {
				// The marker and its space map as one unit, as the line
				// reader did.
				b.WriteString("• ")
				m.Add("• ", w.src, pos, pos+2)
				pos, pad = pos+1, pad-1
			} else {
				b.WriteString("•")
				m.Add("•", w.src, pos, pos+1)
			}
		} else {
			// The number counts from the list's start; the written one
			// maps as one unit.
			shown := w.drawnMarker(it)
			b.WriteString(shown)
			m.Add(shown, w.src, pos, pos+mw)
			pos += mw - 1
		}
		if pos+1 < end && pad > 0 {
			spaces := strings.Repeat(" ", pad)
			b.WriteString(spaces)
			m.Add(spaces, w.src, pos+1, end)
		}
	}
	if len(marks) > 0 {
		item.Content = b.Len()
		item.Ordered = ordered
	}
	return b.String(), item
}

// outerMarkers shows src[lineStart:cut] of a line whose text after its quote
// markers still holds the markers of items around that quote: each bullet
// as •, a quote marker hidden (the quote's bars show it), other bytes and
// TABs as their spaces kept.
func (w *gmWalker) outerMarkers(b *strings.Builder, m *SourceMap, item *ListItem, marks []int, items []*ast.ListItem, lineStart, cut int) {
	col, next := 0, 0
	for i := lineStart; i < cut; i++ {
		c := w.src[i]
		if next < len(marks) && i == marks[next] {
			it := items[next]
			next++
			item.Marker = b.Len()
			if it != nil && strings.IndexByte("-*+", c) < 0 {
				shown := w.drawnMarker(it)
				mw := w.markerWidth(i)
				b.WriteString(shown)
				m.Add(shown, w.src, i, i+mw)
				i, col = i+mw-1, col+len(shown)
				continue
			}
			if strings.IndexByte("-*+", c) >= 0 {
				if i+1 < cut && w.src[i+1] == ' ' {
					b.WriteString("• ")
					m.Add("• ", w.src, i, i+2)
					i, col = i+1, col+2
				} else {
					b.WriteString("•")
					m.Add("•", w.src, i, i+1)
					col++
				}
				continue
			}
		}
		if c == '>' {
			if i+1 < cut && w.src[i+1] == ' ' {
				i++
			}
			continue
		}
		if c == '\t' {
			spaces := strings.Repeat(" ", 4-col%4)
			b.WriteString(spaces)
			m.Add(spaces, w.src, i, i+1)
			col += len(spaces)
			continue
		}
		b.WriteByte(c)
		m.Add(string(c), w.src, i, i+1)
		col++
	}
}

// prose shows a paragraph or heading: one display line per source line,
// its inline content after the container prefix.
func (w *gmWalker) prose(n ast.Node, segs []text.Segment, level int) {
	heading, _ := n.(*ast.Heading)
	var lines []int
	for _, s := range segs {
		if k := w.lineOf(s.Start); len(lines) == 0 || lines[len(lines)-1] != k {
			lines = append(lines, k)
		}
	}
	if heading != nil && heading.HeadingKind == ast.HeadingKindATX && len(lines) == 0 {
		lines = []int{w.lineOf(max(n.Pos(), 0))}
	}
	if len(lines) == 0 || lines[len(lines)-1] < w.next {
		return
	}
	w.gap(lines[0])
	w.blocks++
	depth := quoteDepth(n)
	st := spaceview.Style{FG: w.theme.Text}
	if depth > 0 {
		st.FG = w.theme.Dim
	}
	if level > 0 {
		st.FG, st.Bold = HeadingColor(w.theme, level), true
	}
	built, joined := w.inlines(n, st, lines[0])
	// tail is the last source line shown on each line a code span joined.
	tail := map[int]int{}
	for k, root := range joined {
		tail[root] = max(tail[root], k)
	}
	underline := -1
	if heading != nil && heading.HeadingKind == ast.HeadingKindSetext {
		underline = lines[len(lines)-1] + 1
	}
	// seg moves forward with the lines: each line's first segment is found
	// once, not by scanning the paragraph again for every line.
	seg := 0
	for i, k := range lines {
		if _, ok := joined[k]; ok || k < w.next {
			continue
		}
		last := k
		if t, ok := tail[k]; ok {
			last = t
		}
		start, end := w.starts[k], w.lineEnd(last)
		if row, ok := w.markerRow[k]; ok && i == 0 {
			start = w.starts[row] // the item's marker shows on this row
		}
		cs := w.contentStart(k, depth)
		from := cs
		for seg < len(segs) && w.lineOf(segs[seg].Start) < k {
			seg++
		}
		if seg < len(segs) && w.lineOf(segs[seg].Start) == k {
			from = segs[seg].Start
		}
		if heading != nil && heading.HeadingKind == ast.HeadingKindATX {
			from = atxStart(w.src, cs, from)
		}
		if i > 0 || heading == nil || heading.HeadingKind != ast.HeadingKindATX {
			from = max(from, cs)
		}
		indent := true
		if level > 0 {
			if marks, _ := w.itemMarkers(n, k); len(marks) == 0 {
				cs, indent = from, false // a heading shows no indentation
			}
		}
		m := &SourceMap{Lo: start, Hi: end}
		if last+1 == underline && underline < len(w.starts) {
			m.Hi = w.lineEnd(underline)
		}
		var pre string
		var item ListItem
		if indent {
			pre, item = w.prefix(n, k, cs, from, m)
		}
		lb := built[k]
		dl := DisplayLine{Quote: depth > 0, QuoteDepth: depth, List: item, BlockIndex: w.blocks, Heading: level}
		var b strings.Builder
		b.WriteString(pre)
		if pre != "" {
			dl.Pieces = append(dl.Pieces, Piece{End: len(pre), Style: st})
		}
		var breaks []int
		if lb != nil {
			off := len(pre)
			b.WriteString(lb.text.String())
			for _, sp := range lb.spans {
				dl.Pieces = append(dl.Pieces, sp.piece(off))
			}
			m.At = append(m.At, shiftUnits(lb.m, len(m.Units))...)
			m.Units = append(m.Units, lb.m.Units...)
			if indent && pre == "" && from > cs && len(m.At) > 0 {
				// The indentation before the text is not drawn (choice
				// 4.4): the first byte shown also takes it, so a whole
				// line still quotes its source line.
				if a := m.At[0]; a < 0 {
					m.Units[-1-a][0] = cs
				} else {
					m.Units = append(m.Units, [2]int{cs, a + 1})
					m.At[0] = -len(m.Units)
				}
			}
			for _, br := range lb.breaks {
				breaks = append(breaks, br+off)
			}
		}
		if level == 0 {
			// Whitespace ending a paragraph line stays shown, as the line
			// reader showed it, so a selection ending in it re-renders the
			// same.
			raw := w.raw(last)
			tail := end - (len(raw) - len(strings.TrimRight(raw, " \t")))
			if tail < end && mappedEnd(m) <= tail {
				ws := w.src[tail:end]
				p := Piece{Start: b.Len(), End: b.Len() + len(ws), Style: st}
				b.WriteString(ws)
				m.Add(ws, w.src, tail, end)
				dl.Pieces = append(dl.Pieces, p)
			}
		}
		dl.Text = b.String()
		if strings.Contains(dl.Text, "\t") {
			breaks = expandLineTabs(w.wm, &dl, m, breaks)
		}
		if len(dl.Pieces) == 0 && (dl.Text != "" || level > 0) {
			dl.Pieces = []Piece{{End: len(dl.Text), Style: st}}
		}
		dl.Pieces = mergePieces(dl.Pieces)
		if w.decorate != nil {
			dl.Pieces = w.decorate(dl.Text, dl.Pieces, w.theme, true)
		}
		if lb != nil && lb.tags && strings.TrimSpace(dl.Text) == "" && len(breaks) == 0 {
			dl.Decor, dl.Hidden = true, true
		}
		ls := normalSource(LineSource{Start: start, End: end, Src: m, ListIndent: len(pre) - len(strings.TrimLeft(pre, " "))})
		parts, partSrcs := splitAtBreaks(dl, ls, breaks, w.srcs != nil)
		w.out = append(w.out, parts...)
		if w.srcs != nil {
			*w.srcs = append(*w.srcs, partSrcs...)
		}
		w.next = last + 1
	}
	if underline >= 0 && underline < len(w.starts) && underline >= w.next {
		w.gap(underline)
		dl := DisplayLine{Decor: true, Hidden: true, Quote: depth > 0, QuoteDepth: depth, BlockIndex: w.blocks, Pieces: []Piece{{Style: st}}}
		w.emit(dl, LineSource{Start: w.starts[underline], End: w.lineEnd(underline)})
		w.next = underline + 1
	}
}

// atxStart is where an ATX heading's opening #s start, before from.
func atxStart(src string, lo, from int) int {
	i := from
	for i > lo && (src[i-1] == ' ' || src[i-1] == '\t') {
		i--
	}
	for i > lo && src[i-1] == '#' {
		i--
	}
	return i
}

// firstTextLine is where c's first text line starts when c is a paragraph or
// heading.
func firstTextLine(c ast.Node) (int, bool) {
	var segs []text.Segment
	switch c := c.(type) {
	case *ast.Paragraph:
		segs = c.Source()
	case *ast.Heading:
		segs = c.Source()
	}
	if len(segs) == 0 {
		return 0, false
	}
	return segs[0].Start, true
}

// shiftUnits renumbers a map's unit references after n earlier units.
func shiftUnits(m *SourceMap, n int) []int {
	out := make([]int, len(m.At))
	for i, a := range m.At {
		if a < 0 {
			a -= n
		}
		out[i] = a
	}
	return out
}

func (w *gmWalker) rule(n ast.Node) {
	k := w.lineOf(max(n.Pos(), 0))
	if k < w.next {
		return
	}
	w.gap(k)
	w.markerLine(n, k)
	depth := quoteDepth(n)
	dl := DisplayLine{Decor: true, Rule: true, Quote: depth > 0, QuoteDepth: depth, Pieces: []Piece{{Style: spaceview.Style{FG: w.theme.Frame}}}}
	w.emit(dl, LineSource{Start: w.starts[k], End: w.lineEnd(k)})
	w.next = k + 1
}

func (w *gmWalker) emptyItem(n *ast.ListItem) {
	k := w.lineOf(max(n.Pos(), 0))
	if k < w.next {
		return
	}
	w.gap(k)
	w.blocks++
	depth := quoteDepth(n)
	start, end := w.starts[k], w.lineEnd(k)
	m := &SourceMap{Lo: start, Hi: end}
	cs := w.contentStart(k, depth)
	to := end
	for to > cs && (w.src[to-1] == ' ' || w.src[to-1] == '\t') {
		to--
	}
	pre, item := w.prefix(n, k, cs, to, m)
	st := spaceview.Style{FG: w.theme.Text}
	dl := DisplayLine{Text: pre, Quote: depth > 0, QuoteDepth: depth, List: item, Pieces: []Piece{{End: len(pre), Style: st}}}
	w.emit(dl, LineSource{Start: start, End: end, Src: m})
	w.next = k + 1
}

// markerLine shows the list markers on line k, where a block that cannot
// show them (code, a table, raw HTML, a rule) starts, as a line of their
// own before it. The block still shows line k.
func (w *gmWalker) markerLine(n ast.Node, k int) {
	marks, _ := w.itemMarkers(n, k)
	if len(marks) == 0 {
		return
	}
	depth := quoteDepth(n)
	start := w.starts[k]
	to := marks[len(marks)-1]
	for to < len(w.src) && w.src[to] >= '0' && w.src[to] <= '9' {
		to++
	}
	if to < len(w.src) && w.src[to] != '\n' {
		to++ // the bullet or the number's delimiter
	}
	m := &SourceMap{Lo: start, Hi: to}
	pre, item := w.prefix(n, k, w.contentStart(k, depth), to, m)
	dl := DisplayLine{Text: pre, Quote: depth > 0, QuoteDepth: depth, List: item, Pieces: []Piece{{End: len(pre), Style: spaceview.Style{FG: w.theme.Text}}}}
	w.emit(dl, LineSource{Start: start, End: to, Src: m})
}

func (w *gmWalker) definition(n *ast.LinkReferenceDefinition) {
	first := w.lineOf(max(n.Pos(), 0))
	last := first
	for _, v := range []text.Value{n.Label, n.Destination, n.Title} {
		if v != nil && !v.IsOwned() {
			for _, idx := range v.Indices() {
				last = max(last, w.lineOf(max(idx.Stop-1, idx.Start)))
			}
		}
	}
	if last < w.next {
		return
	}
	w.gap(first)
	depth := quoteDepth(n)
	st := spaceview.Style{FG: w.theme.Text}
	if depth > 0 {
		st.FG = w.theme.Dim
	}
	w.blocks++
	row := len(w.out)
	for k := max(first, w.next); k <= last; k++ {
		start, end := w.starts[k], w.lineEnd(k)
		cs := w.contentStart(k, depth)
		from := cs
		inner := len(innerItems(n)) > 0
		if k == first {
			marks, _ := w.itemMarkers(n, k)
			if inner || len(marks) > 0 {
				from = max(cs, n.Pos())
			}
		} else if inner {
			from = end - len(strings.TrimLeft(w.src[cs:end], " \t"))
		}
		m := &SourceMap{Lo: start, Hi: end}
		prefix, item := w.prefix(n, k, cs, from, m)
		// A shown definition keeps its literal bytes and the ordinary
		// bare-address and token actions on that text.
		iw := &gmInline{w: w, lines: map[int]*gmLine{}, cur: k, last: from}
		iw.emitPlainText(from, end, inlineCtx{st: st})
		dl := DisplayLine{Text: prefix, Quote: depth > 0, QuoteDepth: depth, BlockIndex: w.blocks, List: item}
		if prefix != "" {
			dl.Pieces = []Piece{{End: len(prefix), Style: st}}
		}
		if lb := iw.lines[k]; lb != nil {
			lb.protectBareAddresses(w.links)
			dl.Text += lb.text.String()
			for _, sp := range lb.spans {
				dl.Pieces = append(dl.Pieces, sp.piece(len(prefix)))
			}
			m.At = append(m.At, shiftUnits(lb.m, len(m.Units))...)
			m.Units = append(m.Units, lb.m.Units...)
		}
		if len(dl.Pieces) == 0 {
			dl.Pieces = []Piece{{Style: st}}
		}
		if strings.Contains(dl.Text, "\t") {
			expandLineTabs(w.wm, &dl, m, nil)
		}
		if w.decorate != nil {
			dl.Pieces = w.decorate(dl.Text, dl.Pieces, w.theme, true)
		}
		w.emit(dl, LineSource{Start: start, End: end, Src: m, ListIndent: len(prefix) - len(strings.TrimLeft(prefix, " "))})
	}
	if w.definitionRows == nil {
		w.definitionRows = map[string]gmDefinitionRows{}
	}
	key := util.ToLinkReference(n.Label.Bytes(w.b))
	if _, ok := w.definitionRows[key]; !ok {
		rows := gmDefinitionRows{start: row, end: len(w.out), destination: n.Destination.Index().Start, sourceStart: w.starts[first]}
		if row < len(w.out) && w.out[row].List.Content > 0 {
			marks, _ := w.itemMarkers(n, first)
			if len(marks) > 0 {
				rows.item = w.itemsAt(n, marks[len(marks)-1:])[0]
				if rows.item != nil {
					if w.definitionItemEnds == nil {
						w.definitionItemEnds = map[*ast.ListItem]int{}
						w.definitionTextRows = map[int]*ast.ListItem{}
					}
					w.definitionItemEnds[rows.item] = len(w.out)
				}
			}
		}
		w.definitionRows[key] = rows
	}
	w.trackDefinitionItem(n, row)
	w.next = last + 1
}

type gmDefinitionRows struct {
	start, end  int
	destination int
	sourceStart int
	item        *ast.ListItem // if the first definition row holds this item's marker
}

// Track the visible rows that belong to a list item whose marker may be
// hidden along with its definition. A direct text block can share its row.
func (w *gmWalker) trackDefinitionItem(n ast.Node, from int) {
	if len(w.definitionItemEnds) == 0 {
		return
	}
	for p := n.Parent(); p != nil; p = p.Parent() {
		item, ok := p.(*ast.ListItem)
		if !ok {
			continue
		}
		if _, ok := w.definitionItemEnds[item]; !ok {
			continue
		}
		w.definitionItemEnds[item] = len(w.out)
		if n.Parent() != item {
			continue
		}
		switch n.(type) {
		case *ast.Paragraph, *ast.Heading, *ast.LinkReferenceDefinition:
			for i := from; i < len(w.out); i++ {
				if w.out[i].BlockIndex == w.blocks && !w.out[i].Decor && w.out[i].Text != "" {
					w.definitionTextRows[i] = item
					break
				}
			}
		}
	}
}

func (w *gmWalker) hideUsedDefinitions() {
	type marker struct {
		rows   gmDefinitionRows
		line   DisplayLine
		source LineSource
	}
	var markers []marker
	for key, rows := range w.definitionRows {
		used := w.rec.usedDefinitions[key] || w.rec.usedDefinitionOffsets[rows.destination]
		if refs := w.references; refs != nil {
			used = refs.hiddenDefinitions[rows.sourceStart]
		}
		if !used {
			continue
		}
		if rows.item != nil {
			m := marker{rows: rows, line: w.out[rows.start]}
			if w.srcs != nil {
				m.source = (*w.srcs)[rows.start]
				m.source.HiddenDefinition = true
			}
			markers = append(markers, m)
		}
		for i := rows.start; i < rows.end; i++ {
			line := w.out[i]
			w.out[i] = DisplayLine{Decor: true, Hidden: true, Quote: line.Quote, QuoteDepth: line.QuoteDepth, Pieces: []Piece{{Style: spaceview.Style{FG: w.theme.Text}}}}
			if w.srcs != nil {
				(*w.srcs)[i].Src = nil
				(*w.srcs)[i].ListIndent = 0
				(*w.srcs)[i].HiddenDefinition = i == rows.start
			}
		}
	}
	slices.SortFunc(markers, func(a, b marker) int { return a.rows.start - b.rows.start })
	for _, m := range markers {
		w.keepDefinitionMarker(m.rows, m.line, m.source)
	}
}

// Keep a hidden definition's list marker with its first visible text, or
// on a marker-only row when the next block cannot share it (or the item is
// otherwise empty). Preserve the source of the marker and of that text.
func (w *gmWalker) keepDefinitionMarker(rows gmDefinitionRows, marker DisplayLine, source LineSource) {
	prefix := marker.Text[:marker.List.Content]
	style := marker.Pieces[0].Style
	for i := rows.end; i < w.definitionItemEnds[rows.item]; i++ {
		line := &w.out[i]
		if line.Hidden || line.Text == "" && !line.Decor {
			continue
		}
		if w.definitionTextRows[i] == rows.item && line.List.Content == 0 && line.QuoteDepth == marker.QuoteDepth {
			trim := w.wm.StringWidth(prefix)
			if line.Heading > 0 {
				trim = 0 // heading text carries no generated indentation
				style.FG, style.Bold = HeadingColor(w.theme, line.Heading), true
			}
			if strings.HasPrefix(line.Text, strings.Repeat(" ", trim)) {
				w.mergeDefinitionMarker(i, marker.List, prefix, style, trim, source)
				// The marker's row now stands for the rows above it.
				for k := rows.end; k < i; k++ {
					w.out[k].Decor, w.out[k].Hidden = true, true
				}
				return
			}
		}
		break
	}
	// The definition was the only thing in the item, or the next block
	// needs its own row. Keep the marker as an ordinary empty item.
	prefix = strings.TrimRight(prefix, " ")
	marker.Text, marker.List.Content = prefix, len(prefix)
	marker.Pieces = []Piece{{End: len(prefix), Style: style}}
	marker.BlockIndex = 0
	w.out[rows.start] = marker
	if w.srcs != nil {
		source.Src.At = source.Src.At[:len(prefix)]
		source.End = source.Src.EndOf(len(prefix) - 1)
		source.Src.Hi = source.End
		(*w.srcs)[rows.start] = source
	}
}

func (w *gmWalker) mergeDefinitionMarker(row int, item ListItem, prefix string, style spaceview.Style, trim int, marker LineSource) {
	line := &w.out[row]
	delta := len(prefix) - trim
	pieces := []Piece{{End: len(prefix), Style: style}}
	for _, p := range line.Pieces {
		if p.End <= trim {
			continue
		}
		p.Start, p.End = max(p.Start, trim)+delta, p.End+delta
		pieces = append(pieces, p)
	}
	line.Text, line.Pieces, line.List = prefix+line.Text[trim:], mergePieces(pieces), item
	if w.srcs == nil {
		return
	}
	source := &(*w.srcs)[row]
	m := &SourceMap{Lo: marker.Src.Lo, Hi: source.Src.Hi, At: slices.Clone(marker.Src.At[:len(prefix)]), Units: slices.Clone(marker.Src.Units)}
	m.At = append(m.At, shiftUnits(&SourceMap{At: source.Src.At[trim:]}, len(m.Units))...)
	m.Units = append(m.Units, source.Src.Units...)
	source.Start, source.Src = marker.Start, m
	source.ListIndent = len(prefix) - len(strings.TrimLeft(prefix, " "))
}

// codeText is a code block line's text as shown: its segment with the
// columns Goldmark kept as padding, without the line ending.
func (w *gmWalker) codeText(seg text.Segment) (string, int) {
	s := w.src[seg.Start:min(seg.Stop, len(w.src))]
	s = strings.TrimSuffix(s, "\n")
	return strings.Repeat(" ", seg.Padding) + s, seg.Padding
}

func (w *gmWalker) fence(n *ast.CodeBlock) {
	pos := max(n.Pos(), 0)
	k := w.lineOf(pos)
	if k < w.next {
		return
	}
	w.gap(k)
	w.markerLine(n, k)
	w.blocks++
	w.fences++
	depth := quoteDepth(n)
	card := spaceview.Style{FG: w.theme.Dim, BG: CodeCard(w.theme)}
	at, end := w.starts[k], w.lineEnd(k)
	marker := FenceMarker(w.src[pos:end])
	info := decodeInfo(strings.TrimSpace(w.src[min(pos+len(marker), end):end]))
	opener := len(w.out)
	openerDL := DisplayLine{Text: info, Fence: FenceOpen, Decor: true, Quote: depth > 0, QuoteDepth: depth, Nested: inContainer(n), BlockIndex: w.blocks}
	openerDL.Pieces = []Piece{{End: len(info), Style: card}}
	w.emit(openerDL, LineSource{Start: at, End: end, Fence: w.fences})
	openerSrcs := 0
	if w.srcs != nil {
		openerSrcs = len(*w.srcs)
	}
	w.next = k + 1
	lang, hl := syntaxFor(info), hlState{}
	var block strings.Builder
	segs := n.Value.Segments()
	st := spaceview.Style{FG: w.theme.Text, BG: CodeCard(w.theme)}
	for _, seg := range segs {
		lk := w.lineOf(seg.Start)
		if lk < w.next {
			continue
		}
		w.gap(lk)
		shown, pad := w.codeText(seg)
		rawContent := w.src[w.contentStart(lk, depth):w.lineEnd(lk)]
		block.WriteString(rawContent)
		if lk < len(w.starts)-1 {
			block.WriteByte('\n')
		}
		var tabs *SourceMap
		if w.srcs != nil {
			tabs = &SourceMap{Hi: len(shown)}
		}
		dl := DisplayLine{Code: true, Quote: depth > 0, QuoteDepth: depth, BlockIndex: w.blocks}
		dl.Text = ExpandTabsMap(w.wm, shown, tabs)
		dl.Pieces, hl = highlightLine(lang, dl.Text, hl, st, w.theme)
		ls := LineSource{Start: w.starts[lk], End: w.lineEnd(lk), Fence: w.fences}
		if tabs != nil {
			lead := &SourceMap{Hi: len(shown)}
			if pad > 0 {
				lead.Add(shown[:pad], w.src, seg.Start, seg.Start)
			}
			lead.Add(shown[pad:], w.src, seg.Start, seg.Start+len(shown)-pad)
			ls.Src = tabs.Then(lead)
			ls.Src.Lo, ls.Src.Hi = w.starts[lk], w.lineEnd(lk)
		}
		w.emit(dl, ls)
		w.next = lk + 1
	}
	closeAt, closed := w.rec.fenceClose[n]
	if !closed {
		// An unclosed fence runs to the end of its container; the empty
		// line after a final line break is not code (CommonMark 4.5).
		w.out[opener].Block = block.String()
		return
	}
	ck := w.lineOf(closeAt)
	w.gap(ck)
	cat, cend := w.starts[ck], w.lineEnd(ck)
	w.out[opener].Block = block.String()
	var note string
	var cmd *CommandCard
	if c, ok := w.cards[at]; ok && !w.out[opener].Nested && w.out[opener].Text == CommandInfo && fenceLine(w.out[opener].Block) == c.fence {
		cmd = &c
		written, _ := singleLine(w.out[opener].Block)
		w.out[opener].Block = c.Line // Copy copies the command as typed
		if c.Line == written {
			c.Line = "" // the card already shows it
		}
	}
	dl := DisplayLine{Fence: FenceClose, Decor: true, Quote: depth > 0, QuoteDepth: depth, BlockIndex: w.blocks, Pieces: []Piece{{Style: card}}}
	if w.diagrams != nil && w.out[opener].MermaidFence() {
		if d, ok := w.diagrams(w.out[opener].Block); ok {
			note = d.Note
			if d.Pending {
				w.out = w.out[:opener+1]
				if w.srcs != nil {
					*w.srcs = (*w.srcs)[:openerSrcs]
				}
			} else if len(d.Lines) > 0 {
				w.out = drawDiagram(w.out, opener, w.fences, d, w.theme, w.srcs, openerSrcs, cat)
			}
			if d.Controls.ID != "" {
				w.out[opener].DiagramID, dl.DiagramID = d.Controls.ID, d.Controls.ID
				w.out = append(w.out, diagramControlLine(d.Controls, w.theme))
				if w.srcs != nil {
					*w.srcs = append(*w.srcs, LineSource{Start: cat, End: cat, Fence: w.fences})
				}
			}
		}
	}
	w.emit(dl, LineSource{Start: cat, End: cend, Fence: w.fences})
	if note != "" {
		// One reason row after the card: shown, never copied.
		w.emit(DisplayLine{Text: note, Decor: true, Pieces: []Piece{{End: len(note), Style: spaceview.Style{FG: w.theme.Dim, Italic: true}}}}, LineSource{Start: cend, End: cend})
	}
	if cmd != nil {
		w.out = appendCommandRows(w.out, w.srcs, cend, *cmd, w.theme)
		for i := opener; i < len(w.out); i++ {
			w.out[i].Card = cmd.Watch
		}
	}
	w.next = ck + 1
}

func (w *gmWalker) indented(n *ast.CodeBlock) {
	segs := n.Value.Segments()
	if len(segs) == 0 {
		return
	}
	k := w.lineOf(segs[0].Start)
	if k < w.next {
		return
	}
	w.gap(k)
	w.markerLine(n, k)
	w.blocks++
	depth := quoteDepth(n)
	frame := spaceview.Style{FG: w.theme.Dim, BG: CodeCard(w.theme)}
	opener := len(w.out)
	w.emit(DisplayLine{Decor: true, Fence: FenceOpen, Quote: depth > 0, QuoteDepth: depth, BlockIndex: w.blocks, Pieces: []Piece{{Style: frame}}}, LineSource{Start: w.starts[k], End: w.starts[k]})
	var code strings.Builder
	last := k
	for _, seg := range segs {
		lk := w.lineOf(seg.Start)
		if lk < w.next {
			continue
		}
		w.gap(lk)
		shown, pad := w.codeText(seg)
		var tabs *SourceMap
		if w.srcs != nil {
			tabs = &SourceMap{Hi: len(shown)}
		}
		dl := DisplayLine{Code: true, Quote: depth > 0, QuoteDepth: depth, BlockIndex: w.blocks}
		dl.Text = ExpandTabsMap(w.wm, shown, tabs)
		dl.Pieces = []Piece{{End: len(dl.Text), Style: spaceview.Style{FG: w.theme.Text, BG: CodeCard(w.theme)}}}
		ls := LineSource{Start: w.starts[lk], End: w.lineEnd(lk)}
		if tabs != nil {
			lead := &SourceMap{Hi: len(shown)}
			if pad > 0 {
				lead.Add(shown[:pad], w.src, seg.Start, seg.Start)
			}
			lead.Add(shown[pad:], w.src, seg.Start, seg.Start+len(shown)-pad)
			ls.Src = tabs.Then(lead)
			ls.Src.Lo, ls.Src.Hi = w.starts[lk], w.lineEnd(lk)
		}
		w.emit(dl, ls)
		code.WriteString(dl.Text + "\n")
		w.next, last = lk+1, lk
	}
	w.out[opener].Block = strings.TrimSuffix(code.String(), "\n")
	end := w.lineEnd(last)
	w.emit(DisplayLine{Decor: true, Fence: FenceClose, Quote: depth > 0, QuoteDepth: depth, BlockIndex: w.blocks, Pieces: []Piece{{Style: frame}}}, LineSource{Start: end, End: end})
}

// html shows an HTML block by the tolerant rules: a closed comment is
// hidden (text after its end shown as it is), an unclosed one stays text,
// and other lines show their text with the recognized tags applied.
func (w *gmWalker) html(n *ast.HTMLBlock) {
	segs := n.Value.Segments()
	if len(segs) == 0 {
		return
	}
	first := w.lineOf(segs[0].Start)
	last := w.lineOf(max(segs[len(segs)-1].Stop-1, segs[len(segs)-1].Start))
	if last < w.next {
		return
	}
	w.gap(first)
	w.markerLine(n, first)
	// After a list item's marker row, the first line shows spaces where the
	// marker was: the marker is not shown twice, and the block keeps its
	// source column like the lines after it.
	afterMarker := -1
	if marks, _ := w.itemMarkers(n, first); len(marks) > 0 {
		afterMarker = segs[0].Start
	}
	depth := quoteDepth(n)
	body := n.Value.Str(w.b)
	comment := n.HTMLBlockKind == ast.HTMLBlockKind2 && strings.Contains(body, "-->")
	w.blocks++
	for k := max(first, w.next); k <= last; k++ {
		cs := w.contentStart(k, depth)
		line := w.src[cs:w.lineEnd(k)]
		if k == first && afterMarker > cs && afterMarker <= w.lineEnd(k) {
			// Same length, so each byte keeps its source offset; a TAB
			// stays a TAB, as on the following lines.
			line = strings.Map(func(r rune) rune {
				if r == '\t' {
					return r
				}
				return ' '
			}, w.src[cs:afterMarker]) + w.src[afterMarker:w.lineEnd(k)]
		}
		if comment {
			dl := commentLine(w.wm, line, k == first, k == last, cs, w.theme, w.srcs)
			dl.Quote, dl.QuoteDepth = depth > 0, depth
			if w.srcs != nil {
				ls := &(*w.srcs)[len(*w.srcs)-1]
				ls.Start = w.starts[k]
				if ls.Src != nil {
					ls.Src.Lo = w.starts[k]
				}
			}
			if !dl.Hidden {
				dl.BlockIndex = w.blocks
			}
			w.out = append(w.out, dl)
			continue
		}
		w.tagLine(line, cs, k, depth)
	}
	w.next = last + 1
}

// tagLine shows one line of raw HTML: its text without the recognized tags,
// styled by them, literal and opaque otherwise.
func (w *gmWalker) tagLine(line string, at, k, depth int) {
	st := spaceview.Style{FG: w.theme.Text}
	if depth > 0 {
		st.FG = w.theme.Dim
	}
	strip := stripTags(line)
	shown := line
	var lead *SourceMap
	if w.srcs != nil {
		lead = &SourceMap{Hi: len(line)}
		lead.Add(line, line, 0, len(line))
	}
	if strip.tags {
		shown = strip.text
		lead = strip.src
	}
	var tabs *SourceMap
	if w.srcs != nil || strip.tags {
		tabs = &SourceMap{Hi: len(shown)}
	}
	dl := DisplayLine{Quote: depth > 0, QuoteDepth: depth, BlockIndex: w.blocks}
	dl.Text = ExpandTabsMap(w.wm, shown, tabs)
	dl.Pieces = []Piece{{End: len(dl.Text), Style: st, Opaque: true}}
	var breaks []int
	if strip.tags {
		dl.Pieces = styleTags(dl.Pieces, tabs, strip.styles, w.theme)
		for _, b := range strip.breaks {
			breaks = append(breaks, displayAt(tabs, b))
		}
		if len(breaks) == 0 && strings.TrimSpace(dl.Text) == "" {
			dl.Decor, dl.Hidden = true, true
			dl.BlockIndex = 0
		}
	}
	ls := LineSource{Start: w.starts[k], End: w.lineEnd(k)}
	if w.srcs != nil {
		ls.Src = tabs.Then(lead).Shift(at)
		ls.Src.Lo = w.starts[k]
	}
	parts, partSrcs := splitAtBreaks(dl, ls, breaks, w.srcs != nil)
	w.out = append(w.out, parts...)
	if w.srcs != nil {
		*w.srcs = append(*w.srcs, partSrcs...)
	}
}

func (w *gmWalker) table(n *gmTable) {
	if len(n.Rows) == 0 {
		return
	}
	first := w.lineOf(n.Rows[0].Start)
	if first < w.next {
		return
	}
	w.gap(first)
	w.markerLine(n, first)
	w.blocks++
	depth := quoteDepth(n)
	rows := make([]string, len(n.Rows))
	for i, seg := range n.Rows {
		rows[i] = strings.TrimRight(w.src[seg.Start:min(seg.Stop, len(w.src))], "\n")
	}
	record := &gmRecord{definitions: w.rec.definitions}
	if len(record.definitions) > 0 {
		record.usedDefinitions = map[string]bool{}
	}
	table, count := tableLines(w.wm, rows, w.theme, w.decorate, w.links, w.images, w.markFormat, record)
	if table != nil && count == len(rows) {
		for key := range record.usedDefinitions {
			w.rec.usedDefinitions[key] = true
		}
		last := w.lineOf(n.Rows[len(n.Rows)-1].Start)
		blank := func(k int) bool {
			_, rest := quoteMarkers(w.raw(k))
			return strings.TrimSpace(rest) == ""
		}
		table[0].Table.SpaceBefore = first > 0 && !blank(first-1)
		table[0].Table.SpaceAfter = last+1 < len(w.starts) && !blank(last+1)
		for i := range table {
			table[i].Quote, table[i].QuoteDepth = depth > 0, depth
			table[i].BlockIndex = w.blocks
		}
		w.out = append(w.out, table...)
		if w.srcs != nil {
			for i, seg := range n.Rows {
				k := w.lineOf(seg.Start)
				*w.srcs = append(*w.srcs, LineSource{Start: w.starts[k], End: w.lineEnd(k)})
				if i == 1 {
					// The rule is the delimiter row's display line.
					continue
				}
			}
		}
		w.next = last + 1
		return
	}
	// A refused table: its lines as text, the first explaining why.
	for i, seg := range n.Rows {
		k := w.lineOf(seg.Start)
		if k < w.next {
			continue
		}
		w.gap(k)
		cs := w.contentStart(k, depth)
		line := w.src[cs:w.lineEnd(k)]
		var tabs *SourceMap
		if w.srcs != nil {
			tabs = &SourceMap{Hi: len(line)}
		}
		dl := DisplayLine{Quote: depth > 0, QuoteDepth: depth, BlockIndex: w.blocks, TableLimit: i == 0}
		dl.Text = ExpandTabsMap(w.wm, line, tabs)
		dl.Pieces = []Piece{{End: len(dl.Text), Style: spaceview.Style{FG: w.theme.Text}}}
		ls := LineSource{Start: w.starts[k], End: w.lineEnd(k)}
		if tabs != nil {
			ls.Src = tabs.Shift(cs)
			ls.Src.Lo = w.starts[k]
		}
		w.emit(dl, ls)
		w.next = k + 1
	}
}

// gmLine is one source line's inline content as it is built.
type gmLine struct {
	text          strings.Builder
	spans         []Span
	bareAddresses []bareAddress
	m             *SourceMap
	breaks        []int
	tags          bool // a recognized tag was dropped
	// join is a dropped closing tag's start, joined to the next character
	// as one unit (-1: none).
	join int
}

// dropTag records a recognized tag src[from:to] that shows nothing. As the
// line reader did, an opening tag joins the character before it and a
// closing one the character after it, so a selection inside the tagged text
// quotes it bare while a whole line quotes its tags.
func (lb *gmLine) dropTag(from, to int, closing bool) {
	lb.tags = true
	if closing {
		if lb.join < 0 {
			lb.join = from
		}
		return
	}
	text := lb.text.String()
	if text == "" {
		return
	}
	_, size := utf8.DecodeLastRuneInString(text)
	k := len(text) - size
	lo := lb.m.StartOf(k)
	if lb.join >= 0 {
		lo, lb.join = min(lo, lb.join), -1
	}
	lb.m.Units = append(lb.m.Units, [2]int{lo, to})
	for i := k; i < len(text); i++ {
		lb.m.At[i] = -len(lb.m.Units)
	}
}

func (sp Span) piece(off int) Piece {
	p := Piece{Start: sp.Start + off, End: sp.End + off, Style: sp.Style, Code: sp.Code, Strike: sp.Strike, Auto: sp.Auto, Opaque: sp.Opaque, Echo: sp.Echo}
	if sp.Classified {
		p.Act = sp.Act
	} else if sp.Link != "" {
		p.Act = Action{Kind: IntentURL, Value: sp.Link}
	}
	return p
}

// bareAddress holds a candidate until its complete visible row is known.
type bareAddress struct {
	span  int
	dest  string
	style spaceview.Style
}

// A bare URL must not act on a prefix of a longer URL that the rendered
// line appears to show. Removed markup and escapes can join the URL to
// the following text. Evaluate each visible whitespace-delimited run once;
// a projected line break and normal trailing punctuation end the address.
func (lb *gmLine) protectBareAddresses(policy LinkPolicy) {
	if len(lb.bareAddresses) == 0 {
		return
	}
	text := lb.text.String()
	start, end, visibleEnd := 0, 0, 0
	for _, bare := range lb.bareAddresses {
		sp := &lb.spans[bare.span]
		if sp.Start >= end {
			start, end = sp.Start, len(text)
			if k := sort.SearchInts(lb.breaks, sp.End); k < len(lb.breaks) {
				end = lb.breaks[k]
			}
			if k := strings.IndexFunc(text[sp.End:end], unicode.IsSpace); k >= 0 {
				end = sp.End + k
			}
			visibleEnd = sp.End
			if end > sp.End {
				visibleEnd = start + len(TrimURL(text[:start], text[start:end]))
			}
		}
		if sp.Start == start && visibleEnd <= sp.End {
			sp.Act = addressAction(AddressURL, text[sp.Start:sp.End], bare.dest, policy)
			if sp.Act.Kind != IntentNone {
				sp.Style = bare.style
				sp.Link = bare.dest
			}
		}
	}
}

// gmInline walks one block's inline nodes into its lines.
type gmInline struct {
	w       *gmWalker
	lines   map[int]*gmLine
	cur     int // the line of the last emitted text
	actions int // count of emitted runs with an action
	last    int // the source offset after the last emitted text
	// joined maps a source line a code span continued onto to the line the
	// span started on: CommonMark turns a code span's line endings into
	// spaces, so its lines show as one.
	joined map[int]int
}

// root is the line source line k's text shows on.
func (iw *gmInline) root(k int) int {
	if r, ok := iw.joined[k]; ok {
		return r
	}
	return k
}

// inlineCtx is what an inline node inherits from those around it.
type inlineCtx struct {
	st     spaceview.Style
	strike bool
	opaque bool
	act    *Action // the enclosing link's action
	link   string
	unit   [2]int // map everything as this one source unit, when unit[1] > 0
	tags   []byte // open recognized tag styles
}

func (w *gmWalker) inlines(n ast.Node, st spaceview.Style, first int) (map[int]*gmLine, map[int]int) {
	iw := &gmInline{w: w, lines: map[int]*gmLine{}, cur: first, last: w.starts[first], joined: map[int]int{}}
	iw.children(n, inlineCtx{st: st})
	keys := make([]int, 0, len(iw.lines))
	for k, line := range iw.lines {
		if len(line.bareAddresses) > 0 {
			keys = append(keys, k)
		}
	}
	sort.Ints(keys)
	for _, k := range keys {
		iw.lines[k].protectBareAddresses(w.links)
	}
	return iw.lines, iw.joined
}

func (iw *gmInline) line(k int) *gmLine {
	lb := iw.lines[k]
	if lb == nil {
		lb = &gmLine{m: &SourceMap{}, join: -1}
		iw.lines[k] = lb
	}
	return lb
}

// emit writes text shown for src[from:to] (from < 0: text with no source,
// at the current place).
func (iw *gmInline) emit(text string, sp Span, from, to int, ctx inlineCtx) {
	if text == "" {
		return
	}
	if from >= 0 {
		iw.cur = iw.root(iw.w.lineOf(from))
	} else {
		from, to = iw.last, iw.last
	}
	sp.Style = tagStyled(sp.Style, ctx.tags, iw.w.theme)
	if sp.Act.Kind != IntentNone {
		iw.actions++
	}
	lb := iw.line(iw.cur)
	sp.Start = lb.text.Len()
	lb.text.WriteString(text)
	sp.End = lb.text.Len()
	lb.spans = append(lb.spans, sp)
	switch {
	case ctx.unit[1] > 0:
		addUnit(lb.m, len(text), ctx.unit[0], ctx.unit[1])
	case lb.join >= 0 && from < to && iw.w.src[from:to] == text:
		_, size := utf8.DecodeRuneInString(text)
		lb.m.Units = append(lb.m.Units, [2]int{lb.join, from + size})
		for range size {
			lb.m.At = append(lb.m.At, -len(lb.m.Units))
		}
		lb.m.Add(text[size:], iw.w.src, from+size, to)
	default:
		lb.m.Add(text, iw.w.src, from, to)
	}
	lb.join = -1
	iw.last = to
}

// addUnit maps n bytes to the source unit [from, to), joining the unit
// written just before when it is the same.
func addUnit(m *SourceMap, n, from, to int) {
	u := len(m.Units)
	if u == 0 || m.Units[u-1] != [2]int{from, to} || len(m.At) == 0 || m.At[len(m.At)-1] != -u {
		m.Units = append(m.Units, [2]int{from, to})
		u = len(m.Units)
	}
	for range n {
		m.At = append(m.At, -u)
	}
}

func tagStyled(st spaceview.Style, tags []byte, theme spaceview.Theme) spaceview.Style {
	for _, t := range tags {
		switch t {
		case 'b':
			st.Bold = true
		case 'i':
			st.Italic = true
		case 'c':
			st.FG = theme.Brand
		}
	}
	return st
}

func (iw *gmInline) span(ctx inlineCtx) Span {
	sp := Span{Style: ctx.st, Strike: ctx.strike, Opaque: ctx.opaque}
	if ctx.act != nil {
		sp.Act, sp.Classified, sp.Link = *ctx.act, true, ctx.link
	}
	return sp
}

func (iw *gmInline) children(n ast.Node, ctx inlineCtx) {
	pairs := iw.tagPairs(n)
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		if raw, ok := c.(*ast.RawHTML); ok {
			if t, ok := pairs[c]; ok {
				if t.closing {
					if len(ctx.tags) > 0 {
						ctx.tags = ctx.tags[:len(ctx.tags)-1]
					}
				} else {
					ctx.tags = append(append([]byte(nil), ctx.tags...), pairTags[t.name])
				}
				idx := raw.Value.Index()
				iw.line(iw.w.lineOf(idx.Start)).dropTag(idx.Start, idx.Stop, t.closing)
				continue
			}
		}
		iw.node(c, ctx)
	}
}

// tagPairs matches the recognized pair tags among n's children, on one
// line, innermost first.
func (iw *gmInline) tagPairs(n ast.Node) map[ast.Node]tagToken {
	var pairs map[ast.Node]tagToken
	var stack []ast.Node
	var names []tagToken
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		raw, ok := c.(*ast.RawHTML)
		if !ok {
			continue
		}
		t, ok := bareTag(raw.Value.Str(iw.w.b))
		if !ok {
			continue
		}
		if _, pair := pairTags[t.name]; !pair {
			continue
		}
		if !t.closing {
			stack, names = append(stack, c), append(names, t)
			continue
		}
		if k := len(stack) - 1; k >= 0 && names[k].name == t.name && iw.w.lineOf(stack[k].Pos()) == iw.w.lineOf(c.Pos()) {
			if pairs == nil {
				pairs = map[ast.Node]tagToken{}
			}
			pairs[stack[k]], pairs[c] = names[k], t
			stack, names = stack[:k], names[:k]
		}
	}
	return pairs
}

// bareTag reads a tag with no attribute: <name>, </name>, <name/>.
func bareTag(s string) (tagToken, bool) {
	if len(s) < 3 || s[0] != '<' || s[len(s)-1] != '>' {
		return tagToken{}, false
	}
	body := s[1 : len(s)-1]
	t := tagToken{}
	if strings.HasPrefix(body, "/") {
		t.closing, body = true, body[1:]
	}
	body = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(body), "/"))
	if body == "" || strings.ContainsFunc(body, func(r rune) bool { return !unicode.IsLetter(r) }) {
		return tagToken{}, false
	}
	t.name = strings.ToLower(body)
	return t, true
}

func (iw *gmInline) node(n ast.Node, ctx inlineCtx) {
	src := iw.w.src
	switch n := n.(type) {
	case *ast.Text:
		iw.text(n.Value, ctx)
	case *ast.CodeSpan:
		iw.code(n, ctx)
	case *ast.Emphasis:
		ctx.st.Italic = true
		iw.children(n, ctx)
	case *ast.Strong:
		ctx.st.Bold = true
		iw.children(n, ctx)
	case *ast.Link:
		iw.link(n, ctx)
	case *ast.Image:
		iw.image(n, ctx)
	case *ast.AutoLink:
		iw.autolink(n, ctx)
	case *ast.RawHTML:
		iw.rawHTML(n, ctx)
	default:
		if n.Kind() == east.KindStrikethrough {
			ctx.strike = true
		}
		if n.HasChildren() {
			iw.children(n, ctx)
		}
	}
	_ = src
}

// text writes a text value: runs as they are, each escape and entity as the
// one unit it decodes from.
func (iw *gmInline) text(v text.SingleLineValue, ctx inlineCtx) {
	src := iw.w.b
	if v.IsOwned() {
		iw.emit(cleanDecoded(v.Value(src)), iw.span(ctx), -1, -1, ctx)
		return
	}
	idx := v.Index()
	raw := iw.w.src[idx.Start:idx.Stop]
	plain := 0
	flush := func(i int) {
		if i > plain {
			iw.emitPlainText(idx.Start+plain, idx.Start+i, ctx)
		}
	}
	for i := 0; i < len(raw); {
		switch {
		case !ctx.opaque && iw.w.rec.literalAddresses[idx.Start+i] > idx.Start+i:
			end := iw.w.rec.literalAddresses[idx.Start+i] - idx.Start
			if end <= len(raw) {
				flush(i)
				address := raw[i:end]
				iw.emitAddress(address, address, AddressURL, false, idx.Start+i, idx.Start+end, ctx)
				i, plain = end, end
				continue
			}
		case raw[i] == '\\' && i+1 < len(raw) && isASCIIPunct(raw[i+1]):
			flush(i)
			sp := iw.span(ctx)
			sp.Opaque = true
			iw.emit(raw[i+1:i+2], sp, idx.Start+i, idx.Start+i+2, ctx)
			i += 2
			plain = i
			continue
		case raw[i] == '&':
			if end := entityEnd(raw, i); end > 0 {
				decoded := cleanDecoded(string(text.NewDecoder().Decode([]byte(raw[i:end]))))
				if decoded != raw[i:end] {
					flush(i)
					sp := iw.span(ctx)
					sp.Opaque = true
					if decoded == "" {
						decoded = "�"
					}
					iw.emit(decoded, sp, idx.Start+i, idx.Start+end, ctx)
					i = end
					plain = i
					continue
				}
			}
		}
		i++
	}
	flush(len(raw))
}

// emitPlainText recognizes the bare HTTP(S) addresses of the original view,
// including inside a bracket left unmatched by the link parser. Only
// literal text can contribute the candidate; the visible-address guard also
// checks adjoining decoded text and hidden markup.
func (iw *gmInline) emitPlainText(from, to int, ctx inlineCtx) {
	src := iw.w.src
	start := from
	for at := from; !ctx.opaque && at < to; {
		next := strings.Index(src[at:to], "http")
		if next < 0 {
			break
		}
		at += next
		end, url, ok := URLAt(src[from:to], at-from)
		if !ok {
			at += len("http")
			continue
		}
		iw.emit(src[start:at], iw.span(ctx), start, at, ctx)
		iw.emitAddress(url, url, AddressURL, false, at, at+len(url), ctx)
		start, at = at+len(url), from+end
	}
	iw.emit(src[start:to], iw.span(ctx), start, to, ctx)
}

// entityEnd is the end of an entity reference at raw[i] ('&'), or 0.
func entityEnd(raw string, i int) int {
	for j := i + 1; j < len(raw) && j-i <= 40; j++ {
		c := raw[j]
		switch {
		case c == ';':
			if j == i+1 {
				return 0
			}
			return j + 1
		case c == '#' && j == i+1, c >= '0' && c <= '9', c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z':
		default:
			return 0
		}
	}
	return 0
}

func isASCIIPunct(c byte) bool {
	return c >= '!' && c <= '/' || c >= ':' && c <= '@' || c >= '[' && c <= '`' || c >= '{' && c <= '~'
}

// decodeInfo is a fence's info string as CommonMark reads it: backslash
// escapes and character references decoded, as in prose (CM 24, 34), with
// every other byte as written. A special fence (a command card, choices,
// an outcome or a drawing) is one whose info word is typed exactly, never
// one that only decodes to it: such a word is shown as typed, so every
// recognizer reading the opener's text reads what the sender typed.
func decodeInfo(raw string) string {
	if d := decodeInfoText(raw); !specialInfo(d) {
		return d
	}
	return raw
}

// specialInfo reports an info string that makes a fence special.
func specialInfo(info string) bool {
	return info == CommandInfo || info == ChoicesInfo || IsChoiceOutcomeFence(info) || IsMermaid(info)
}

func decodeInfoText(raw string) string {
	if !strings.ContainsAny(raw, "\\&") {
		return raw
	}
	var b strings.Builder
	for i := 0; i < len(raw); {
		switch {
		case raw[i] == '\\' && i+1 < len(raw) && isASCIIPunct(raw[i+1]):
			b.WriteByte(raw[i+1])
			i += 2
			continue
		case raw[i] == '&':
			if end := entityEnd(raw, i); end > 0 {
				b.WriteString(cleanDecoded(string(text.NewDecoder().Decode([]byte(raw[i:end])))))
				i = end
				continue
			}
		}
		b.WriteByte(raw[i])
		i++
	}
	return b.String()
}

// cleanDecoded shows the whitespace a decoded reference names as a space
// and any other control as U+FFFD, so no reference adds a line or a
// terminal control.
func cleanDecoded(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t' || r == '\r' || r == '\f' || r == '\v':
			return ' '
		case unicode.IsControl(r):
			return '\uFFFD'
		}
		return r
	}, s)
}

func (iw *gmInline) code(n *ast.CodeSpan, ctx inlineCtx) {
	src := iw.w.src
	idxs := n.Value.Indices()
	sp := iw.span(ctx)
	// Code keeps the emphasis around it, on the code shade: a span of only
	// spaces stays visible. It adds no padding cells; a wrapped span is
	// shaded on each row it reaches, and a selection replaces the shade.
	sp.Style = spaceview.Style{FG: iw.w.theme.Brand, BG: CodeCard(iw.w.theme), Bold: ctx.st.Bold, Italic: ctx.st.Italic}
	sp.Style.Underline = ctx.st.Underline
	sp.Code, sp.Opaque = true, true
	if n.Value.IsOwned() {
		iw.emit(n.Value.Value(iw.w.b), sp, -1, -1, ctx)
		return
	}
	var all strings.Builder
	for _, x := range idxs {
		all.WriteString(src[x.Start:x.Stop])
	}
	b := all.String()
	trim := len(b) >= 2 && strings.TrimSpace(b) != "" && isSpaceOrLF(b[0]) && isSpaceOrLF(b[len(b)-1])
	if len(idxs) > 0 {
		// Every line the span continues onto, its closing backticks' line
		// included, shows on the line it starts on.
		end := idxs[len(idxs)-1]
		bottom := iw.w.lineOf(end.Start)
		if end.Stop > end.Start && src[end.Stop-1] == '\n' {
			bottom = iw.w.lineOf(end.Stop)
		}
		top := iw.root(iw.w.lineOf(idxs[0].Start))
		for k := iw.w.lineOf(idxs[0].Start) + 1; k <= bottom; k++ {
			iw.joined[k] = top
		}
	}
	for i, x := range idxs {
		s, e := x.Start, x.Stop
		if trim && i == 0 {
			s++
		}
		if trim && i == len(idxs)-1 {
			e--
		}
		ending := -1 // a line ending inside the span, shown as a space
		for e > s && src[e-1] == '\n' {
			e--
			ending = e
		}
		for iw.w.cell && s < e {
			// In a table cell an escaped pipe is a pipe, in code too (GFM
			// 0.29 example 200).
			at := strings.Index(src[s:e], "\\|")
			if at < 0 {
				break
			}
			if at > 0 {
				iw.emit(src[s:s+at], sp, s, s+at, ctx)
			}
			iw.emit("|", sp, s+at, s+at+2, ctx)
			s += at + 2
		}
		if s < e {
			iw.emit(src[s:e], sp, s, e, ctx)
		}
		if ending >= 0 {
			iw.emit(" ", sp, ending, ending+1, ctx)
		}
	}
}

func isSpaceOrLF(c byte) bool { return c == ' ' || c == '\n' }

// plainText is the text of n's descendants as shown, without markup.
func (iw *gmInline) plainText(n ast.Node) string {
	src := iw.w.b
	var b strings.Builder
	_ = ast.Walk(n, func(c ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering || c == n {
			return ast.WalkContinue, nil
		}
		switch c := c.(type) {
		case *ast.Text:
			b.WriteString(c.Value.Value(src))
			if c.SoftLineBreak() || c.HardLineBreak() {
				b.WriteByte('\n')
			}
		case *ast.CodeSpan:
			b.WriteString(c.Value.Value(src))
		case *ast.AutoLink:
			b.WriteString(c.Label.Value(src))
		case *ast.RawHTML:
			b.WriteString(c.Value.Str(src))
		}
		return ast.WalkContinue, nil
	})
	return b.String()
}

// visibleLinkLabel projects a message link's label using the same inline
// rendering as the final label. Hidden tags cannot disguise another reference.
func (iw *gmInline) visibleLinkLabel(n ast.Node) string {
	first := iw.w.lineOf(n.Pos())
	label := &gmInline{w: iw.w, lines: map[int]*gmLine{}, cur: first, last: n.Pos(), joined: map[int]int{}}
	label.children(n, inlineCtx{opaque: true})
	keys := make([]int, 0, len(label.lines))
	for k := range label.lines {
		keys = append(keys, k)
	}
	sort.Ints(keys)
	var words []string
	for _, k := range keys {
		line := label.lines[k]
		text, at := line.text.String(), 0
		for _, br := range line.breaks {
			words = append(words, text[at:br])
			at = br
		}
		words = append(words, text[at:])
	}
	return strings.Join(words, " ")
}

// childSpan is the source range of n's children, or (to, to).
func childSpan(n ast.Node, to int) (int, int) {
	lo, hi := -1, -1
	_ = ast.Walk(n, func(c ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering || c == n {
			return ast.WalkContinue, nil
		}
		var idx []text.Index
		switch c := c.(type) {
		case *ast.Text:
			if !c.Value.IsOwned() {
				idx = []text.Index{c.Value.Index()}
			}
		case *ast.CodeSpan:
			if !c.Value.IsOwned() {
				idx = c.Value.Indices()
			}
		case *ast.RawHTML:
			if !c.Value.IsOwned() {
				idx = c.Value.Indices()
			}
		case *ast.AutoLink:
			if !c.Text.IsOwned() {
				idx = []text.Index{c.Text.Index()}
			}
		}
		for _, x := range idx {
			if lo < 0 || x.Start < lo {
				lo = x.Start
			}
			hi = max(hi, x.Stop)
		}
		return ast.WalkContinue, nil
	})
	if lo < 0 {
		return to, to
	}
	return lo, hi
}

// labelEnd is the ']' closing a link's label: the first one at or after
// the label's last child.
func labelEnd(src string, start, after, end int) int {
	for i := max(after, start+1); i < end; i++ {
		if src[i] == '\\' {
			i++
			continue
		}
		if src[i] == ']' {
			return i
		}
	}
	return end
}

func (iw *gmInline) link(n *ast.Link, ctx inlineCtx) {
	src := iw.w.src
	start := n.Pos()
	end, ok := iw.w.rec.linkEnd[n]
	if !ok || start < 0 {
		iw.children(n, ctx)
		return
	}
	end = min(end, len(src))
	_, hi := childSpan(n, start+1)
	close := labelEnd(src, start, hi, end)
	srcBytes := iw.w.b
	dest := n.Destination.Value(srcBytes)
	rawDest := n.Destination.Str(srcBytes)
	label := ""
	if messageURI(dest) || messageURI(rawDest) {
		label = iw.visibleLinkLabel(n)
	}
	labelSource := src[min(start+1, close):close]
	if labelSource == "" {
		// A link with an empty label shows its destination once as plain
		// text, with no action (PLAN §3, CommonMark 0.31.2 example 484); with
		// no destination either it shows nothing (example 487).
		if dest := cleanDecoded(dest); dest != "" {
			iw.emit(dest, Span{Style: ctx.st, Classified: true, Strike: ctx.strike, Opaque: true}, start, end, inlineCtx{unit: [2]int{start, end}})
		}
		iw.last = end
		return
	}
	actions := iw.actions
	shape, act := linkShape(LinkInfo{Label: label, LabelSource: labelSource, Dest: dest, RawDest: rawDest, At: start}, iw.w.links)
	linkStyle := spaceview.Style{FG: iw.w.theme.Label, Underline: true}
	dim := ctx.st
	dim.FG = iw.w.theme.Dim
	inner := ctx
	inner.opaque = true
	switch {
	case shape == ShapeToken && act.Kind == IntentNone:
		inner.unit = [2]int{start, end}
		iw.children(n, inner)
	case shape == ShapeLabel || shape == ShapeToken:
		inner.st = withLink(ctx.st, linkStyle)
		inner.act, inner.link, inner.unit = &act, dest, [2]int{start, end}
		iw.children(n, inner)
	case shape == ShapeTarget:
		iw.children(n, inner)
		target := ctx.st
		if act.Kind == IntentMessage {
			target = withLink(ctx.st, linkStyle)
		}
		echo := Span{Style: dim, Classified: true, Opaque: true, Echo: true, Strike: ctx.strike}
		iw.emit(" (", echo, close, close, ctx)
		t := echo
		t.Style, t.Act, t.Link = target, act, dest
		iw.emit(cleanDecoded(dest), t, close, end, inlineCtx{unit: [2]int{close, end}})
		iw.emit(")", echo, end, end, ctx)
	default:
		st := linkStyle
		if iw.w.links != nil || messageURI(dest) || messageURI(rawDest) {
			st = ctx.st
		}
		inner.st = withLink(ctx.st, st)
		inner.act, inner.link = &act, dest
		iw.children(n, inner)
		echo := Span{Style: dim, Link: dest, Act: act, Classified: true, Opaque: true, Echo: true, Strike: ctx.strike}
		iw.emit(" ("+cleanDecoded(dest)+")", echo, close, end, inlineCtx{unit: [2]int{close, end}})
	}
	if act.Kind != IntentNone && iw.actions > actions {
		iw.useReference(n, n.Reference, n.Destination)
	}
	iw.last = end
}

// useReference records the actual definition Goldmark resolved. Native
// references retain the destination's source position. When a cell or an
// excerpt receives owned definitions, the context records the resolved name.
func (iw *gmInline) useReference(node ast.Node, ref *ast.ReferenceLink, dest text.SingleLineValue) {
	if ref == nil {
		return
	}
	rec := iw.w.rec
	if !dest.IsOwned() {
		if rec.usedDefinitionOffsets != nil {
			rec.usedDefinitionOffsets[dest.Index().Start] = true
		}
	} else if key := rec.referenceByLink[node]; key != "" && rec.usedDefinitions != nil {
		rec.usedDefinitions[key] = true
	}
}

// withLink is a label's style: the link's colour and underline over the
// emphasis around it.
func withLink(st, link spaceview.Style) spaceview.Style {
	st.FG, st.Underline = link.FG, link.Underline
	return st
}

func (iw *gmInline) image(n *ast.Image, ctx inlineCtx) {
	src := iw.w.src
	start := n.Pos()
	end, ok := iw.w.rec.linkEnd[n]
	if !ok || start < 0 {
		iw.children(n, ctx)
		return
	}
	end = min(end, len(src))
	if ctx.strike {
		// Struck pictures stay literal, with no picture or link action.
		sp := iw.span(ctx)
		sp.Opaque = true
		iw.emit(src[start:end], sp, start, end, ctx)
		return
	}
	srcBytes := iw.w.b
	dest := n.Destination.Value(srcBytes)
	alt := cleanDecoded(iw.plainText(n))
	if ctx.opaque {
		// A picture in a link is its caption, with the enclosing link's
		// action and source unit. It has no separate Show action.
		if strings.TrimSpace(alt) == "" {
			alt = pictureCaption
		}
		iw.emit("▣ "+alt, iw.span(ctx), start, end, ctx)
		return
	}
	images := iw.w.images
	if images != nil {
		if strings.ContainsFunc(dest, unicode.IsControl) {
			iw.picture(start, end, dest, alt, Action{}, ctx)
			iw.last = end
			return
		}
		if scheme, _, ok := strings.Cut(dest, "://"); ok && strings.EqualFold(scheme, "yoloctl") {
			if _, ok := ParseArtifactLocator(dest); !ok {
				// A malformed reserved locator stays literal.
				iw.emit(src[start:end], Span{Style: ctx.st, Opaque: true}, start, end, ctx)
				iw.last = end
				return
			}
		}
		if act, picture := images(Picture{Destination: dest, Alt: alt}); picture {
			iw.picture(start, end, dest, alt, act, ctx)
			if act.Kind == IntentLocalFile || act.Kind == IntentImage {
				iw.useReference(n, n.Reference, n.Destination)
			}
			iw.last = end
			return
		}
	}
	// Not a picture: the reference stays the link it is, after its '!'.
	iw.emit("!", Span{Style: ctx.st}, start, start+1, ctx)
	link := ast.NewLink(n.Destination)
	link.Reference = n.Reference
	link.SetPos(start + 1)
	for c := n.FirstChild(); c != nil; {
		next := c.NextSibling()
		n.RemoveChild(c)
		link.AppendChild(c)
		c = next
	}
	iw.w.rec.linkEnd[link] = end
	if key := iw.w.rec.referenceByLink[n]; key != "" {
		iw.w.rec.referenceByLink[link] = key
	}
	iw.link(link, ctx)
}

func (iw *gmInline) picture(start, end int, url, alt string, act Action, ctx inlineCtx) {
	if strings.TrimSpace(alt) == "" {
		alt = pictureCaption
		if strings.HasPrefix(url, ArtifactPrefix) {
			alt = "Posted image"
		}
	}
	unit := inlineCtx{unit: [2]int{start, end}, tags: ctx.tags}
	st := ctx.st
	caption := Action{}
	switch {
	case act.Kind == IntentNone && act.Value != "":
		caption = act // admitted as a link would be
	case act.Kind == IntentImage:
		caption = act // shown: the caption locates the frame
	}
	iw.emit("▣ "+alt, Span{Style: st, Link: url, Act: caption, Classified: true, Opaque: true}, start, end, unit)
	link := spaceview.Style{FG: iw.w.theme.Label, Underline: true}
	switch act.Kind {
	case IntentLocalFile:
		iw.emit(" ", Span{Style: st, Classified: true, Opaque: true}, start, end, unit)
		iw.emit("[Show]", Span{Style: link, Link: url, Act: Action{Kind: IntentImage, Value: act.Value, Extra: act.Extra}, Classified: true, Opaque: true}, start, end, unit)
	case IntentImageUnavailable:
		iw.emit(" · posted image unavailable", Span{Style: spaceview.Style{FG: iw.w.theme.Dim}, Classified: true, Opaque: true}, start, end, unit)
	}
}

func (iw *gmInline) autolink(n *ast.AutoLink, ctx inlineCtx) {
	src := iw.w.b
	label := n.Label.Value(src)
	dest := n.Destination.Value(src)
	angle := false
	from, to := -1, -1
	if !n.Label.IsOwned() {
		idx := n.Label.Index()
		from, to = idx.Start, idx.Stop
		angle = from > 0 && iw.w.src[from-1] == '<'
	}
	kind := AddressOther
	lower := strings.ToLower(dest)
	switch {
	case strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "http://"):
		kind = AddressURL
		if !angle && strings.HasPrefix(strings.ToLower(label), "www.") {
			kind = AddressWWW
		}
	case strings.HasPrefix(lower, "mailto:") && !strings.HasPrefix(strings.ToLower(label), "mailto:"):
		kind = AddressEmail
	}
	if !angle && kind == AddressURL && from >= 0 {
		before := iw.w.src[iw.w.starts[iw.w.lineOf(from)]:from]
		trimmed := TrimURL(before, label)
		if len(trimmed) < len(label) {
			end := from + len(trimmed)
			iw.emitAddress(trimmed, trimmed, kind, false, from, end, ctx)
			iw.emit(label[len(trimmed):], iw.span(ctx), end, to, ctx)
			return
		}
	}
	iw.emitAddress(label, dest, kind, angle, from, to, ctx)
}

func (iw *gmInline) emitAddress(label, dest string, kind AddressKind, angle bool, from, to int, ctx inlineCtx) {
	sp := iw.span(ctx)
	sp.Opaque, sp.Auto, sp.Classified = true, angle, true
	pending := !angle && !ctx.opaque && kind == AddressURL && label != ""
	if !ctx.opaque && !pending {
		sp.Act = addressAction(kind, label, dest, iw.w.links)
		if sp.Act.Kind != IntentNone {
			sp.Style = withLink(ctx.st, spaceview.Style{FG: iw.w.theme.Label, Underline: true})
			sp.Link = dest
		}
	}
	iw.emit(label, sp, from, to, ctx)
	if pending {
		lb := iw.line(iw.cur)
		style := tagStyled(withLink(ctx.st, spaceview.Style{FG: iw.w.theme.Label, Underline: true}), ctx.tags, iw.w.theme)
		lb.bareAddresses = append(lb.bareAddresses, bareAddress{span: len(lb.spans) - 1, dest: dest, style: style})
	}
}

func (iw *gmInline) rawHTML(n *ast.RawHTML, ctx inlineCtx) {
	src := iw.w.b
	s := n.Value.Str(src)
	idx := n.Value.Index()
	if strings.HasPrefix(s, "<!--") {
		iw.line(iw.w.lineOf(idx.Start)).dropTag(idx.Start, idx.Stop, false)
		iw.last = idx.Stop
		return // a comment closed on its line is hidden
	}
	if t, ok := bareTag(s); ok {
		switch t.name {
		case "br":
			lb := iw.line(iw.w.lineOf(idx.Start))
			lb.dropTag(idx.Start, idx.Stop, false)
			lb.breaks = append(lb.breaks, lb.text.Len())
			iw.last = idx.Stop
			return
		case "details", "summary":
			iw.line(iw.w.lineOf(idx.Start)).dropTag(idx.Start, idx.Stop, t.closing)
			iw.last = idx.Stop
			return
		}
	}
	// Any other markup stays literal and inert, line by line.
	for _, x := range n.Value.Indices() {
		e := x.Stop
		for e > x.Start && iw.w.src[e-1] == '\n' {
			e--
		}
		if x.Start < e {
			iw.emit(iw.w.src[x.Start:e], Span{Style: ctx.st, Opaque: true}, x.Start, e, ctx)
		}
	}
}

// expandLineTabs shows a line's TABs as the spaces up to the next multiple
// of 4 columns, as the line reader did before reading inline Markdown: the
// pieces, breaks and source map follow the moved bytes, each TAB's spaces
// one unit of the TAB.
func expandLineTabs(wm ansi.Method, dl *DisplayLine, m *SourceMap, breaks []int) []int {
	old := dl.Text
	pos := make([]int, len(old)+1)
	var b strings.Builder
	var at []int
	units := m.Units
	x := 0
	for i := 0; i < len(old); {
		g, w := ansi.FirstGraphemeCluster(old[i:], wm)
		for k := range len(g) {
			pos[i+k] = b.Len() + k
		}
		if g == "\t" {
			w = 4 - x%4
			var u int
			if a := m.At[i]; a >= 0 {
				units = append(units, [2]int{a, a + 1})
				u = -len(units)
			} else {
				u = a
			}
			for range w {
				at = append(at, u)
			}
			b.WriteString(strings.Repeat(" ", w))
		} else {
			b.WriteString(g)
			at = append(at, m.At[i:i+len(g)]...)
		}
		i += len(g)
		x += w
	}
	pos[len(old)] = b.Len()
	dl.Text = b.String()
	for k := range dl.Pieces {
		dl.Pieces[k].Start, dl.Pieces[k].End = pos[dl.Pieces[k].Start], pos[dl.Pieces[k].End]
	}
	if dl.List.Content > 0 {
		dl.List.Marker, dl.List.Content = pos[dl.List.Marker], pos[dl.List.Content]
	}
	for k := range breaks {
		breaks[k] = pos[breaks[k]]
	}
	m.At, m.Units = at, units
	return breaks
}

// mappedEnd is the end of the last source byte a map shows.
func mappedEnd(m *SourceMap) int {
	end := m.Lo
	for _, a := range m.At {
		if a >= 0 {
			end = max(end, a+1)
		} else {
			end = max(end, m.Units[-1-a][1])
		}
	}
	return end
}
