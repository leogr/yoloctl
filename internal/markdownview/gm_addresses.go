package markdownview

import (
	"bytes"
	"sort"
	"strings"

	"github.com/yuin/goldmark/v2/ast"
)

// gmLiteralAddresses finds literal HTTP(S) addresses the inline parser split
// at Markdown punctuation. A second parse with those bytes made ordinary
// text preserves the surrounding Markdown and the original source offsets.
// An already parsed link, picture or HTML tag keeps its grammar.
func gmLiteralAddresses(src []byte, doc ast.Node) ([]byte, map[int]int) {
	if !bytes.Contains(src, []byte("http")) {
		return nil, nil
	}
	text := string(src)
	type address struct{ start, end int }
	var candidates []address
	var protected []int
	lineStart, lineEnd := 0, 0
	through := 0
	scan := func(from, to int, native bool) {
		for at := max(from, through); at < to; {
			next := strings.Index(text[at:to], "http")
			if next < 0 {
				break
			}
			at += next
			if at >= lineEnd {
				lineStart = strings.LastIndexByte(text[:at], '\n') + 1
				lineEnd = len(text)
				if n := strings.IndexByte(text[at:], '\n'); n >= 0 {
					lineEnd = at + n
				}
			}
			_, url, ok := URLAt(text[lineStart:lineEnd], at-lineStart)
			if !ok {
				at += len("http")
				continue
			}
			end := at + len(url)
			// A backslash escape or tag may change the displayed address.
			// Leave these to normal inline projection and the visible guard.
			if !strings.ContainsRune(url, '\\') && (end > to || !native && strings.ContainsRune(url, '&')) {
				candidates = append(candidates, address{at, end})
			}
			through = end
			at = max(end, at+len("http"))
		}
	}
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n := n.(type) {
		case *ast.Link, *ast.Image:
			protected = append(protected, n.Pos())
			return ast.WalkSkipChildren, nil
		case *ast.RawHTML:
			protected = append(protected, n.Pos())
		case *ast.AutoLink:
			if n.Label.IsOwned() {
				break
			}
			idx := n.Label.Index()
			if idx.Start > 0 && text[idx.Start-1] == '<' {
				protected = append(protected, idx.Start-1)
			} else {
				scan(idx.Start, idx.Stop, true)
			}
		case *ast.Text:
			if !n.Value.IsOwned() {
				idx := n.Value.Index()
				scan(idx.Start, idx.Stop, false)
			}
		}
		return ast.WalkContinue, nil
	})
	if len(candidates) == 0 {
		return nil, nil
	}
	sort.Ints(protected)
	var literal []byte
	ranges := map[int]int{}
	for _, a := range candidates {
		i := sort.SearchInts(protected, a.start)
		if i < len(protected) && protected[i] < a.end {
			continue
		}
		if literal == nil {
			literal = bytes.Clone(src)
		}
		for k := a.start; k < a.end; k++ {
			// Plain removes NUL from user text. A placeholder
			// therefore cannot resemble an ordinary reference name.
			literal[k] = 0
		}
		ranges[a.start] = a.end
	}
	return literal, ranges
}

// A literal replacement must not manufacture a shortcut reference from the
// placeholder bytes or change which explicit links and images were parsed.
func sameParsedLinks(before, after map[ast.Node]int) bool {
	if len(before) != len(after) {
		return false
	}
	type linkSpan struct {
		kind       ast.NodeKind
		start, end int
	}
	spans := make(map[linkSpan]bool, len(before))
	for node, end := range before {
		spans[linkSpan{node.Kind(), node.Pos(), end}] = true
	}
	for node, end := range after {
		if !spans[linkSpan{node.Kind(), node.Pos(), end}] {
			return false
		}
	}
	return true
}
