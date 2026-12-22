package markdownview_test

import (
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// expectHTML converts an example's published HTML into the blocks a reader
// should see. It parses the HTML as inert data, the way a browser builds
// the document, and never runs a Markdown parser: raw HTML in the example
// counts as the elements and text a browser shows for it.
//
// exactHeadings is false while the renderer reports heading levels only by
// their appearance; then levels that look alike share one class.
//
// spacedLineFeeds reads a line feed in the text as a browser shows it, a
// space, not as a soft break; see encodedLineFeed.
func expectHTML(fragment string, exactHeadings, spacedLineFeeds bool) ([]obsBlock, error) {
	body := &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body}
	nodes, err := html.ParseFragment(strings.NewReader(fragment), body)
	if err != nil {
		return nil, err
	}
	e := &expecter{exactHeadings: exactHeadings, spacedLineFeeds: spacedLineFeeds}
	for _, n := range nodes {
		e.node(n, obsMarks{})
	}
	e.flush()
	return e.blocks, nil
}

type expectItem struct {
	marker  string
	started bool
}

// encodedLineFeed finds a line feed written as a character reference. The
// published HTML writes it as a plain line feed, the same as a soft break,
// so the expectation cannot tell them apart; in an example that writes one,
// every line feed in the text reads as the space a browser shows (CM 39).
var encodedLineFeed = regexp.MustCompile(`&#0*10;|&#[xX]0*[aA];|&NewLine;`)

type expecter struct {
	exactHeadings   bool
	spacedLineFeeds bool
	blocks          []obsBlock
	quote           int
	items           []*expectItem
	// text is the inline content of the open paragraph; kind is "" while
	// that paragraph is implicit (text directly in a container).
	text []obsChar
	kind string
}

// blockAtoms are the elements that start and end a block. Everything else
// is inline: its text joins the surrounding paragraph.
var blockAtoms = map[atom.Atom]bool{
	atom.Address: true, atom.Article: true, atom.Aside: true, atom.Blockquote: true,
	atom.Center: true, atom.Details: true, atom.Dialog: true, atom.Dd: true, atom.Div: true,
	atom.Dl: true, atom.Dt: true, atom.Fieldset: true, atom.Figcaption: true, atom.Figure: true,
	atom.Footer: true, atom.Form: true, atom.H1: true, atom.H2: true, atom.H3: true, atom.H4: true,
	atom.H5: true, atom.H6: true, atom.Header: true, atom.Hr: true, atom.Li: true, atom.Main: true,
	atom.Menu: true, atom.Nav: true, atom.Ol: true, atom.P: true, atom.Pre: true, atom.Section: true,
	atom.Summary: true, atom.Table: true, atom.Ul: true,
}

func (e *expecter) prefix() (int, []string) {
	items := make([]string, len(e.items))
	for i, item := range e.items {
		if item.started {
			items[i] = "·"
		} else {
			items[i] = item.marker
		}
	}
	return e.quote, items
}

// emit appends a block in the current containers; it is the first block of
// every enclosing item that has none yet.
func (e *expecter) emit(b obsBlock) {
	b.quote, b.items = e.prefix()
	for _, item := range e.items {
		item.started = true
	}
	e.blocks = append(e.blocks, b)
}

// flush ends the open paragraph. A paragraph or heading with only
// whitespace (the newlines between block tags, or an empty <h1></h1>) shows
// nothing but spacing, which is not observed, so it is no block.
func (e *expecter) flush() {
	text, kind := e.text, e.kind
	e.text, e.kind = nil, ""
	if kind == "" {
		kind = "p"
	}
	if blank(text) {
		return
	}
	e.emit(obsBlock{kind: kind, text: text})
}

func (e *expecter) heading(a atom.Atom) string {
	level := int(a.String()[1] - '0')
	if e.exactHeadings {
		return "h" + strconv.Itoa(level)
	}
	return headingClass(level)
}

// headingClass names the levels the terminal shows alike: levels 1 and 4–6
// in the accent colour, 2 in bold body text, 3 in the label colour.
func headingClass(level int) string {
	switch level {
	case 2:
		return "h2"
	case 3:
		return "h3"
	}
	return "h1/4-6"
}

func (e *expecter) node(n *html.Node, m obsMarks) {
	switch n.Type {
	case html.TextNode:
		text := n.Data
		if e.spacedLineFeeds {
			text = strings.ReplaceAll(text, "\n", " ")
		}
		e.text = append(e.text, plainChars(text, m)...)
		return
	case html.ElementNode:
	default:
		return // comments, doctypes
	}
	switch n.DataAtom {
	case atom.Head, atom.Script, atom.Style, atom.Title, atom.Template, atom.Textarea:
		return // not shown by a browser as document text
	case atom.Br:
		e.text = append(e.text, obsChar{'\n', m})
		return
	case atom.Img:
		m.image = normalizeDestination(htmlAttr(n, "src"))
		alt := htmlAttr(n, "alt")
		if alt == "" {
			alt = string(emptyLabel)
		}
		e.text = append(e.text, plainChars(alt, m)...)
		return
	case atom.Input:
		if htmlAttr(n, "type") == "checkbox" {
			box := "[ ]"
			for _, a := range n.Attr {
				if a.Key == "checked" {
					box = "[x]"
				}
			}
			e.text = append(e.text, plainChars(box, m)...)
		}
		return
	case atom.Hr:
		e.flush()
		e.emit(obsBlock{kind: "hr"})
		return
	case atom.Pre:
		e.flush()
		info := ""
		if c := n.FirstChild; c != nil && c.DataAtom == atom.Code {
			for _, class := range strings.Fields(htmlAttr(c, "class")) {
				if v, ok := strings.CutPrefix(class, "language-"); ok {
					info = v
					break
				}
			}
		}
		code := expandTabs(htmlText(n))
		e.emit(obsBlock{kind: "code", info: info, code: strings.TrimSuffix(code, "\n"), noLines: code == ""})
		return
	case atom.Table:
		e.flush()
		e.table(n)
		return
	case atom.Blockquote:
		e.flush()
		e.quote++
		e.children(n, m)
		e.flush()
		e.quote--
		return
	case atom.Ul, atom.Ol:
		e.flush()
		next := 1
		if n.DataAtom == atom.Ol {
			if v, err := strconv.Atoi(htmlAttr(n, "start")); err == nil {
				next = v
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if c.DataAtom != atom.Li {
				e.node(c, m)
				continue
			}
			marker := "-"
			if n.DataAtom == atom.Ol {
				marker = strconv.Itoa(next) + "."
				next++
			}
			item := &expectItem{marker: marker}
			e.items = append(e.items, item)
			e.children(c, m)
			e.flush()
			if !item.started {
				e.emit(obsBlock{kind: "empty"})
			}
			e.items = e.items[:len(e.items)-1]
		}
		return
	case atom.P, atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6:
		e.flush()
		e.kind = "p"
		if n.DataAtom != atom.P {
			e.kind = e.heading(n.DataAtom)
		}
		e.children(n, m)
		if e.kind == "" {
			// A nested block ended this one early; keep what follows it.
			e.kind = "p"
		}
		e.flush()
		return
	case atom.Strong, atom.B:
		m.bold = true
	case atom.Em, atom.I:
		m.italic = true
	case atom.Del, atom.S, atom.Strike:
		m.strike = true
	case atom.Code, atom.Kbd:
		m.code = true
	case atom.A:
		// A link without text shows nothing in a browser, so it adds
		// nothing here either.
		for _, a := range n.Attr {
			if a.Key == "href" {
				m.link = normalizeDestination(a.Val)
			}
		}
	}
	if blockAtoms[n.DataAtom] {
		e.flush()
		e.children(n, m)
		e.flush()
		return
	}
	e.children(n, m)
}

func (e *expecter) children(n *html.Node, m obsMarks) {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		e.node(c, m)
	}
}

// table emits one block per row, with each cell's inline content and the
// column alignment: l, c or r.
func (e *expecter) table(n *html.Node) {
	var rows func(*html.Node)
	rows = func(p *html.Node) {
		for c := p.FirstChild; c != nil; c = c.NextSibling {
			if c.DataAtom != atom.Tr {
				rows(c)
				continue
			}
			kind := "td"
			var align strings.Builder
			var cells [][]obsChar
			for cell := c.FirstChild; cell != nil; cell = cell.NextSibling {
				if cell.DataAtom != atom.Th && cell.DataAtom != atom.Td {
					continue
				}
				if cell.DataAtom == atom.Th {
					kind = "th"
				}
				switch htmlAttr(cell, "align") {
				case "center":
					align.WriteByte('c')
				case "right":
					align.WriteByte('r')
				default:
					align.WriteByte('l')
				}
				cells = append(cells, e.cell(cell))
			}
			if len(cells) > 0 {
				e.emit(obsBlock{kind: kind, info: align.String(), cells: cells})
			}
		}
	}
	rows(n)
}

// cell is a table cell's inline content. A cell of raw HTML can hold
// blocks; their text joins the cell's, one line each.
func (e *expecter) cell(n *html.Node) []obsChar {
	sub := &expecter{exactHeadings: e.exactHeadings, spacedLineFeeds: e.spacedLineFeeds}
	sub.children(n, obsMarks{})
	sub.flush()
	var text []obsChar
	for _, b := range sub.blocks {
		if len(text) > 0 {
			text = append(text, obsChar{'\n', obsMarks{}})
		}
		switch b.kind {
		case "code":
			text = append(text, plainChars(b.code, obsMarks{code: true})...)
		default:
			text = append(text, b.text...)
			for _, c := range b.cells {
				text = append(text, c...)
			}
		}
	}
	return text
}
