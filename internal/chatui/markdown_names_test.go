package chatui

import (
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// Compatibility names of the shared renderer that only tests use.
type tableInfo = markdownview.TableInfo

const (
	copyLabel       = markdownview.CopyLabel
	fenceNone       = markdownview.FenceNone
	maxBodyRows     = markdownview.MaxBodyRows
	strikeOn        = markdownview.StrikeOn
	maxTableRows    = markdownview.MaxTableRows
	maxTableColumns = markdownview.MaxTableColumns
	tableFloor      = markdownview.TableFloor
	tableSlack      = markdownview.TableSlack
)

var (
	cardPad        = markdownview.CardPad
	codeCard       = markdownview.CodeCard
	codeCards      = markdownview.CodeCards
	tableCells     = markdownview.TableCells
	tableRowRule   = markdownview.TableRowRule
	waterFill      = markdownview.WaterFill
	widestGrapheme = markdownview.WidestGrapheme
)

func fitTable(wm ansi.Method, lines []markdownview.DisplayLine, first, width, rowsLeft int, theme spaceview.Theme) [][]markdownview.BodyRow {
	rows, _ := markdownview.FitTableLayout(wm, lines, first, width, rowsLeft, theme)
	return rows
}

func parseMarkdownLine(text string, theme spaceview.Theme) markdownview.DisplayLine {
	doc := markdownview.Parse(text, markdownview.ParseOptions{Method: ansi.WcWidth, Theme: theme})
	return doc.Lines[0]
}
