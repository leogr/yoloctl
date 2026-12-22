package chatui

import (
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// Compatibility names keep chat interaction code on the single shared renderer.
type piece = markdownview.Piece
type displayLine = markdownview.DisplayLine
type bodyRow = markdownview.BodyRow
type srcMap = markdownview.SourceMap
type lineSrc = markdownview.LineSource
type run = markdownview.Run
type action = markdownview.Action
type actionKind = markdownview.ActionKind
type quoteLine = markdownview.QuoteLine

const fenceOpen = markdownview.FenceOpen

var actionAt = markdownview.ActionAt
var deco = markdownview.Deco
var displayWidth = markdownview.DisplayWidth
var expandTabsMap = markdownview.ExpandTabsMap
var fenceMarker = markdownview.FenceMarker
var fit = markdownview.Fit
var hitRun = markdownview.HitRun
var linked = markdownview.Linked
var overlay = markdownview.Overlay
var paint = markdownview.Paint
var plain = markdownview.Plain
var runsWidth = markdownview.RunsWidth
var slicesCloneRuns = markdownview.CloneRuns
var subAt = markdownview.ReplacementBounds
var subMap = markdownview.ReplacementSourceMap
var tableText = markdownview.TableText
var truncate = markdownview.Truncate
var truncateLeft = markdownview.TruncateLeft
var wrapRanges = markdownview.WrapRanges

func chatDecorator(me string, channels channelLinks) markdownview.Decorator {
	return func(text string, pieces []piece, theme spaceview.Theme, prose bool) []piece {
		pieces = decorateTokens(text, pieces, theme, me, prose)
		if prose {
			pieces = decorateChannels(text, pieces, theme, channels)
		}
		return pieces
	}
}
func (m *Model) decorator() markdownview.Decorator { return chatDecorator(m.self, m.channelLinks) }

func displayLines(wm ansi.Method, text string, source bool, theme spaceview.Theme, me string) []displayLine {
	return markdownview.Parse(text, markdownview.ParseOptions{Method: wm, Theme: theme, Source: source, Decorate: chatDecorator(me, nil)}).Lines
}

// commandSource is the message's original text, which command fences are
// decided on (text may be its cleaned question context).
func displayLinesMap(wm ansi.Method, text string, source bool, theme spaceview.Theme, me string, srcs *[]lineSrc, diagrams func(string) (markdownview.Diagram, bool), commands func(markdownview.CommandFence) (markdownview.CommandCard, bool), commandSource string, commandDisplay func(string) string, images markdownview.ImagePolicy, policies ...markdownview.LinkPolicy) []displayLine {
	return displayLinesWith(wm, text, source, theme, chatDecorator(me, nil), srcs, diagrams, commands, commandSource, commandDisplay, images, nil, policies...)
}

func displayLinesWith(wm ansi.Method, text string, source bool, theme spaceview.Theme, decorate markdownview.Decorator, srcs *[]lineSrc, diagrams func(string) (markdownview.Diagram, bool), commands func(markdownview.CommandFence) (markdownview.CommandCard, bool), commandSource string, commandDisplay func(string) string, images markdownview.ImagePolicy, references *markdownview.ReferenceContext, policies ...markdownview.LinkPolicy) []displayLine {
	var links, showLinks markdownview.LinkPolicy
	if len(policies) > 0 {
		links = policies[0]
	}
	if len(policies) > 1 {
		showLinks = policies[1]
	}
	doc := markdownview.Parse(text, markdownview.ParseOptions{Method: wm, Theme: theme, Source: source, MapSource: srcs != nil, MarkFormat: true, Decorate: decorate, Diagrams: diagrams, Links: links, ShowLinks: showLinks, Images: images, Commands: commands, CommandSource: commandSource, CommandDisplay: commandDisplay, References: references})
	if srcs != nil {
		if *srcs == nil {
			*srcs = doc.Sources
		} else {
			*srcs = append(*srcs, doc.Sources...)
		}
	}
	return doc.Lines
}
func bodyRows(wm ansi.Method, lines []displayLine, width int, theme spaceview.Theme) []bodyRow {
	return markdownview.Layout(markdownview.Document{Lines: lines}, width, markdownview.LayoutOptions{Method: wm, Theme: theme}).Rows
}
