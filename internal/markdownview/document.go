// Package markdownview parses and lays out Markdown. It has no transport, model, cache, clipboard or opener authority.
package markdownview

import (
	"path/filepath"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
	"github.com/yuin/goldmark/v2/parser"
)

// Unrecognized action kinds are opaque caller IDs. Payload strings are
// opaque to layout, which executes no actions.
const (
	IntentNone             ActionKind = 0
	IntentURL              ActionKind = 1
	IntentMessage          ActionKind = 5 // Chat admits a canonical message reference
	IntentLocalFile        ActionKind = 32
	IntentImage            ActionKind = 33 // Show the picture at Value (an admitted picture reference)
	IntentImageUnavailable ActionKind = 34 // a posted image caption with an unavailable note
	// IntentRun is a command card's ▶ Run chip: Value is the card's whole
	// line, Extra its RunExtra. Layout never runs it; the view asks its TUI.
	IntentRun            ActionKind = 36
	IntentCopyCode       ActionKind = 7
	IntentToggleTableRow ActionKind = 8
	IntentFormatMark     ActionKind = 35 // visible replacement with a hover hint only
)

// Decorator supplies caller-specific styles and opaque action IDs. It is
// synchronous and pure; Code pieces must retain their literal styling.
type Decorator func(text string, pieces []Piece, theme spaceview.Theme, prose bool) []Piece

type LinkPolicy func(destination string) Action

// Picture is one picture reference, ![alt](dest), as an ImagePolicy sees
// it. N is its place among the parse's references outside tables, counted
// whether or not the policy calls it a picture, so it names the occurrence
// whatever is admitted. A table cell's reference has InTable set, shows its
// caption alone, and is not counted.
type Picture struct {
	Destination, Alt string
	N                int
	InTable          bool
}

// ImagePolicy classifies a picture reference. picture false means the view
// shows no picture from it: the reference stays the link it was. Otherwise
// the reference shows as a caption, and the action says what it offers:
// IntentLocalFile is a picture the view can show now (the caption gets Show,
// an IntentImage with the same Value and Extra), IntentImage is one shown
// now (the caption carries its occurrence and gets no Show),
// IntentNone with the destination asks for its admission as a link would,
// and anything else is the caption alone.
type ImagePolicy func(Picture) (act Action, picture bool)

// numberPictures numbers the references of one parse for images.
func numberPictures(images ImagePolicy) ImagePolicy {
	if images == nil {
		return nil
	}
	n := 0
	return func(p Picture) (Action, bool) {
		if !p.InTable {
			p.N = n
			n++
		}
		return images(p)
	}
}

// cellPictures is a table cell's policy: a picture shows its caption alone,
// with no Show and no link, and what the view calls no picture stays a link.
func cellPictures(images ImagePolicy) ImagePolicy {
	if images == nil {
		return nil
	}
	return func(p Picture) (Action, bool) {
		p.InTable = true
		if _, picture := images(p); !picture {
			return Action{}, false
		}
		return Action{}, true
	}
}

// ReferenceContext holds the definitions an excerpt can resolve in its
// original document. It carries no display or action state.
type ReferenceContext struct {
	text              string // the original document
	definitions       map[string]parser.LinkDefinition
	hiddenDefinitions map[int]bool // original source line starts
}

func ReadReferences(text string, hidden []int) *ReferenceContext {
	if !strings.Contains(text, "]:") {
		return nil
	}
	_, rec := gmParse([]byte(Plain(text)), nil)
	if len(rec.definitions) == 0 {
		return nil
	}
	refs := &ReferenceContext{text: text, definitions: rec.definitions, hiddenDefinitions: map[int]bool{}}
	for _, at := range hidden {
		refs.hiddenDefinitions[at] = true
	}
	return refs
}

// ForExcerpt aligns hidden definition rows with the excerpt, even when
// list indentation has been removed. Original and excerpt have the same rows.
func (c *ReferenceContext) ForExcerpt(origin int, original, excerpt string) *ReferenceContext {
	if c == nil {
		return nil
	}
	out := &ReferenceContext{definitions: c.definitions, hiddenDefinitions: map[int]bool{}}
	at := 0
	for i, row := range strings.Split(excerpt, "\n") {
		start := origin
		if i == 0 && origin >= 0 { // a synthetic fence opener can precede the document
			start = strings.LastIndexByte(c.text[:origin], '\n') + 1
		}
		if start >= 0 && c.hiddenDefinitions[start] {
			out.hiddenDefinitions[at] = true
		}
		before, rest, _ := strings.Cut(original, "\n")
		origin += len(before) + 1
		at += len(row) + 1
		original = rest
	}
	return out
}

type ParseOptions struct {
	References *ReferenceContext // original document definitions and hidden rows for an excerpt
	// Links classifies explicit Markdown destinations from caller admission data.
	Links      LinkPolicy
	ShowLinks  LinkPolicy  // optional separate admission for command-card Show
	Images     ImagePolicy // classifies picture references; nil leaves them links
	Method     ansi.Method
	Theme      spaceview.Theme
	Source     bool
	MapSource  bool
	MarkFormat bool // mark reordering controls after parsing
	Decorate   Decorator
	// Diagrams looks up a closed ```mermaid fence's drawing by its source
	// (the opener's Block). It must not block or do I/O: the caller answers
	// from its cache, for DiagramWidth of the layout width it will use.
	Diagrams func(source string) (Diagram, bool)
	// Commands gives a ```yoloctl fence that commandFences reads as one
	// command its card: the command as it would be typed (shown under the
	// card when it differs from the fence, and copied by its Copy button)
	// and an optional chip. It must not block or do I/O. Source views
	// ignore it.
	Commands func(CommandFence) (CommandCard, bool)
	// CommandSource is the original text the command fences are decided on
	// when the parsed text was already cleaned for display or is a part of
	// it (a question's context); "" means the parsed text itself.
	CommandSource string
	// CommandDisplay is what the caller applied to CommandSource, besides
	// cleaning, to get the parsed text (nil for nothing): fences are decided
	// on CommandSource and found at their place in the parsed text.
	CommandDisplay func(string) string
}

// showSeparator joins a Show chip's command and file in its Extra.
const showSeparator = "\x1f"

// ShowExtra is a Show chip's Extra: the command as typed and the file it
// opens.
func ShowExtra(line, path string) string { return line + showSeparator + path }

func IsShowExtra(extra string) bool { return strings.Contains(extra, showSeparator) }

// RunExtra is a Run chip's Extra: the target the chip names ("dev/review ·
// 4f2a91c0", or the space for a space-wide line), and the disk and box ID
// it binds a click to.
func RunExtra(target, disk, box string) string {
	return target + showSeparator + disk + showSeparator + box
}

// ConfirmExtra is a ⚠ Confirm chip's Extra: RunExtra's fields, then the
// losses it names (tokens joined by commas) that the TUI's popup shows.
func ConfirmExtra(target, disk, box, warning string) string {
	return RunExtra(target, disk, box) + showSeparator + warning
}

// OtherSpaceExtra is a Confirm chip's Extra for a line naming another space:
// ConfirmExtra's fields, then the disk of what the view shows.
func OtherSpaceExtra(target, disk, box, warning, sourceDisk string) string {
	return ConfirmExtra(target, disk, box, warning) + showSeparator + sourceDisk
}

// RunSourceDisk is the view's own disk an OtherSpaceExtra carries, or "".
func RunSourceDisk(extra string) string {
	parts := strings.Split(extra, showSeparator)
	if len(parts) < 5 {
		return ""
	}
	return parts[4]
}

// RunTarget splits a Run or Confirm chip's Extra.
func RunTarget(extra string) (target, disk, box string) {
	target, rest, _ := strings.Cut(extra, showSeparator)
	disk, rest, _ = strings.Cut(rest, showSeparator)
	box, _, _ = strings.Cut(rest, showSeparator)
	return target, disk, box
}

// RunConfirm reports whether a chip's Extra is a Confirm's, with its
// losses (tokens joined by commas).
func RunConfirm(extra string) (warning string, confirm bool) {
	parts := strings.Split(extra, showSeparator)
	if len(parts) < 4 {
		return "", false
	}
	return parts[3], true
}

// RunDetail is what a hovered or focused Run or Confirm chip shows in full:
// its whole command and where it runs; command alone is the same without
// the place.
func RunDetail(line, extra string) (full, command string) {
	target, _, _ := RunTarget(extra)
	if _, confirm := RunConfirm(extra); confirm {
		return "⚠ " + line + " · asks first, on " + target, "⚠ " + line
	}
	return "▶ " + line + " · runs in " + target, "▶ " + line
}

// ShowDetail is what a hovered or focused Show chip shows in full: its whole
// command first, then the file it opens; command alone is the same without
// the file, for when both do not fit.
func ShowDetail(extra string) (full, command string) {
	line, path, _ := strings.Cut(extra, showSeparator)
	if !filepath.IsAbs(path) {
		return "▤ " + line + " · searches for " + path, "▤ " + line
	}
	return "▤ " + line + " · opens " + path, "▤ " + line
}

// PlaceDetail chooses where n rows of a chip's detail go among rows screen
// rows so that they cover none of the trigger rows (the chip that opened it):
// at the bottom when they can, else at the top, else at the bottom of the
// largest gap with as many rows as fit there. It returns the first row and
// the number of rows.
func PlaceDetail(rows, n int, trigger []int) (start, count int) {
	n = max(min(n, rows), 0)
	covers := func(a, k int) bool {
		for _, t := range trigger {
			if t >= a && t < a+k {
				return true
			}
		}
		return false
	}
	switch {
	case !covers(rows-n, n):
		return rows - n, n
	case !covers(0, n):
		return 0, n
	}
	gapStart, bestEnd, bestLen := 0, 0, 0
	for r := 0; r <= rows; r++ {
		if r == rows || covers(r, 1) {
			if r-gapStart > bestLen {
				bestEnd, bestLen = r, r-gapStart
			}
			gapStart = r + 1
		}
	}
	count = min(n, bestLen)
	return bestEnd - count, count
}

// localChip passes a Show chip's file destination through the view's link
// policy, as a link to it would be: inert until admitted, an IntentLocalFile
// once it is, and gone when the policy denies it or there is none.
func localChip(chip Action, links LinkPolicy) Action {
	if links == nil {
		return Action{}
	}
	a := links(chip.Value)
	if a.Kind != IntentLocalFile && a.Kind != IntentNone || a.Value != chip.Value {
		return Action{}
	}
	return Action{Kind: a.Kind, Value: a.Value, Extra: chip.Extra}
}

// CommandCard is what a caller shows for one command fence. Line is the
// whole command as it would be typed in the palette; Chip, when its Kind is
// set, is one action row under the card, labelled Label; Note is an inert
// row, such as where the chip would work.
type CommandCard struct {
	Line  string
	Label string
	Chip  Action
	Note  string
	// Watch is the caller's key for what the card shows about its target
	// ("" for a card that shows nothing live): every row of the card
	// carries it as DisplayLine.Card, so a view reports the cards on screen
	// by it.
	Watch string
	fence string // the fence's line as decided on the original text
}

// Diagram is what the caller has for a mermaid fence: drawing rows (shown in
// place of its code, copyable, never re-wrapped) and an optional note in one
// row after the fence (never copied). A note can also accompany source rows.
type Diagram struct {
	Lines    []string
	Note     string
	Clipped  bool
	Controls DiagramControls
	Image    DiagramImage
	// Pending hides the source rows during the view's drawing grace period.
	// The fence's copy control keeps the original source.
	Pending bool
}

// DiagramWidth is the inner width of a code card in a layout of width:
// the width a drawing must be requested for so its rows never wrap.
func DiagramWidth(width int) int { return max(width-2*CardPad(width), 1) }

// IsMermaid reports whether a fence opener's info string selects Mermaid.
func IsMermaid(info string) bool { return strings.EqualFold(strings.TrimSpace(info), "mermaid") }

// MermaidFence is a fence opener eligible for diagram lookup when closed.
func (line DisplayLine) MermaidFence() bool {
	return line.Fence == FenceOpen && !line.Quote && IsMermaid(line.Text)
}

type Document struct {
	Lines   []DisplayLine
	Sources []LineSource // nil unless MapSource was requested
}

func Parse(text string, options ParseOptions) Document {
	var doc Document
	var sources *[]LineSource
	if options.MapSource {
		sources = &doc.Sources
	}
	var diagrams func(string) (Diagram, bool)
	if !options.Source {
		diagrams = options.Diagrams
	}
	var cards map[int]CommandCard
	if options.Commands != nil && !options.Source {
		source := options.CommandSource
		if source == "" {
			source = text
		}
		for _, f := range commandFences(source, options.CommandDisplay) {
			if c, ok := options.Commands(f); ok && c.Line != "" {
				if c.Chip.Kind == IntentLocalFile {
					links := options.ShowLinks
					if links == nil {
						links = options.Links
					}
					c.Chip = localChip(c.Chip, links)
				}
				if c.Chip.Kind == IntentNone && c.Chip.Value == "" {
					c.Label = ""
				}
				c.fence = f.Line
				if cards == nil {
					cards = map[int]CommandCard{}
				}
				cards[f.At] = c
			}
		}
	}
	if cards != nil && sources == nil {
		// Line offsets past a table are tracked only while mapping sources,
		// and cards are found by offset: map them, and keep no map.
		var unused []LineSource
		sources = &unused
	}
	if options.Source {
		doc.Lines = sourceLines(options.Method, text, options.Theme, options.Decorate, sources)
	} else {
		doc.Lines = gmParseLines(options.Method, text, options.Theme, options.Decorate, sources, diagrams, options.Links, options.Images, cards, options.MarkFormat, false, options.References)
	}
	if options.MarkFormat {
		for n, line := range doc.Lines {
			if line.Table == nil {
				doc.Lines[n] = MarkFormats(line, options.Theme.Warn)
			}
		}
	}
	return doc
}

type LayoutOptions struct {
	Method ansi.Method
	Theme  spaceview.Theme
	// UnlimitedRows is for complete file documents; chat keeps its default bound.
	UnlimitedRows bool
	CompactTables bool
	OpenTableRows map[TableRowID]bool
}

type LayoutResult struct {
	Rows             []BodyRow
	RefusedTableRows []TableRowID
	Limited          bool // the existing display-row-limit notice was emitted
}

func Layout(doc Document, width int, options LayoutOptions) LayoutResult {
	var result LayoutResult
	result.Rows = bodyRows(options.Method, doc.Lines, width, options.Theme, &result.Limited, options, &result.RefusedTableRows)
	return result
}

// RenderText is logical display-copy text, without frames and row wrapping.
func RenderText(doc Document) string {
	var lines []string
	for _, line := range doc.Lines {
		if !line.Decor {
			lines = append(lines, line.Text)
		}
	}
	return strings.Join(lines, "\n")
}

// URLAt recognizes exactly the existing bare http(s) token at byte i. The
// token ends at the first space or TAB; the link is that token without what
// TrimURL drops, given the text before it.
func URLAt(text string, i int) (end int, link string, ok bool) {
	if !strings.HasPrefix(text[i:], "https://") && !strings.HasPrefix(text[i:], "http://") {
		return 0, "", false
	}
	end = strings.IndexAny(text[i:], " \t")
	if end < 0 {
		end = len(text)
	} else {
		end += i
	}
	return end, TrimURL(text[:i], text[i:end]), true
}

// TrimURL drops what follows a bare URL in prose; before is the text in front
// of the URL on its line. It drops trailing punctuation, quotes, backticks, closing
// brackets and the * and ~ emphasis markers; a trailing ) only while the URL
// has more ) than (; and a run of _ only when it closes the same run opened
// right before the URL, or right before the [label]( whose destination the
// URL is. So **https://x/a** and **[t](https://x/a_(b))** link https://x/a
// and https://x/a_(b), while a bare https://x/#object.__init__ keeps its
// underscores.
func TrimURL(before, link string) string {
	runs := underscoreOpeners(before)
	// The loop never drops a (, so each dropped ) removes one unmatched ).
	unmatched := strings.Count(link, ")") - strings.Count(link, "(")
	for link != "" {
		n := 1
		switch last := link[len(link)-1]; {
		case strings.IndexByte(".,;:?!]>\"'`*~", last) >= 0:
		case last == ')' && unmatched > 0:
			unmatched--
		case len(runs) > 0 && strings.HasSuffix(link, runs[len(runs)-1]):
			// The end of the URL meets the outermost opener first.
			n = len(runs[len(runs)-1])
			runs = runs[:len(runs)-1]
		default:
			return link
		}
		link = link[:len(link)-n]
	}
	return link
}

// underscoreOpeners lists the runs of _ among the emphasis markers (*, _ and
// ~) that end before, innermost first. When before ends with a link's
// [label](, the markers are those in front of its [.
func underscoreOpeners(before string) []string {
	if label, ok := strings.CutSuffix(before, "]("); ok {
		i := strings.LastIndexByte(label, '[')
		if i < 0 {
			return nil
		}
		before = label[:i]
	}
	var runs []string
	for before != "" {
		c := before[len(before)-1]
		if c != '*' && c != '_' && c != '~' {
			break
		}
		start := len(strings.TrimRight(before, string(c)))
		if c == '_' {
			runs = append(runs, before[start:])
		}
		before = before[:start]
	}
	return runs
}

func decorateTokens(text string, pieces []Piece, theme spaceview.Theme, decorate Decorator, prose bool) []Piece {
	if decorate != nil {
		return decorate(text, pieces, theme, prose)
	}
	for i := 0; i < len(text); {
		if end, link, ok := URLAt(text, i); ok {
			pieces = Overlay(pieces, i, i+len(link), func(p Piece) Piece {
				if p.Act.Kind == IntentLocalFile || p.Act.Kind == IntentNone && p.Act.Value != "" {
					return p
				}
				p.Style.FG, p.Style.Underline = theme.Label, true
				p.Act = Action{Kind: IntentURL, Value: link}
				return p
			})
			i = end
		} else {
			i++
		}
	}
	return pieces
}
