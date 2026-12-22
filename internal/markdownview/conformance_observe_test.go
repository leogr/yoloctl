package markdownview_test

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// An observation is what a reader gets from one example, in a form that
// both the published HTML and the terminal renderer can produce: one
// record per block, in reading order. See testdata/conformance/README.md
// for what is compared and what is deliberately left out.

// obsMarks are the inline marks of one character.
type obsMarks struct {
	link, image                string // normalized destination; "" for none
	strike, bold, italic, code bool
}

type obsChar struct {
	r rune
	m obsMarks
}

// emptyLabel stands for a picture with no alt text, which a browser still
// shows, so its marks appear in the record. It never appears in a
// renderer's text.
const emptyLabel = '￼'

// obsBlock is one block: a paragraph, heading, code block, rule, table row
// or empty list item, with the containers it is in.
type obsBlock struct {
	quote int
	// items has one entry per enclosing list item, outermost first: its
	// marker ("-" or the number followed by ".") on the item's first
	// block, "·" on the blocks after it.
	items []string
	kind  string // p, h1…h6 (or a shared appearance class), code, hr, th, td, empty, paint
	info  string // a code block's info word, a table row's alignment, a paint finding
	text  []obsChar
	cells [][]obsChar // table rows
	code  string      // a code block's literal text, its lines joined by \n
	// noLines is a code block without a single line, even an empty one.
	noLines bool
	// leadBreak is a block whose first line shows no text: what follows
	// starts on the next line.
	leadBreak bool
}

func (b obsBlock) String() string {
	var s strings.Builder
	if b.quote > 0 {
		s.WriteString(strings.Repeat(">", b.quote))
		s.WriteByte(' ')
	}
	for _, item := range b.items {
		s.WriteString(item)
		s.WriteByte(' ')
	}
	s.WriteString(b.kind)
	switch b.kind {
	case "hr", "empty":
		return s.String()
	case "paint":
		s.WriteString(": ")
		s.WriteString(b.info)
		return s.String()
	case "code":
		if b.info != "" {
			s.WriteString("[" + b.info + "]")
		}
		s.WriteString(": ")
		if b.noLines {
			s.WriteString("(no lines)")
		} else {
			s.WriteString(strconv.Quote(b.code))
		}
		return s.String()
	case "th", "td":
		s.WriteString("[" + b.info + "]:")
		for _, cell := range b.cells {
			s.WriteString(" | ")
			s.WriteString(serializeInline(normalizeInline(cell, b.kind == "th")))
		}
		s.WriteString(" |")
		return s.String()
	}
	s.WriteString(": ")
	if b.leadBreak {
		s.WriteString("⏎")
	}
	s.WriteString(serializeInline(normalizeInline(b.text, strings.HasPrefix(b.kind, "h"))))
	return s.String()
}

func obsStrings(blocks []obsBlock) []string {
	out := make([]string, 0, len(blocks))
	for _, b := range blocks {
		out = append(out, b.String())
	}
	return out
}

// asciiSpace is the whitespace HTML folds in prose. Other spaces, such as
// U+00A0, are visible characters.
func asciiSpace(r rune) bool { return r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\f' }

// normalizeInline folds each run of ASCII whitespace to one space, or to
// one line break when it holds one, and drops it at either end. Spaces
// inside inline code stay as written: the code's background shows them.
// A folded space keeps the marks its own characters and its two neighbours
// share. A line break shows no marks of its own, so it takes those its two
// neighbours share: two links on two lines read as one link across the
// break, as on the terminal. In a heading or header cell bold is the
// block's own appearance, so it is dropped.
func normalizeInline(chars []obsChar, dropBold bool) []obsChar {
	cs := make([]obsChar, len(chars))
	for i, c := range chars {
		if dropBold {
			c.m.bold = false
		}
		cs[i] = c
	}
	kept := func(c obsChar) bool { return c.m.code && c.r != '\n' }
	var out []obsChar
	for i := 0; i < len(cs); {
		if !asciiSpace(cs[i].r) || kept(cs[i]) {
			out = append(out, cs[i])
			i++
			continue
		}
		j := i
		newline := false
		marks := cs[i].m
		for j < len(cs) && asciiSpace(cs[j].r) && !kept(cs[j]) {
			newline = newline || cs[j].r == '\n'
			marks = sharedMarks(marks, cs[j].m)
			j++
		}
		if len(out) > 0 && j < len(cs) {
			r := ' '
			around := sharedMarks(out[len(out)-1].m, cs[j].m)
			if newline {
				r = '\n'
				marks = around
			}
			out = append(out, obsChar{r, sharedMarks(marks, around)})
		}
		i = j
	}
	return out
}

func sharedMarks(a, b obsMarks) obsMarks {
	var m obsMarks
	if a.link == b.link {
		m.link = a.link
	}
	if a.image == b.image {
		m.image = a.image
	}
	m.strike = a.strike && b.strike
	m.bold = a.bold && b.bold
	m.italic = a.italic && b.italic
	m.code = a.code && b.code
	return m
}

// serializeInline writes marked text in a Markdown-like form with one
// fixed nesting order, so equal marks always give equal strings: link or
// picture outermost, then ~~strike~~, **bold**, *italic* and `code`. A line
// break is ⏎; literal mark characters are escaped with a backslash.
func serializeInline(chars []obsChar) string {
	var s strings.Builder
	var open []string // the opened levels, outermost first, as their closers
	var cur obsMarks
	levels := func(m obsMarks) []string {
		var l []string
		if m.link != "" {
			l = append(l, "L"+m.link)
		}
		if m.image != "" {
			l = append(l, "I"+m.image)
		}
		if m.strike {
			l = append(l, "~~")
		}
		if m.bold {
			l = append(l, "**")
		}
		if m.italic {
			l = append(l, "*")
		}
		if m.code {
			l = append(l, "`")
		}
		return l
	}
	closeTo := func(n int) {
		for len(open) > n {
			level := open[len(open)-1]
			open = open[:len(open)-1]
			switch level[0] {
			case 'L', 'I':
				s.WriteString("](<" + strings.ReplaceAll(level[1:], ">", "\\>") + ">)")
			default:
				s.WriteString(level)
			}
		}
	}
	openLevel := func(level string) {
		switch level[0] {
		case 'L':
			s.WriteString("[")
		case 'I':
			s.WriteString("![")
		default:
			s.WriteString(level)
		}
		open = append(open, level)
	}
	for _, c := range chars {
		if c.m != cur {
			want := levels(c.m)
			keep := 0
			for keep < len(open) && keep < len(want) && open[keep] == want[keep] {
				keep++
			}
			closeTo(keep)
			for _, level := range want[keep:] {
				openLevel(level)
			}
			cur = c.m
		}
		switch c.r {
		case emptyLabel:
		case '\n':
			s.WriteString("⏎")
		case '\\', '*', '`', '~', '[', ']', '⏎':
			s.WriteByte('\\')
			s.WriteRune(c.r)
		default:
			s.WriteRune(c.r)
		}
	}
	closeTo(0)
	return s.String()
}

// plainChars marks every character of text alike.
func plainChars(text string, m obsMarks) []obsChar {
	out := make([]obsChar, 0, utf8.RuneCountInString(text))
	for _, r := range text {
		out = append(out, obsChar{r, m})
	}
	return out
}

// expandTabs expands tabs at four-column stops from the start of each line,
// as the terminal shows code.
func expandTabs(text string) string {
	if !strings.Contains(text, "\t") {
		return text
	}
	var s strings.Builder
	col := 0
	for _, r := range text {
		switch r {
		case '\t':
			n := 4 - col%4
			s.WriteString(strings.Repeat(" ", n))
			col += n
		case '\n':
			s.WriteRune(r)
			col = 0
		default:
			s.WriteRune(r)
			col++
		}
	}
	return s.String()
}

// normalizeDestination percent-encodes a destination as the CommonMark
// reference renderer writes href and src: bytes outside its safe set are
// encoded, an existing %XX escape is kept.
func normalizeDestination(dest string) string {
	const safe = ";/?:@&=+$,-_.!~*'()#"
	const hexDigits = "0123456789ABCDEF"
	isHex := func(c byte) bool {
		return '0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F'
	}
	var s strings.Builder
	for i := 0; i < len(dest); i++ {
		c := dest[i]
		switch {
		case c == '%' && i+2 < len(dest) && isHex(dest[i+1]) && isHex(dest[i+2]):
			s.WriteString(dest[i : i+3])
			i += 2
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9', strings.IndexByte(safe, c) >= 0:
			s.WriteByte(c)
		default:
			s.WriteByte('%')
			s.WriteByte(hexDigits[c>>4])
			s.WriteByte(hexDigits[c&15])
		}
	}
	if s.Len() == 0 {
		return "(empty)"
	}
	return s.String()
}
