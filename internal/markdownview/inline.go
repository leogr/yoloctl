package markdownview

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/leogr/yoloctl/internal/msgref"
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
	Opaque     bool // text that decorators must leave alone
}

// pictureCaption is a picture reference without alt text.
const pictureCaption = "Image"

// inlineMarkdownMap renders a deliberately small inline subset of one line:
// `code` (accent text, no background or padding), **strong**/__strong__,
// *emphasis*/_emphasis_ (italic), ***both***/___both___, ~~strikethrough~~,
// [text](url) and <http(s)://url>, shown without its brackets. The result
// is display text with its style spans; markers are removed only when they
// pair up. Ordinary links echo targets unless admitted. Matching canonical
// message references show one token. Code spans are literal. The message is never
// changed. When src is supplied, it maps display bytes back to the source.
// Picture references receive captions when images classifies them as pictures.
func inlineMarkdownMap(line string, base spaceview.Style, theme spaceview.Theme, src *SourceMap, policy LinkPolicy, images ImagePolicy, observers ...func(string, string)) (string, []Span) {
	var out strings.Builder
	var spans []Span
	// emitSpan writes text, shown in place of line[from:to].
	emitSpan := func(text string, sp Span, from, to int) {
		if text == "" {
			return
		}
		src.Add(text, line, from, to)
		sp.Start = out.Len()
		out.WriteString(text)
		sp.End = out.Len()
		spans = append(spans, sp)
	}
	emit := func(from, to int, st spaceview.Style) { emitSpan(line[from:to], Span{Style: st}, from, to) }
	strong, emph, both := base, base, base
	strong.Bold = true
	emph.Italic = true
	both.Bold, both.Italic = true, true
	code := spaceview.Style{FG: theme.Brand}
	link := spaceview.Style{FG: theme.Label, Underline: true}
	dim := spaceview.Style{FG: theme.Dim}
	plain := 0 // start of pending literal text
	flush := func(i int) {
		emit(plain, i, base)
	}
	// emitPicture writes the picture reference line[i:end] as its caption
	// in st: the caption stands for the whole reference, so copy and Quote
	// give it back.
	emitPicture := func(i, end int, url, alt string, act Action, st spaceview.Style) {
		if strings.TrimSpace(alt) == "" {
			alt = pictureCaption
			if strings.HasPrefix(url, ArtifactPrefix) {
				alt = "Posted image"
			}
		}
		caption := Action{}
		switch {
		case act.Kind == IntentNone && act.Value != "":
			caption = act // admitted as a link would be
		case act.Kind == IntentImage:
			caption = act // shown: the caption locates the frame
		}
		emitSpan("▣ "+alt, Span{Style: st, Link: url, Act: caption, Classified: true, Opaque: true}, i, end)
		switch act.Kind {
		case IntentLocalFile:
			emitSpan(" ", Span{Style: st, Classified: true, Opaque: true}, i, end)
			emitSpan("[Show]", Span{Style: link, Link: url, Act: Action{Kind: IntentImage, Value: act.Value, Extra: act.Extra}, Classified: true, Opaque: true}, i, end)
		case IntentImageUnavailable:
			emitSpan(" · posted image unavailable", Span{Style: dim, Classified: true, Opaque: true}, i, end)
		}
	}
	// classify keeps reserved URI spellings inert unless a view recognizes a
	// canonical locator. In particular, malformed ones do not become links.
	classify := func(p Picture) (act Action, picture, literal bool) {
		if scheme, _, ok := strings.Cut(p.Destination, "://"); ok && strings.EqualFold(scheme, "yoloctl") {
			if _, ok := ParseArtifactLocator(p.Destination); !ok {
				return Action{}, false, true
			}
		}
		act, picture = images(p)
		return act, picture, false
	}
	// emitLink keeps a link's label, action and source interval together,
	// inheriting any enclosing emphasis or strike styling.
	emitLink := func(i int, match inlineLink, st spaceview.Style, strike bool) {
		textEnd, end := match.labelEnd, match.end
		url := line[textEnd+2 : end-1]
		labelSource := line[i+1 : textEnd]
		if len(observers) > 0 && observers[0] != nil {
			observers[0](labelSource, url)
		}
		label := inlineLinkLabel(labelSource)
		act := Action{Kind: IntentURL, Value: url}
		if policy != nil {
			act = policy(url)
		}
		linkStyle, echoStyle := st, st
		linkStyle.FG, linkStyle.Underline = theme.Label, true
		echoStyle.FG = theme.Dim
		if messageURI(url) {
			// A message URI is never a file or browser target. Only Chat's
			// reference policy can authorize its action.
			id, valid := msgref.Decode(url)
			if !valid || act.Kind != IntentMessage || act.Value != id || strings.ContainsFunc(labelSource, taintedMessageLabel) {
				act = Action{}
			} else {
				act.Extra = "@" + strconv.Itoa(i)
			}
			refStyle := st
			if act.Kind == IntentMessage {
				refStyle = linkStyle
			}
			if valid && labelSource == url {
				emitSpan(label, Span{Style: refStyle, Act: act, Classified: true, Strike: strike, Opaque: true}, i, end)
				return
			}
			emitSpan(label, Span{Style: st, Classified: true, Strike: strike, Opaque: true}, i+1, textEnd)
			if valid && !referenceLike(labelSource) && !strings.ContainsFunc(labelSource, taintedMessageLabel) {
				emitSpan(" (", Span{Style: echoStyle, Classified: true, Strike: strike, Opaque: true}, textEnd, textEnd+2)
				emitSpan(url, Span{Style: refStyle, Act: act, Classified: true, Strike: strike, Opaque: true}, textEnd+2, end-1)
				emitSpan(")", Span{Style: echoStyle, Classified: true, Strike: strike, Opaque: true}, end-1, end)
			} else {
				emitSpan(" ("+url+")", Span{Style: echoStyle, Classified: true, Strike: strike, Opaque: true}, textEnd, end)
			}
			return
		}
		if policy != nil && act.Kind != IntentNone {
			emitSpan(label, Span{Style: linkStyle, Link: url, Act: act, Classified: true, Strike: strike, Opaque: true}, i, end)
		} else {
			if policy == nil {
				st = linkStyle
			}
			emitSpan(label, Span{Style: st, Link: url, Act: act, Classified: policy != nil, Strike: strike, Opaque: true}, i+1, textEnd)
			emitSpan(" ("+url+")", Span{Style: echoStyle, Link: url, Act: act, Classified: policy != nil, Strike: strike, Opaque: policy != nil}, textEnd, end)
		}
	}
	destinations := linkDestinationEnds(line)
	// emitRun writes a styled run with its code spans, explicit links and pictures.
	// Other nested markup retains the renderer's existing literal treatment.
	emitRun := func(from, to int, st spaceview.Style, strike bool) {
		at := from
		emitText := func(end int) { emitSpan(line[at:end], Span{Style: st, Strike: strike}, at, end) }
		var links map[int]inlineLink
		for j := from; j < to; j++ {
			switch line[j] {
			case '\\':
				if j+1 < to && strings.IndexByte(inlineEscapes, line[j+1]) >= 0 {
					j++
				}
			case '`':
				run := countRun(line[j:to], '`')
				if end := linkCodeSpanEnd(line[:to], j+run, run); end >= 0 {
					emitText(j)
					codeStyle := st
					codeStyle.FG = theme.Brand
					emitSpan(line[j+run:end-run], Span{Style: codeStyle, Code: true, Strike: strike}, j+run, end-run)
					at, j = end, end-1
				} else {
					j += run - 1
				}
			case '<':
				if end, ok := autolinkEnd(line[:to], j); ok {
					j = end
				}
			case '!':
				if end, url, alt, ok := pictureAt(line, j, to); ok {
					if strike {
						j = end - 1
						continue
					}
					if images == nil {
						continue
					}
					if act, picture, literal := classify(Picture{Destination: url, Alt: alt}); picture {
						emitText(j)
						emitPicture(j, end, url, alt, act, st)
						at, j = end, end-1
					} else if literal {
						j = end - 1
					}
				}
			case '[':
				if len(destinations) == 0 {
					continue
				}
				match, scanned := links[j]
				if !scanned {
					links = inlineLinkBounds(line[:to], j, destinations)
					match = links[j]
				}
				if match.end != 0 {
					emitText(j)
					emitLink(j, match, st, strike)
					at, j = match.end, match.end-1
				}
			}
		}
		emitText(to)
	}
	var links map[int]inlineLink
	for i := 0; i < len(line); {
		c := line[i]
		switch {
		case c == '\\' && i+1 < len(line) && strings.IndexByte(inlineEscapes, line[i+1]) >= 0:
			flush(i)
			emitSpan(line[i+1:i+2], Span{Style: base, Opaque: true}, i, i+2)
			i += 2
			plain = i
			continue
		case c == '`':
			run := countRun(line[i:], '`')
			if end := strings.Index(line[i+run:], strings.Repeat("`", run)); end >= 0 && countRun(line[i+run+end:], '`') == run {
				flush(i)
				emitSpan(line[i+run:i+run+end], Span{Style: code, Code: true}, i+run, i+run+end)
				i += run + end + run
				plain = i
				continue
			}
			i += run
			continue
		case c == '~' && countRun(line[i:], '~') == 2 && opens(line, i, 2):
			if end := closing(line, i+2, "~~"); end >= 0 {
				flush(i)
				emitRun(i+2, end, base, true)
				i = end + 2
				plain = i
				continue
			}
			i += 2
			continue
		case (c == '*' || c == '_') && countRun(line[i:], c) == 3 && opens(line, i, 3) && closing(line, i+3, strings.Repeat(string(c), 3)) >= 0:
			end := closing(line, i+3, strings.Repeat(string(c), 3))
			flush(i)
			emitRun(i+3, end, both, false)
			i = end + 3
			plain = i
			continue
		case c == '*' || c == '_':
			run := min(countRun(line[i:], c), 2)
			marker := strings.Repeat(string(c), run)
			if opens(line, i, run) {
				if end := closing(line, i+run, marker); end >= 0 {
					flush(i)
					if run == 2 {
						emitRun(i+run, end, strong, false)
					} else {
						emitRun(i+run, end, emph, false)
					}
					i = end + run
					plain = i
					continue
				}
			}
			i += run
			continue
		case c == '<':
			if end, ok := autolinkEnd(line, i); ok {
				flush(i)
				url := line[i+1 : end]
				emitSpan(url, Span{Style: link, Link: url, Auto: true}, i+1, end)
				i = end + 1
				plain = i
				continue
			}
		case c == '!' && images != nil:
			// A picture reference from the original Markdown.
			if end, url, alt, ok := pictureAt(line, i, len(line)); ok {
				act, picture, literal := classify(Picture{Destination: url, Alt: alt})
				if picture {
					flush(i)
					emitPicture(i, end, url, alt, act, base)
					i, plain = end, end
					continue
				}
				if literal {
					i = end
					continue
				}
			}
		case c == '[' && len(destinations) > 0:
			match, scanned := links[i]
			if !scanned {
				// Resume at a visible opener. An earlier scan may have skipped
				// it as part of a candidate inside rendered formatting.
				links = inlineLinkBounds(line, i, destinations)
				match = links[i]
			}
			if match.end != 0 {
				flush(i)
				emitLink(i, match, base, false)
				i, plain = match.end, match.end
				continue
			}
		}
		_, size := utf8.DecodeRuneInString(line[i:])
		i += max(size, 1)
	}
	flush(len(line))
	return out.String(), spans
}

// messageURI recognizes the reserved reference schemes, including malformed
// references. They are prose in Follow and never file probe candidates.
func messageURI(dest string) bool {
	scheme, _, ok := strings.Cut(dest, ":")
	return ok && (strings.EqualFold(scheme, "m") || strings.EqualFold(scheme, "msgid"))
}

func taintedMessageLabel(r rune) bool {
	return unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
}

// A label which itself resembles a reference cannot front another message.
func referenceLike(label string) bool {
	for _, word := range strings.FieldsFunc(label, func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune("()[]<>`*_~", r)
	}) {
		if messageURI(word) {
			return true
		}
	}
	return false
}

const inlineEscapes = "\\`*_[]()~|#<"

type inlineLink struct {
	labelEnd, end int
}

// Decode bracket escapes in a label, preserving literal code spans and autolinks.
func inlineLinkLabel(label string) string {
	if !strings.Contains(label, `\`) {
		return label
	}
	var out strings.Builder
	for i := 0; i < len(label); {
		switch label[i] {
		case '\\':
			if i+1 < len(label) && strings.IndexByte("\\[]", label[i+1]) >= 0 {
				out.WriteByte(label[i+1])
				i += 2
				continue
			}
			if i+1 < len(label) && strings.IndexByte(inlineEscapes, label[i+1]) >= 0 {
				out.WriteString(label[i : i+2])
				i += 2
				continue
			}
		case '<':
			if end, ok := autolinkEnd(label, i); ok {
				out.WriteString(label[i : end+1])
				i = end + 1
				continue
			}
		case '`':
			run := countRun(label[i:], '`')
			if end := linkCodeSpanEnd(label, i+run, run); end >= 0 {
				out.WriteString(label[i:end])
				i = end
				continue
			}
			out.WriteString(label[i : i+run])
			i += run
			continue
		}
		out.WriteByte(label[i])
		i++
	}
	return out.String()
}

// linkCodeSpanEnd finds a closing backtick run of exactly the opener's
// length. Other runs are literal content of the code span.
func linkCodeSpanEnd(text string, from, run int) int {
	for from < len(text) {
		offset := strings.IndexByte(text[from:], '`')
		if offset < 0 {
			break
		}
		start := from + offset
		width := countRun(text[start:], '`')
		from = start + width
		if width == run {
			return from
		}
	}
	return -1
}

// inlineLinkBounds pairs each closing bracket with its own opener, up to
// the next ordinary link. Record literal openers too, so the renderer can
// resume scanning at a visible opener the earlier scan did not visit.
// A link must follow its own closer immediately. An inner link takes
// precedence over a containing link label.
func inlineLinkBounds(line string, from int, destinations map[int]int) map[int]inlineLink {
	var openers []int
	links := make(map[int]inlineLink)
	for i := from; i < len(line); i++ {
		switch line[i] {
		case '\\':
			if i+1 < len(line) && strings.IndexByte(inlineEscapes, line[i+1]) >= 0 {
				i++
			}
		case '`':
			run := countRun(line[i:], '`')
			if end := linkCodeSpanEnd(line, i+run, run); end >= 0 {
				i = end - 1
			} else {
				i += run - 1
			}
		case '<':
			if end, ok := autolinkEnd(line, i); ok {
				i = end
			}
		case '[':
			links[i] = inlineLink{}
			openers = append(openers, i)
		case ']':
			if len(openers) == 0 {
				continue
			}
			open := openers[len(openers)-1]
			openers = openers[:len(openers)-1]
			if i == open+1 || i+1 >= len(line) || line[i+1] != '(' {
				continue
			}
			destinationEnd, ok := destinations[i+1]
			if !ok || destinationEnd == i+2 || destinationEnd >= len(line) {
				continue
			}
			links[open] = inlineLink{labelEnd: i, end: destinationEnd + 1}
			// Pictures may occur within link labels. Ordinary links cannot.
			if open == 0 || line[open-1] != '!' || open > 1 && line[open-2] == '\\' {
				return links
			}
			i = destinationEnd
		}
	}
	return links
}

// linkDestinationEnds pairs parentheses within each whitespace-free run,
// so nested URL parentheses survive and malformed suffixes are scanned once.
func linkDestinationEnds(line string) map[int]int {
	if !strings.Contains(line, "](") {
		return nil
	}
	var openers []int
	var ends map[int]int
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case ' ', '\t':
			openers = openers[:0]
		case '(':
			openers = append(openers, i)
		case ')':
			if len(openers) == 0 {
				continue
			}
			open := openers[len(openers)-1]
			openers = openers[:len(openers)-1]
			if open > 0 && line[open-1] == ']' {
				if ends == nil {
					ends = make(map[int]int)
				}
				ends[open] = i
			}
		}
	}
	return ends
}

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

func runeBefore(s string, i int) rune {
	if i == 0 {
		return ' '
	}
	r, _ := utf8.DecodeLastRuneInString(s[:i])
	return r
}

func runeAt(s string, i int) rune {
	if i >= len(s) {
		return ' '
	}
	r, _ := utf8.DecodeRuneInString(s[i:])
	return r
}

// A delimiter opens after a boundary and before non-space, so snake_case and
// a * b stay literal.
func opens(s string, i, run int) bool {
	before := runeBefore(s, i)
	return (unicode.IsSpace(before) || unicode.IsPunct(before)) && !unicode.IsSpace(runeAt(s, i+run))
}

// closing finds a matching delimiter after non-space and before a boundary.
func closing(s string, from int, marker string) int {
	for j := from; j < len(s); {
		k := strings.Index(s[j:], marker)
		if k < 0 {
			return -1
		}
		at := j + k
		if at > from && !unicode.IsSpace(runeBefore(s, at)) {
			after := runeAt(s, at+len(marker))
			if unicode.IsSpace(after) || unicode.IsPunct(after) {
				return at
			}
		}
		j = at + len(marker)
	}
	return -1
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

// listItem replaces an unordered list marker with a bullet, keeping indent;
// given src, it records the bullet as shown in place of its marker. An
// ordered item keeps its written number and delimiter.
func listItem(line string, src *SourceMap) (string, ListItem) {
	trim := strings.TrimLeft(line, " ")
	lead := len(line) - len(trim)
	if len(trim) >= 2 && strings.IndexByte("-*+", trim[0]) >= 0 && trim[1] == ' ' {
		src.Add(line[:lead], line, 0, lead)
		src.Add("• ", line, lead, lead+2)
		src.Add(trim[2:], line, lead+2, len(line))
		return line[:lead] + "• " + trim[2:], ListItem{Marker: lead, Content: lead + len("• ")}
	}
	if OrderedItem(trim) {
		digits := len(trim) - len(strings.TrimLeft(trim, "0123456789"))
		return line, ListItem{Marker: lead, Content: lead + digits + len(". "), Ordered: true}
	}
	return line, ListItem{}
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
