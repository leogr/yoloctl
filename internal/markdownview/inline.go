package markdownview

import (
	"strings"

	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// span styles plain[start:end] of one rendered line. Code spans are
// literal; link spans name the URL that both their parts open.
type Span struct {
	Start, End int
	Style      spaceview.Style
	Code       bool
	Link       string
	Act        Action
	Classified bool
	Strike     bool
	Auto       bool // an angle autolink: shown and linked as a whole
	Opaque     bool // see Piece.Opaque
	Echo       bool // see Piece.Echo
}

// pictureCaption is a picture reference without alt text.
const pictureCaption = "Image"

// pictureAt reads the picture reference at line[i], a '!' not escaped by a
// backslash, ending by limit: ![alt](dest). Its alt text ends at its own
// first ']', which the destination must follow at once, so an unfinished
// ![draft] never borrows a later link's destination.
func pictureAt(line string, i, limit int) (end int, url, alt string, ok bool) {
	if i+1 >= limit || line[i+1] != '[' || i > 0 && line[i-1] == '\\' {
		return 0, "", "", false
	}
	textEnd := strings.IndexByte(line[i+2:limit], ']')
	if textEnd < 0 {
		return 0, "", "", false
	}
	textEnd += i + 2
	if textEnd+1 >= limit || line[textEnd+1] != '(' {
		return 0, "", "", false
	}
	urlEnd := strings.IndexByte(line[textEnd+2:limit], ')')
	if urlEnd <= 0 {
		return 0, "", "", false
	}
	url = line[textEnd+2 : textEnd+2+urlEnd]
	if strings.ContainsAny(url, " \t") {
		return 0, "", "", false
	}
	return textEnd + 2 + urlEnd + 1, url, line[i+2 : textEnd], true
}

// autolinkEnd returns the index of the '>' that closes an angle autolink at
// line[i]: an http or https URL with something after the scheme and no
// space, control or '<' before the '>'. Other angle-bracket text, HTML
// included, stays literal.
func autolinkEnd(line string, i int) (int, bool) {
	rest := line[i+1:]
	scheme := 0
	switch {
	case strings.HasPrefix(rest, "https://"):
		scheme = len("https://")
	case strings.HasPrefix(rest, "http://"):
		scheme = len("http://")
	default:
		return 0, false
	}
	for j := scheme; j < len(rest); j++ {
		switch c := rest[j]; {
		case c == '>':
			return i + 1 + j, j > scheme
		case c == '<' || c <= ' ' || c == 0x7f:
			return 0, false
		}
	}
	return 0, false
}

func countRun(s string, c byte) int {
	n := 0
	for n < len(s) && s[n] == c {
		n++
	}
	return n
}

// ListItem marks the display line of a list item: Text[:Marker] is its
// indentation and Text[Marker:Content] its marker with the space after it
// (Content is 0 on other lines). Its wrapped rows align under
// Text[Content:]. Pad decorative cells precede an ordered item so that the
// written numbers of its run right-align; they are never copied.
type ListItem struct {
	Marker, Content, Pad int
	Ordered              bool
}

// alignOrdered right-aligns the written numbers of each run of ordered
// items at one indentation. A run continues across deeper list items; any
// other line, a blank one included, an unordered item at its indentation or
// a shallower item ends it.
func alignOrdered(lines []DisplayLine) {
	type run struct {
		indent, widest int
		lines          []int
	}
	var open []run
	end := func(r run) {
		for _, n := range r.lines {
			li := &lines[n].List
			li.Pad = r.widest - (li.Content - li.Marker)
		}
	}
	for n := range lines {
		li := lines[n].List
		if li.Content == 0 || n > 0 && lines[n-1].QuoteDepth != lines[n].QuoteDepth {
			for _, r := range open {
				end(r)
			}
			open = open[:0]
		}
		if li.Content == 0 {
			continue
		}
		for len(open) > 0 && open[len(open)-1].indent > li.Marker {
			end(open[len(open)-1])
			open = open[:len(open)-1]
		}
		if top := len(open) - 1; top >= 0 && open[top].indent == li.Marker {
			if li.Ordered {
				open[top].lines = append(open[top].lines, n)
				open[top].widest = max(open[top].widest, li.Content-li.Marker)
				continue
			}
			end(open[top])
			open = open[:top]
		}
		if li.Ordered {
			open = append(open, run{indent: li.Marker, widest: li.Content - li.Marker, lines: []int{n}})
		}
	}
	for _, r := range open {
		end(r)
	}
}
