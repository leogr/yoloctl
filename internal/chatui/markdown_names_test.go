package chatui

import "github.com/leogr/yoloctl/internal/markdownview"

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
	fitTable       = markdownview.FitTable
	inlineMarkdown = markdownview.InlineMarkdown
	tableCells     = markdownview.TableCells
	tableRowRule   = markdownview.TableRowRule
	waterFill      = markdownview.WaterFill
	widestGrapheme = markdownview.WidestGrapheme
)
