package markdownview

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// SummaryOptions are a caller's decisions for Summary.
type SummaryOptions struct {
	// Links and Images supply the same admission as the displayed document
	// when a reference definition’s visibility depends on an action.
	Links  LinkPolicy
	Images ImagePolicy
	// Outcome decides the choices outcome fence with this occurrence (as
	// ChoiceOutcome.Occurrence counts them): use with text shows text in
	// its place, use with "" leaves the fence out, and !use keeps its body
	// as literal text. nil keeps every body.
	Outcome func(occurrence int) (text string, use bool)
}

// Summary is a message's one-line summary: the first block of its parsed
// text that shows words, its whitespace folded. It is a plain projection
// of the same parse the views draw: link labels once (never the dimmed
// target after them), cells of a table's header and first row in reading
// order, a picture's caption, a code block's body without its fence. It
// paints nothing and has no action. "" means no block shows words.
func Summary(text string, options SummaryOptions) string {
	if strings.TrimSpace(text) == "" {
		return ""
	}
	captions := func(p Picture) (Action, bool) {
		if options.Images != nil {
			if act, picture := options.Images(p); picture {
				if act.Kind == IntentImage || act.Kind == IntentLocalFile {
					return Action{Kind: IntentImage}, true
				}
				return Action{}, true
			}
		}
		// A picture that the view opens as a link still has a caption in
		// the summary. Only its admitted action can hide its definition.
		if options.Links != nil && options.Links(p.Destination).Kind == IntentNone {
			return Action{}, true
		}
		return Action{Kind: IntentImage}, true
	}
	lines := Parse(text, ParseOptions{Method: ansi.GraphemeWidth, Links: options.Links, Images: captions}).Lines
	// Outcome fences are numbered as ParseChoiceOutcomes numbers them: every
	// opener, nested ones included.
	occurrence := map[int]int{}
	for n, dl := range lines {
		if dl.Fence == FenceOpen && IsChoiceOutcomeFence(dl.Text) {
			occurrence[n] = len(occurrence)
		}
	}
	for _, block := range summaryBlocks(lines) {
		if s := summaryBlock(lines[block[0]:block[1]], occurrence[block[0]], options); s != "" {
			return s
		}
	}
	return ""
}

// summaryBlocks splits lines into source blocks [start, end) by the
// parser's BlockIndex; a line of no block's content is in none.
func summaryBlocks(lines []DisplayLine) [][2]int {
	var blocks [][2]int
	for n, dl := range lines {
		switch {
		case dl.BlockIndex == 0:
		case len(blocks) > 0 && blocks[len(blocks)-1][1] == n && lines[n-1].BlockIndex == dl.BlockIndex:
			blocks[len(blocks)-1][1] = n + 1
		default:
			blocks = append(blocks, [2]int{n, n + 1})
		}
	}
	return blocks
}

// summaryBlock is one block's summary text, "" when it shows no words.
func summaryBlock(lines []DisplayLine, occurrence int, options SummaryOptions) string {
	if len(lines) == 0 {
		return ""
	}
	if open := lines[0]; open.Fence == FenceOpen {
		if IsChoiceOutcomeFence(open.Text) && !open.Nested && options.Outcome != nil {
			if text, use := options.Outcome(occurrence); use {
				return fold(text)
			}
		}
		var body []string
		for _, dl := range lines[1:] {
			if dl.Fence == FenceNone && !dl.Hidden {
				body = append(body, dl.Text)
			}
		}
		return fold(strings.Join(body, " "))
	}
	var words []string
	rows := 0
	for _, dl := range lines {
		switch {
		case dl.Hidden || dl.Decor || dl.Command:
		case dl.Table != nil:
			if dl.Cells == nil || rows == 2 {
				continue
			}
			rows++
			for _, c := range dl.Cells {
				words = append(words, shownText(dl, c[0], c[1]))
			}
		default:
			from := 0
			if dl.List.Content > 0 && !dl.List.Ordered {
				from = dl.List.Content
			}
			words = append(words, shownText(dl, from, len(dl.Text)))
		}
	}
	return fold(strings.Join(words, " "))
}

// shownText is dl.Text[from:to] without a link's dimmed target.
func shownText(dl DisplayLine, from, to int) string {
	var b strings.Builder
	at := from
	for _, p := range dl.Pieces {
		if !p.Echo || p.End <= at || p.Start >= to {
			continue
		}
		b.WriteString(dl.Text[at:max(p.Start, at)])
		at = min(p.End, to)
	}
	b.WriteString(dl.Text[at:to])
	return b.String()
}

func fold(s string) string { return strings.Join(strings.Fields(s), " ") }
