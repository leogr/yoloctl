package markdownview

import (
	"bytes"
	"slices"
	"strings"
	"sync"

	"github.com/yuin/goldmark/v2/ast"
	"github.com/yuin/goldmark/v2/extension"
	"github.com/yuin/goldmark/v2/parser"
	"github.com/yuin/goldmark/v2/text"
	"github.com/yuin/goldmark/v2/util"
)

// The one Markdown grammar (fix-markdown-rendering-all §3): Goldmark v2.1.17
// with its CommonMark parsers registered here once, in its own order
// (parser.NewCommonMark), wrapped where the view needs a position Goldmark
// does not keep, plus GFM strikethrough and autolinks and this package's
// table rule. Recheck these registrations on a dependency update.

// gmRecord is what one parse records beside its tree.
type gmRecord struct {
	literalAddresses map[int]int // original address ranges treated as plain text
	definitions      map[string]parser.LinkDefinition
	usedDefinitions  map[string]bool
	// Native reference destinations point into the defining source line.
	usedDefinitionOffsets map[int]bool
	// Cells and excerpts resolve owned definitions through gmCellContext.
	resolvedReference string
	referenceByLink   map[ast.Node]string
	// Last possible comment closer; one search for the entire document.
	lastCommentClose                         int
	inlineCommentLineEnd, inlineCommentClose int
	// linkEnd is the source offset just after a link or image.
	linkEnd map[ast.Node]int
	// fenceClose is the start of the line that closed a fenced block; a
	// fence missing here ended without a closer.
	fenceClose map[ast.Node]int
	// oneLine is an HTML block the tolerant rules end after its first line.
	oneLine map[ast.Node]bool
	// tableScan tracks the last paragraph examined by the indented-code parser.
	tableScan gmTableScan
}

var gmRecordKey = parser.NewContextKey()

func gmRecordOf(pc parser.Context) *gmRecord {
	r, _ := pc.Get(gmRecordKey).(*gmRecord)
	return r
}

var gmParsers = sync.Pool{New: func() any { return newGMParser() }}

// lazyContinuation is §8's one switch. leogr chose CommonMark's lazy
// continuation (choice 4.2, 2026-12-15): true keeps an unmarked line after a
// paragraph in a quote or list item in that paragraph. false would restore
// the earlier boundary, where that line starts outside the container.
const lazyContinuation = true

func newGMParser() parser.Parser {
	blocks := []util.PrioritizedValue[parser.BlockParser]{
		util.Prioritized(parser.NewSetextHeadingParser(), 100),
		util.Prioritized(parser.NewThematicBreakParser(), 200),
		util.Prioritized(parser.BlockParser(gmDepthParser{parser.NewListParser(), ast.KindList, maxListDepth}), 300),
		util.Prioritized(parser.NewListItemParser(), 400),
		util.Prioritized(parser.BlockParser(gmCodeBlockParser{parser.NewCodeBlockParser()}), 500),
		util.Prioritized(parser.NewATXHeadingParser(), 600),
		util.Prioritized(parser.BlockParser(gmFenceParser{parser.NewFencedCodeBlockParser()}), 700),
		util.Prioritized(parser.BlockParser(gmDepthParser{parser.NewBlockquoteParser(), ast.KindBlockquote, maxQuoteDepth}), 800),
		util.Prioritized(parser.BlockParser(gmHTMLBlockParser{parser.NewHTMLBlockParser()}), 900),
		util.Prioritized(parser.NewParagraphParser(), 1000),
	}
	if !lazyContinuation {
		blocks = append(blocks, util.Prioritized(parser.BlockParser(gmBoundaryParser{parser.NewParagraphParser()}), 990))
	}
	return parser.New(
		parser.WithDefaultParsers(false),
		parser.WithBlockParsers(blocks...),
		parser.WithInlineParsers(
			util.Prioritized(parser.NewCodeSpanParser(), 100),
			util.Prioritized(parser.InlineParser(gmLinkParser{parser.NewLinkParser()}), 200),
			util.Prioritized(parser.NewAutoLinkParser(), 300),
			util.Prioritized(parser.InlineParser(gmRawHTMLParser{parser.NewRawHTMLParser()}), 400),
			util.Prioritized(parser.NewEmphasisParser(), 500),
		),
		parser.WithParagraphTransformers(
			util.Prioritized(parser.LinkReferenceParagraphTransformer, 100),
			util.Prioritized(parser.ParagraphTransformer(gmTableTransformer{}), 200),
		),
		parser.WithExtensions(extension.NewStrikethroughParser(), extension.NewLinkifyParser()),
	)
}

var gmInlineParsers = sync.Pool{New: func() any { return newGMInlineParser() }}

// newGMInlineParser reads text that holds inline Markdown only, such as a
// table cell: no block but the paragraph opens.
func newGMInlineParser() parser.Parser {
	return parser.New(
		parser.WithDefaultParsers(false),
		parser.WithBlockParsers(util.Prioritized(parser.BlockParser(gmCellParagraph{parser.NewParagraphParser()}), 1000)),
		parser.WithInlineParsers(
			util.Prioritized(parser.NewCodeSpanParser(), 100),
			util.Prioritized(parser.InlineParser(gmLinkParser{parser.NewLinkParser()}), 200),
			util.Prioritized(parser.NewAutoLinkParser(), 300),
			util.Prioritized(parser.InlineParser(gmRawHTMLParser{parser.NewRawHTMLParser()}), 400),
			util.Prioritized(parser.NewEmphasisParser(), 500),
		),
		parser.WithExtensions(extension.NewStrikethroughParser(), extension.NewLinkifyParser()),
	)
}

// A cell contains only inline Markdown, even when removing tags leaves
// four or more columns of indentation. Preserve the paragraph in that case.
type gmCellParagraph struct{ parser.BlockParser }

func (gmCellParagraph) CanAcceptIndentedLine() bool { return true }

// gmParse parses the document, repairing split literal addresses where needed.
func gmParse(src []byte, references *ReferenceContext) (ast.Node, *gmRecord) {
	p := gmParsers.Get().(parser.Parser)
	defer gmParsers.Put(p)
	var definitions map[string]parser.LinkDefinition
	if references != nil {
		definitions = references.definitions
	}
	return gmParseWith(p, src, definitions, references != nil)
}

func gmParseWith(p parser.Parser, src []byte, definitions map[string]parser.LinkDefinition, inherited bool) (ast.Node, *gmRecord) {
	parse := func(input []byte) (ast.Node, *gmRecord, parser.Context) {
		rec := &gmRecord{linkEnd: map[ast.Node]int{}, fenceClose: map[ast.Node]int{}, oneLine: map[ast.Node]bool{}, lastCommentClose: bytes.LastIndex(input, []byte("-->")), definitions: definitions}
		pc := parser.NewContext()
		if inherited {
			pc = gmCellContext{Context: pc, definitions: definitions}
		}
		pc.Set(gmRecordKey, rec)
		return p.Parse(input, parser.WithContext(pc)), rec, pc
	}
	doc, rec, pc := parse(src)
	if literal, ranges := gmLiteralAddresses(src, doc); literal != nil {
		repaired, repairRecord, repairContext := parse(literal)
		if sameParsedLinks(rec.linkEnd, repairRecord.linkEnd) {
			doc, rec, pc = repaired, repairRecord, repairContext
			rec.literalAddresses = ranges
		}
	}
	if defs := pc.LinkDefinitions(); rec.definitions == nil && len(defs) > 0 {
		rec.definitions = make(map[string]parser.LinkDefinition, len(defs))
		for _, def := range defs {
			// Use owned, cell-independent definitions. Goldmark's original
			// definition nodes have indexes into the whole document.
			rec.definitions[util.ToLinkReference(def.Label())] = parser.NewLinkDefinition(def.Label(), def.Destination(), def.Title())
		}
	}
	if len(rec.definitions) > 0 {
		rec.usedDefinitions = map[string]bool{}
		rec.usedDefinitionOffsets = map[int]bool{}
	}
	return doc, rec
}

// gmCellContext resolves definitions from the parent document for a cell
// or a quoted excerpt. The original document decides which names resolve.
type gmCellContext struct {
	parser.Context
	definitions map[string]parser.LinkDefinition
}

func (c gmCellContext) LinkDefinition(label string) (parser.LinkDefinition, bool) {
	def, ok := c.definitions[label]
	if ok {
		if r := gmRecordOf(c); r != nil {
			r.resolvedReference = label
		}
	}
	return def, ok
}

func gmParseCell(src []byte, definitions map[string]parser.LinkDefinition) (ast.Node, *gmRecord) {
	p := gmInlineParsers.Get().(parser.Parser)
	defer gmInlineParsers.Put(p)
	return gmParseWith(p, src, definitions, true)
}

// gmLinkParser records where each link and image ends: on success the
// reader's cursor is just past it.
type gmLinkParser struct{ parser.InlineParser }

func (p gmLinkParser) Parse(parent ast.Node, block text.Reader, pc parser.Context) ast.Node {
	r := gmRecordOf(pc)
	if r != nil {
		r.resolvedReference = ""
	}
	n := p.InlineParser.Parse(parent, block, pc)
	switch n.(type) {
	case *ast.Link, *ast.Image:
		if r != nil {
			_, seg := block.Position()
			r.linkEnd[n] = seg.Start
			if r.resolvedReference != "" {
				if r.referenceByLink == nil {
					r.referenceByLink = map[ast.Node]string{}
				}
				r.referenceByLink[n] = r.resolvedReference
			}
		}
	}
	return n
}

// CloseBlock is forwarded so unmatched openers stay text.
func (p gmLinkParser) CloseBlock(parent ast.Node, block text.Reader, pc parser.Context) {
	if cb, ok := p.InlineParser.(parser.CloseBlocker); ok {
		cb.CloseBlock(parent, block, pc)
	}
}

// Nesting caps (leogr 2026-12-15, choice B, and his values): GitHub's 10
// list levels and 256 quote levels. A list or quote nested deeper than its
// cap is not opened, so its markers and everything after them stay text in
// the deepest open container, never dropped (GitHub drops deeper quotes).
// Parse cost grows linearly with depth, about 1.3 µs and 0.8 KB for each
// list level and 0.35 µs for each quote level.
const (
	maxListDepth  = 10
	maxQuoteDepth = 256
)

// gmDepthParser opens its container only while fewer than max of that kind
// enclose the new one. The count walks the parent chain, which the caps keep
// short.
type gmDepthParser struct {
	parser.BlockParser
	kind ast.NodeKind
	max  int
}

func (p gmDepthParser) Open(parent ast.Node, reader text.Reader, pc parser.Context) (ast.Node, parser.State) {
	depth := 0
	for n := parent; n != nil; n = n.Parent() {
		if n.Kind() == p.kind {
			depth++
		}
	}
	if depth >= p.max {
		return nil, parser.NoChildren
	}
	return p.BlockParser.Open(parent, reader, pc)
}

// gmFenceParser records the line that closed a fence, saved before its
// Continue reads it: only an explicit Close marks a matching closer.
type gmFenceParser struct{ parser.BlockParser }

func (p gmFenceParser) Continue(node ast.Node, reader text.Reader, pc parser.Context) parser.State {
	_, seg := reader.PeekLine()
	st := p.BlockParser.Continue(node, reader, pc)
	if st == parser.Close {
		if r := gmRecordOf(pc); r != nil {
			r.fenceClose[node] = seg.Start
		}
	}
	return st
}

// gmHTMLBlockParser keeps the tolerant tags from taking the Markdown that
// follows them: a line that is only tolerant tags (such as <details> or
// <summary>…</summary>) is an HTML block of that one line.
type gmHTMLBlockParser struct{ parser.BlockParser }

func (p gmHTMLBlockParser) Open(parent ast.Node, reader text.Reader, pc parser.Context) (ast.Node, parser.State) {
	line, seg := reader.PeekLine()
	n, st := p.BlockParser.Open(parent, reader, pc)
	if n != nil {
		if r := gmRecordOf(pc); r != nil && (tolerantTagLine(string(line)) || unclosedComment(line, seg.Start, r.lastCommentClose)) {
			r.oneLine[n] = true
		}
	}
	return n, st
}

func (p gmHTMLBlockParser) Continue(node ast.Node, reader text.Reader, pc parser.Context) parser.State {
	if r := gmRecordOf(pc); r != nil && r.oneLine[node] {
		return parser.Close
	}
	return p.BlockParser.Continue(node, reader, pc)
}

// unclosedComment reports a line opening a comment that nothing after it
// closes: it stays text, and the Markdown after it is read as usual.
func unclosedComment(line []byte, start, lastClose int) bool {
	at := bytes.Index(line, []byte("<!--"))
	return at >= 0 && len(bytes.TrimSpace(line[:at])) == 0 && lastClose < start+at+4
}

// tolerantTagLine reports a line whose recognized tags leave no other
// markup: what the tolerant rules hide or style on their own line.
func tolerantTagLine(line string) bool {
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, "<") || strings.HasPrefix(line, "<!--") {
		return false
	}
	strip := stripTags(line)
	if !strip.tags {
		return false
	}
	return !strings.Contains(strip.text, "<")
}

// gmRawHTMLParser keeps an inline comment on its own line: one that does
// not close there stays text.
type gmRawHTMLParser struct{ parser.InlineParser }

func (p gmRawHTMLParser) Parse(parent ast.Node, block text.Reader, pc parser.Context) ast.Node {
	line, seg := block.PeekLine()
	if bytes.HasPrefix(line, []byte("<!--")) {
		if r := gmRecordOf(pc); r != nil {
			// The inline reader advances through this line. Do not search
			// the remaining suffix again at each new comment opener.
			if r.inlineCommentLineEnd != seg.Stop {
				r.inlineCommentLineEnd = seg.Stop
				r.inlineCommentClose = seg.Start + bytes.LastIndex(line, []byte("-->"))
			}
			if r.inlineCommentClose < seg.Start {
				return nil
			}
		} else if !bytes.Contains(line, []byte("-->")) {
			return nil
		}
	}
	return p.InlineParser.Parse(parent, block, pc)
}

// gmTable is a table the transformer found: its source lines (header,
// delimiter, rows), each without its container prefix.
type gmTable struct {
	ast.BaseBlock
	Rows []text.Segment
}

var kindGMTable = ast.NewNodeKind("YoloctlTable")

func (n *gmTable) Kind() ast.NodeKind { return kindGMTable }

func (n *gmTable) Dump(_ []byte) *ast.NodeDump { return ast.NewNodeDump(n, nil) }

// gmTableScan remembers where an active-table check stopped in a paragraph
// so ordinary paragraphs with many indented continuations are scanned once.
type gmTableScan struct {
	paragraph  *ast.Paragraph
	next, base int
	active     bool
}

// gmCodeBlockParser permits indented code to interrupt the paragraph only
// when its last block will be a table. Goldmark then closes the paragraph,
// transforms the table, and parses the entire code block normally.
type gmCodeBlockParser struct{ parser.BlockParser }

func (p gmCodeBlockParser) CanInterruptParagraph() bool { return true }

func (p gmCodeBlockParser) Open(parent ast.Node, reader text.Reader, pc parser.Context) (ast.Node, parser.State) {
	if paragraph, ok := pc.LastOpenedBlock().Node.(*ast.Paragraph); ok {
		rec := gmRecordOf(pc)
		if pc.BlockIndent() < 4 || rec == nil || !rec.tableScan.endsInTable(paragraph, reader) {
			return nil, parser.NoChildren
		}
	}
	return p.BlockParser.Open(parent, reader, pc)
}

func (s *gmTableScan) endsInTable(paragraph *ast.Paragraph, reader text.Reader) bool {
	if s.paragraph != paragraph {
		*s = gmTableScan{paragraph: paragraph, next: 1}
	}
	lines, src := paragraph.Source(), reader.Source()
	s.scan(lines, src)
	if s.active && bytes.HasPrefix(lines[0].Bytes(src), []byte("[")) {
		// The link-reference transformer runs before the table transformer.
		// Check a possible definition prefix without changing the open
		// paragraph or registering definitions ahead of its eventual close.
		probe := ast.NewParagraph()
		probe.SetSource(slices.Clone(lines))
		doc := ast.NewDocument()
		doc.AppendChild(probe)
		parser.LinkReferenceParagraphTransformer.Transform(probe, reader, parser.NewContext())
		if probe.Parent() == nil {
			s.active = false
		} else if len(probe.Source()) != len(lines) {
			remaining := gmTableScan{next: 1}
			remaining.scan(probe.Source(), src)
			s.active, s.base = remaining.active, remaining.base
		}
	}
	return s.active
}

func (s *gmTableScan) scan(lines []text.Segment, src []byte) {
	for ; s.next < len(lines); s.next++ {
		if s.active {
			s.active = continuesTable(src, lines[s.next], s.base)
			continue
		}
		s.base, s.active = tableHeader(src, lines[s.next-1], lines[s.next])
	}
}

func tableColumn(src []byte, line text.Segment) int {
	start := bytes.LastIndexByte(src[:line.Start], '\n') + 1
	return columns(string(src[start:line.Start]), false)
}

func tableRowText(src []byte, line text.Segment) string {
	return strings.TrimRight(string(line.Bytes(src)), "\n")
}

func tableHeader(src []byte, first, second text.Segment) (int, bool) {
	header, ok := TableCells(tableRowText(src, first))
	align, delim := TableAlign(tableRowText(src, second))
	if !ok || !delim || len(align) != len(header) {
		return 0, false
	}
	return min(tableColumn(src, first), tableColumn(src, second)), true
}

func continuesTable(src []byte, line text.Segment, base int) bool {
	return tableColumn(src, line)-base < 4 && TableRow(tableRowText(src, line))
}

// gmTableTransformer splits a paragraph at each valid header and delimiter:
// prose before it stays a paragraph, the table takes every following line
// that does not start another block (TableRow; GFM 202 makes an unpiped line
// a row), and the rest is a new paragraph that may hold further tables.
// One pass over the lines places every piece, so N tables cost one copy of
// the paragraph. The indented-code parser opens code under a table before
// this transformer runs.
type gmTableTransformer struct{}

func (t gmTableTransformer) Transform(node *ast.Paragraph, reader text.Reader, pc parser.Context) {
	src := reader.Source()
	lines := node.Source()
	parent := node.Parent()
	var at ast.Node = node // the last piece placed
	prose, found := 0, false
	for i := 1; i < len(lines); i++ {
		base, ok := tableHeader(src, lines[i-1], lines[i])
		if !ok {
			continue
		}
		// Goldmark trims a paragraph line's indentation; an unmarked line
		// indented 4 or more columns past the table starts indented code,
		// which ends the table in GFM.
		j := i + 1
		for j < len(lines) && continuesTable(src, lines[j], base) {
			j++
		}
		if i-1 > prose {
			between := ast.NewParagraph()
			between.SetSource(slices.Clone(lines[prose : i-1]))
			between.SetPos(lines[prose].Start)
			if prose == 0 {
				between.SetBlankPreviousLines(node.HasBlankPreviousLines())
			}
			parent.InsertAfter(at, between)
			at = between
		}
		table := &gmTable{Rows: slices.Clone(lines[i-1 : j])}
		table.Init(table)
		table.SetPos(lines[i-1].Start)
		parent.InsertAfter(at, table)
		at, prose, found = table, j, true
		i = j // the next header can be the line after the table
	}
	if !found {
		return
	}
	if prose < len(lines) {
		after := ast.NewParagraph()
		after.SetSource(slices.Clone(lines[prose:]))
		parent.InsertAfter(at, after)
	}
	// The parser may be considering a setext underline for the original
	// paragraph. Remove that node so RequireParagraph retries the underline
	// against the new block structure; the earlier prose remains a paragraph.
	parent.RemoveChild(node)
}

// gmBoundaryParser keeps today's boundary (lazyContinuation false): where
// Goldmark would continue a paragraph whose quote or list item the line did
// not continue, it opens a new paragraph at the level that survived. It is
// tried only after every other block failed to open there.
type gmBoundaryParser struct{ parser.BlockParser }

func (p gmBoundaryParser) Trigger() []byte { return nil }

func (p gmBoundaryParser) Open(parent ast.Node, reader text.Reader, pc parser.Context) (ast.Node, parser.State) {
	last := pc.LastOpenedBlock().Node
	if last == nil || !ast.IsParagraph(last) || last.Parent() == parent {
		return nil, parser.NoChildren
	}
	return p.BlockParser.Open(parent, reader, pc)
}

func (p gmBoundaryParser) CanInterruptParagraph() bool { return true }

func (p gmBoundaryParser) CanAcceptIndentedLine() bool { return true }
