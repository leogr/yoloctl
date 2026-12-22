package markdownview_test

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// conformanceWidth is wide enough that no example wraps a table or a line
// it would not wrap anyway.
const conformanceWidth = 160

// The fields the shared grammar adds to DisplayLine. They are read by name
// so that the same runner measures the parent, which has neither.
var (
	blockIndexField, hasBlockIndex = reflect.TypeOf(markdownview.DisplayLine{}).FieldByName("BlockIndex")
	headingField, hasHeading       = reflect.TypeOf(markdownview.DisplayLine{}).FieldByName("Heading")
	// The blank columns before a quote's bars, and after them before a
	// code card, table or rule: where a block inside a list item is drawn.
	quoteIndentField, hasQuoteIndent = reflect.TypeOf(markdownview.DisplayLine{}).FieldByName("QuoteIndent")
	indentField, hasIndent           = reflect.TypeOf(markdownview.DisplayLine{}).FieldByName("Indent")
)

func lineInt(dl markdownview.DisplayLine, field reflect.StructField, ok bool) int {
	if !ok {
		return 0
	}
	return int(reflect.ValueOf(dl).FieldByIndex(field.Index).Int())
}

// conformanceOptions are the shipping parse options with in-memory
// admission: every explicit destination is recognized as an address, and
// every picture as one shown now, so recognition is measured apart from
// any permission to open it.
func conformanceOptions(theme spaceview.Theme) markdownview.ParseOptions {
	return markdownview.ParseOptions{
		Method: ansi.GraphemeWidth,
		Theme:  theme,
		Links: func(dest string) markdownview.Action {
			return markdownview.Action{Kind: markdownview.IntentURL, Value: dest}
		},
		Images: func(p markdownview.Picture) (markdownview.Action, bool) {
			return markdownview.Action{Kind: markdownview.IntentImage, Value: p.Destination}, true
		},
	}
}

// pictureCaption is the glyph a picture caption starts with: a terminal
// decoration, like a list bullet.
const pictureCaption = "▣ "

// observeRenderer parses and lays out one example and reads back what the
// reader sees: the display lines' text, marks and structure, and the
// painted rows' text and actions.
func observeRenderer(markdown string, theme spaceview.Theme) []obsBlock {
	blocks, _ := observe(markdown, theme)
	return blocks
}

// observe is observeRenderer with the normalizations the reader applied
// (see normalizationSummaries).
func observe(markdown string, theme spaceview.Theme) ([]obsBlock, map[string]bool) {
	opts := conformanceOptions(theme)
	doc := markdownview.Parse(markdown, opts)
	layout := markdownview.Layout(doc, conformanceWidth, markdownview.LayoutOptions{Method: opts.Method, Theme: theme, UnlimitedRows: true})
	r := &reader{theme: theme, lines: doc.Lines, effects: map[string]bool{}}
	r.read()
	r.paint(layout.Rows, opts.Method)
	return r.blocks, r.effects
}

// terminalRows are the rows a person sees for markdown at width: each
// row's text, trailing spaces trimmed.
func terminalRows(markdown string, width int, theme spaceview.Theme) []string {
	opts := conformanceOptions(theme)
	layout := markdownview.Layout(markdownview.Parse(markdown, opts), width, markdownview.LayoutOptions{Method: opts.Method, Theme: theme, UnlimitedRows: true})
	rows := make([]string, 0, len(layout.Rows))
	for _, row := range layout.Rows {
		var b strings.Builder
		for _, run := range row.Runs {
			b.WriteString(run.Text)
		}
		rows = append(rows, strings.TrimRight(b.String(), " "))
	}
	for len(rows) > 0 && rows[len(rows)-1] == "" {
		rows = rows[:len(rows)-1]
	}
	return rows
}

type readItem struct {
	marker, content int // display columns of the item's marker and content
	quote           int // the quote depth the item opened in
	// pending is the item's marker while no block has shown it: the
	// item's first block shows it, or the item is empty when it ends
	// without one. alone is a marker on a row of its own, above that block.
	pending string
	alone   bool
}

// columns is the display width of a line's prefix, tabs expanded.
func columns(prefix string) int { return markdownview.DisplayWidth(ansi.GraphemeWidth, prefix) }

type reader struct {
	theme  spaceview.Theme
	lines  []markdownview.DisplayLine
	blocks []obsBlock
	// effects names the normalizations this reading applied; nil when
	// nobody asks.
	effects map[string]bool
	// The open paragraph or heading: its block index and kind.
	open      bool
	openIndex int
	openKind  string
	quote     int
	items     []readItem
	lastTable *markdownview.TableInfo
}

func (r *reader) closeBlock() { r.open = false }

func (r *reader) note(name string) {
	if r.effects != nil {
		r.effects[name] = true
	}
}

// prefix gives the item markers of a block that starts in the current
// items; marker is the new item's marker, "" when the block continues one.
// An item whose marker stood alone on its row shows it here, followed by
// ⏎: the block starts on the row below its marker.
func (r *reader) prefix(marker string) []string {
	items := make([]string, len(r.items))
	for i := range r.items {
		items[i] = "·"
		if p := r.items[i].pending; p != "" {
			items[i] = p
			if r.items[i].alone {
				items[i] += "⏎"
			}
			r.items[i].pending = ""
		}
	}
	if marker != "" {
		items[len(items)-1] = marker
	}
	return items
}

func (r *reader) emit(b obsBlock, marker string) {
	b.items = r.prefix(marker)
	r.blocks = append(r.blocks, b)
}

// endItem ends the innermost open item; one that showed no block is an
// empty item, its marker alone.
func (r *reader) endItem() {
	last := r.items[len(r.items)-1]
	if last.pending != "" {
		r.items[len(r.items)-1].pending = ""
		items := r.prefix("")
		items[len(items)-1] = last.pending
		r.blocks = append(r.blocks, obsBlock{quote: last.quote, items: items, kind: "empty"})
	}
	r.items = r.items[:len(r.items)-1]
}

// quoteChange ends the items a quote change leaves: those inside a quote
// that ended, and, when a quote starts, those whose content stands right of
// its bars (bar is the blank columns drawn before them).
func (r *reader) quoteChange(depth, bar int) {
	for len(r.items) > 0 && r.items[len(r.items)-1].quote > depth {
		r.endItem()
	}
	if depth > r.quote {
		for len(r.items) > 0 && r.items[len(r.items)-1].content > bar {
			r.endItem()
		}
	}
	r.quote = depth
}

// openItem starts the item whose marker dl shows, after ending the items it
// follows at the same or a deeper marker column, and returns its marker. A
// list that opens an item shows the outer markers first on the same row
// (`• • foo`): each opens its item, and the block shows them all.
func (r *reader) openItem(dl markdownview.DisplayLine) string {
	item := dl.List
	outer := openingMarkers(dl.Text[:item.Marker])
	at := columns(dl.Text[:item.Marker])
	if len(outer) > 0 {
		at = outer[0].marker
	}
	for n := len(r.items); n > 0 && r.items[n-1].quote == dl.QuoteDepth && r.items[n-1].marker >= at; n = len(r.items) {
		r.endItem()
	}
	for _, o := range outer {
		o.quote = dl.QuoteDepth
		o.pending = r.delimiter(o.pending)
		r.items = append(r.items, o)
	}
	content := columns(dl.Text[:item.Content])
	if markerAlone(dl) {
		// A browser puts the content one space after the marker.
		content = columns(strings.TrimRight(dl.Text[:item.Content], " \t")) + 1
	}
	r.items = append(r.items, readItem{marker: columns(dl.Text[:item.Marker]), content: content, quote: dl.QuoteDepth})
	if !item.Ordered {
		return "-"
	}
	// The number as shown: a browser shows the list's count with a full
	// stop.
	return r.delimiter(strings.TrimSpace(dl.Text[item.Marker:item.Content]))
}

// delimiter writes an ordered marker's ) as the full stop HTML implies: the
// published HTML does not keep the delimiter its author wrote, which the
// terminal shows.
func (r *reader) delimiter(marker string) string {
	if digits, ok := strings.CutSuffix(marker, ")"); ok && digits != "" {
		r.note("list-delimiter")
		return digits + "."
	}
	return marker
}

// shadedCode reports whether a line holds a code span with text, even only
// spaces: its shade shows them (leogr's 08:41 rule), so the row is not
// blank.
func shadedCode(dl markdownview.DisplayLine) bool {
	for _, p := range dl.Pieces {
		if p.Code && p.End > p.Start {
			return true
		}
	}
	return false
}

// openingMarkers reads the markers before a line's innermost one: each a
// bullet (•) or a number with its delimiter, followed by spaces.
func openingMarkers(prefix string) []readItem {
	var out []readItem
	i := len(prefix) - len(strings.TrimLeft(prefix, " \t"))
	for i < len(prefix) {
		token, _, _ := strings.Cut(prefix[i:], " ")
		marker := "-"
		if token != "•" {
			digits := strings.TrimRight(token, ".)")
			if len(token)-len(digits) != 1 || digits == "" || strings.Trim(digits, "0123456789") != "" {
				return nil // not markers: the line's own indentation or text
			}
			marker = token
		}
		next := i + len(token)
		next += len(prefix[next:]) - len(strings.TrimLeft(prefix[next:], " "))
		out = append(out, readItem{marker: columns(prefix[:i]), content: columns(prefix[:next]), pending: marker})
		i = next
	}
	return out
}

func hasMarker(dl markdownview.DisplayLine) bool {
	return dl.List.Content > 0 && dl.List.Content <= len(dl.Text)
}

// markerAlone is a list marker with nothing after it on its row.
func markerAlone(dl markdownview.DisplayLine) bool {
	return hasMarker(dl) && strings.Trim(dl.Text[dl.List.Content:], " \t") == "" && !dl.Rule && dl.Fence != markdownview.FenceOpen && dl.Table == nil
}

func (r *reader) read() {
	for k := 0; k < len(r.lines); k++ {
		dl := r.lines[k]
		if dl.Table == nil {
			r.lastTable = nil
		}
		if dl.QuoteDepth != r.quote {
			r.closeBlock()
			r.quoteChange(dl.QuoteDepth, lineInt(dl, quoteIndentField, hasQuoteIndent))
		}
		// A block starts in an item when its marker is on its row, or when
		// its first row is indented to the item's content.
		marker := ""
		if hasMarker(dl) {
			r.closeBlock()
			marker = r.openItem(dl)
			if markerAlone(dl) {
				r.items[len(r.items)-1].pending, r.items[len(r.items)-1].alone = marker, true
				continue
			}
		}
		switch {
		case dl.Hidden:
			r.closeBlock()
		case dl.Rule:
			r.closeBlock()
			r.endItemsUnlessIndented(dl, marker)
			r.emit(obsBlock{quote: dl.QuoteDepth, kind: "hr"}, marker)
		case dl.Fence == markdownview.FenceOpen:
			r.closeBlock()
			r.endItemsUnlessIndented(dl, marker)
			info, _, _ := strings.Cut(strings.TrimSpace(dl.Text[min(dl.List.Content, len(dl.Text)):]), " ")
			var code []string
			for k+1 < len(r.lines) && r.lines[k+1].Code {
				k++
				code = append(code, r.lines[k].Text)
				if strings.Contains(r.lines[k].Text, "\t") {
					r.note("code-tabs")
				}
			}
			r.emit(obsBlock{quote: dl.QuoteDepth, kind: "code", info: info, code: expandTabs(strings.Join(code, "\n")), noLines: len(code) == 0}, marker)
		case dl.Table != nil && dl.Cells != nil:
			r.closeBlock()
			kind := "td"
			if dl.Table != r.lastTable {
				kind = "th"
				r.endItemsUnlessIndented(dl, marker)
			}
			r.lastTable = dl.Table
			marks := r.marks(dl)
			var cells [][]obsChar
			for _, c := range dl.Cells {
				cells = append(cells, charsOf(dl.Text, marks, c[0], c[1]))
			}
			r.emit(obsBlock{quote: dl.QuoteDepth, kind: kind, info: string(dl.Table.Align), cells: cells}, marker)
		case dl.Decor || dl.Code:
			r.closeBlock()
		case strings.Trim(dl.Text, " \t") == "" && !shadedCode(dl):
			r.closeBlock()
		default:
			r.prose(dl, marker)
		}
	}
	for len(r.items) > 0 {
		r.endItem()
	}
}

// endItemsUnlessIndented ends the open items, in the line's quote, that a
// block whose first row is indented less than their content leaves: prose
// by its text's indentation, a code card, rule or table by the blank
// columns drawn before it (Indent).
func (r *reader) endItemsUnlessIndented(dl markdownview.DisplayLine, marker string) {
	if marker != "" {
		return // the block opens its own item
	}
	indent := columns(dl.Text[:len(dl.Text)-len(strings.TrimLeft(dl.Text, " \t"))]) + lineInt(dl, indentField, hasIndent)
	for len(r.items) > 0 {
		last := r.items[len(r.items)-1]
		if last.quote != dl.QuoteDepth || indent >= last.content {
			return
		}
		r.endItem()
	}
}

// prose reads a line of a paragraph, heading or list item. A list item's
// depth comes from its marker's column; a line indented to an open item's
// content continues that item.
func (r *reader) prose(dl markdownview.DisplayLine, marker string) {
	marks := r.marks(dl)
	from := 0
	if marker != "" {
		from = dl.List.Content
	} else if !r.open {
		r.endItemsUnlessIndented(dl, "")
	}
	index := lineInt(dl, blockIndexField, hasBlockIndex)
	kind := r.heading(dl)
	chars := charsOf(dl.Text, marks, from, len(dl.Text))
	r.noteWhitespace(dl, from, chars)
	continues := r.open && marker == "" && kind == "p" && r.openKind == "p"
	if hasBlockIndex && index > 0 {
		continues = r.open && marker == "" && index == r.openIndex
	}
	if continues {
		last := &r.blocks[len(r.blocks)-1]
		if blank(last.text) && !blank(chars) {
			last.leadBreak = true
		}
		// A line break shows no marks: it takes those of its neighbours
		// (normalizeInline).
		last.text = append(last.text, obsChar{'\n', obsMarks{}})
		last.text = append(last.text, chars...)
		return
	}
	r.emit(obsBlock{quote: dl.QuoteDepth, kind: kind, text: chars}, marker)
	r.open, r.openIndex, r.openKind = true, index, kind
}

// noteWhitespace notes prose whitespace the terminal shows as typed and the
// record folds: indentation beyond the open item's content column, or
// several spaces or a tab inside the line (outside code).
func (r *reader) noteWhitespace(dl markdownview.DisplayLine, from int, chars []obsChar) {
	lead := dl.Text[from:]
	indent := columns(lead[:len(lead)-len(strings.TrimLeft(lead, " \t"))])
	base := 0
	if n := len(r.items); n > 0 && from == 0 && r.items[n-1].quote == dl.QuoteDepth {
		base = r.items[n-1].content
	}
	if indent > base {
		r.note("whitespace-as-typed")
		return
	}
	run, tab := 0, false
	for i, c := range chars {
		if asciiSpace(c.r) && !c.m.code {
			run++
			tab = tab || c.r == '\t'
			continue
		}
		if i > run && (run > 1 || tab) {
			r.note("whitespace-as-typed")
			return
		}
		run, tab = 0, false
	}
}

// heading is the line's heading level when the renderer reports one, else
// the class of its appearance: every visible piece that is not code or a
// link is bold in a heading colour. Level 2 is bold body text, the same as
// a bold paragraph, so it is not told apart by appearance.
func (r *reader) heading(dl markdownview.DisplayLine) string {
	if hasHeading {
		if n := lineInt(dl, headingField, hasHeading); n > 0 {
			return "h" + strconv.Itoa(n)
		}
		return "p"
	}
	var fg spaceview.Color
	seen := false
	for _, p := range dl.Pieces {
		if p.Code || p.Act.Kind != markdownview.IntentNone || strings.Trim(dl.Text[max(0, p.Start):min(len(dl.Text), p.End)], " \t") == "" {
			continue
		}
		if !p.Style.Bold || seen && p.Style.FG != fg {
			return "p"
		}
		fg, seen = p.Style.FG, true
	}
	switch {
	case seen && fg == r.theme.Brand:
		return headingClass(1)
	case seen && fg == r.theme.Label:
		return headingClass(3)
	}
	return "p"
}

// byteMarks are the marks of each byte of a line, and whether the byte is
// shown (a picture caption's glyph is not text).
type byteMarks struct {
	m    obsMarks
	drop bool
}

func (r *reader) marks(dl markdownview.DisplayLine) []byteMarks {
	at := make([]byteMarks, len(dl.Text))
	for _, p := range dl.Pieces {
		lo, hi := max(0, p.Start), min(len(dl.Text), p.End)
		if lo >= hi {
			continue
		}
		m := obsMarks{bold: p.Style.Bold, italic: p.Style.Italic, code: p.Code, strike: p.Strike}
		if linkKind(p.Act.Kind) && p.Act.Value != "" && normalizeDestination(p.Act.Value) != p.Act.Value {
			r.note("destination-encoding")
		}
		switch p.Act.Kind {
		case markdownview.IntentURL, markdownview.IntentLocalFile:
			m.link = normalizeDestination(p.Act.Value)
		case markdownview.IntentImage:
			m.image = normalizeDestination(p.Act.Value)
			if strings.HasPrefix(dl.Text[lo:hi], pictureCaption) {
				r.note("picture-caption")
				for k := lo; k < lo+len(pictureCaption); k++ {
					at[k].drop = true
				}
				lo += len(pictureCaption)
			}
		}
		for k := lo; k < hi; k++ {
			at[k].m = m
		}
	}
	return at
}

func charsOf(text string, at []byteMarks, lo, hi int) []obsChar {
	var out []obsChar
	for i := lo; i < hi; {
		r, size := utf8.DecodeRuneInString(text[i:])
		if !at[i].drop {
			out = append(out, obsChar{r, at[i].m})
		}
		i += size
	}
	return out
}

// paint checks the laid-out rows against the display lines: each copyable
// run shows its line's bytes verbatim and carries the action of the text
// under it, the hit test at each of its columns agrees, no decoration
// carries a link's action, and no visible byte is left unpainted. Each
// finding is recorded as a paint block, so it is a difference from every
// expectation.
func (r *reader) paint(rows []markdownview.BodyRow, wm ansi.Method) {
	shown := make([][]bool, len(r.lines))
	for i, dl := range r.lines {
		shown[i] = make([]bool, len(dl.Text))
	}
	var findings []string
	add := func(format string, args ...any) {
		if len(findings) < 8 {
			findings = append(findings, fmt.Sprintf(format, args...))
		}
	}
	for n, row := range rows {
		if row.Line < 0 || row.Line >= len(r.lines) {
			add("row %d names line %d", n, row.Line)
			continue
		}
		dl := r.lines[row.Line]
		col := 0
		for _, run := range row.Runs {
			w := wm.StringWidth(run.Text)
			for c := col; c < col+w; c++ {
				if got := markdownview.ActionAt(wm, row.Runs, c); got != run.Act {
					add("line %d col %d hits %v, its run has %v", row.Line, c, got, run.Act)
					break
				}
			}
			col += w
			if !run.Copy {
				if linkKind(run.Act.Kind) {
					add("line %d decoration %q opens %q", row.Line, run.Text, run.Act.Value)
				}
				continue
			}
			end := run.Start + len(run.Text)
			if run.Start < 0 || end > len(dl.Text) || dl.Text[run.Start:end] != run.Text {
				add("line %d run %q is not its bytes [%d,%d)", row.Line, run.Text, run.Start, end)
				continue
			}
			for k := run.Start; k < end; k++ {
				shown[row.Line][k] = true
				if want := pieceAction(dl, k); want != run.Act {
					add("line %d byte %d shows action %v, its text has %v", row.Line, k, run.Act, want)
					break
				}
			}
		}
	}
	for i, dl := range r.lines {
		if dl.Decor || dl.Hidden {
			continue
		}
		for k, ok := range shown[i] {
			if !ok && dl.Text[k] != ' ' {
				add("line %d byte %d (%q) is not painted", i, k, dl.Text[k:k+1])
				break
			}
		}
	}
	for _, f := range findings {
		r.blocks = append(r.blocks, obsBlock{kind: "paint", info: f})
	}
}

func linkKind(k markdownview.ActionKind) bool {
	return k == markdownview.IntentURL || k == markdownview.IntentLocalFile || k == markdownview.IntentImage
}

// pieceAction is the action of the last piece covering byte k, the one
// drawn on top.
func pieceAction(dl markdownview.DisplayLine, k int) markdownview.Action {
	var act markdownview.Action
	for _, p := range dl.Pieces {
		if p.Start <= k && k < p.End {
			act = p.Act
		}
	}
	return act
}

func blank(chars []obsChar) bool {
	for _, c := range chars {
		// A code span's space shows its shade (leogr's 08:41 rule).
		if !asciiSpace(c.r) || c.m.code {
			return false
		}
	}
	return true
}
