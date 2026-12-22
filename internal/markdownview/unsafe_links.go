package markdownview

import (
	"strings"
	"unicode"

	"github.com/yuin/goldmark/v2/ast"
	gmtext "github.com/yuin/goldmark/v2/text"
)

// UnsafeDestinations retains the admission consequence of controls removed
// from recognized destinations and message-reference labels. The raw
// document uses the same grammar as the display, with no I/O or painting.
func UnsafeDestinations(text string) map[string]bool {
	unsafe := func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' }
	if !strings.ContainsFunc(text, unsafe) {
		return nil
	}
	src := []byte(text)
	doc, rec := gmParse(src, nil)
	denied := map[string]bool{}
	collectUnsafeDestinations(text, src, doc, rec, denied, false)
	return denied
}

func collectUnsafeDestinations(text string, src []byte, doc ast.Node, rec *gmRecord, denied map[string]bool, inCell bool) {
	check := func(destination string) {
		if strings.ContainsFunc(destination, unicode.IsControl) {
			clean := Plain(destination)
			denied[clean] = true
			if inCell {
				// Removing a raw control can also expose a recognized tag.
				// Match the spelling that the cleaned cell actually reads.
				clean, _ = stripTags(clean).inlineText()
				denied[clean] = true
			}
		}
	}
	checkBare := func(destination, before string) {
		check(destination)
		if !strings.ContainsFunc(destination, unicode.IsControl) {
			return
		}
		// The presentation trims punctuation after cleaning the bytes,
		// which can expose another trailing punctuation character.
		clean := Plain(destination)
		denied[TrimURL(before, clean)] = true
		if inCell {
			clean, _ = stripTags(clean).inlineText()
			denied[TrimURL(before, clean)] = true
		}
	}
	// Unlike an explicit destination, a literal text run can contain
	// several addresses. Use the same scanner as its displayed text.
	checkPlainAddresses := func(raw string) {
		if !strings.ContainsFunc(raw, unicode.IsControl) {
			return
		}
		for at := 0; at < len(raw); {
			next := strings.Index(raw[at:], "http")
			if next < 0 {
				break
			}
			at += next
			end, url, ok := URLAt(raw, at)
			if ok {
				checkBare(url, raw[:at])
				at = end
			} else {
				at += len("http")
			}
		}
	}
	linkDepth := 0
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			switch n.(type) {
			case *ast.Link, *ast.Image:
				linkDepth--
			}
			return ast.WalkContinue, nil
		}
		switch n := n.(type) {
		case *ast.Link:
			linkDepth++
			check(n.Destination.Value(src))
			check(n.Destination.Str(src))
			// The cleaned display must not turn a raw reference label into
			// a different clickable target.
			dest := Plain(n.Destination.Value(src))
			if start, end := n.Pos(), rec.linkEnd[n]; messageURI(dest) && start >= 0 && end > start && end <= len(text) {
				_, hi := childSpan(n, start+1)
				close := labelEnd(text, start, hi, end)
				if tainted(text[start+1 : close]) {
					denied[dest] = true
				}
			}
		case *ast.Image:
			linkDepth++
			check(n.Destination.Value(src))
			check(n.Destination.Str(src))
		case *ast.AutoLink:
			dest := n.Destination.Value(src)
			check(dest)
			if !n.Label.IsOwned() {
				at := n.Label.Index().Start
				if at == 0 || text[at-1] != '<' {
					start := strings.LastIndexByte(text[:at], '\n') + 1
					checkBare(dest, text[start:at])
				}
			}
		case *ast.Text:
			if linkDepth == 0 && !n.Value.IsOwned() {
				idx := n.Value.Index()
				checkPlainAddresses(text[idx.Start:idx.Stop])
			}
		case *ast.LinkReferenceDefinition:
			check(n.Destination.Value(src))
			check(n.Destination.Str(src))
			if !n.Destination.IsOwned() {
				idx := n.Destination.Index()
				checkPlainAddresses(text[idx.Start:idx.Stop])
			}
			for _, value := range []gmtext.MultiLineValue{n.Label, n.Title} {
				if !value.IsOwned() {
					for _, idx := range value.Indices() {
						checkPlainAddresses(text[idx.Start:idx.Stop])
					}
				}
			}
		case *gmTable:
			// A cell is read on its own, as the display reads it.
			for i, row := range n.Rows {
				line := strings.TrimRight(string(row.Bytes(src)), "\n")
				cells, _ := TableCells(line)
				if i > 1 {
					cells = TableBodyCells(line)
				}
				for _, cell := range cells {
					if len(rec.definitions) == 0 && !strings.ContainsFunc(cell, unicode.IsControl) {
						continue
					}
					cell, _ = stripTags(cell).inlineText()
					raw := []byte(cell)
					doc, cellRec := gmParseCell(raw, rec.definitions)
					collectUnsafeDestinations(cell, raw, doc, cellRec, denied, true)
				}
			}
		}
		return ast.WalkContinue, nil
	})
}
