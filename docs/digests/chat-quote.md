# Native chat Quote

Verification: `c002090eddcdca313757a08ecf853fbffc5779d6` and accompanying changes.

[FACT] Only the chat view's own drag highlight can be quoted: the view
requests all mouse motion, so yoloctl's local tab selection does not act over
it and a host-terminal selection never reaches it. While a highlight
lies inside one confirmed message, the footer leads with a `❝ Quote` chip (also
beside a release's copy notice) and the hints offer `Alt+Q quote`. A picked
message holding the highlight lists Quote first, so Enter defaults to Quote
while message actions have focus (arrows or a chip still choose another); a
drag release or a highlight-clearing Esc returns Enter to the first action.
A highlight in an unpicked message leaves Enter to the composer. Alt+Q
(repeats ignored), the chip or the action run it.
[1](#source-1) [2](#source-2) [3](#source-3) [4](#source-4) [9](#source-9)

[FACT] Quote inserts the highlighted part's original Markdown, or a rendered
table's selected cell text, at the cursor as one editor insert (one Ctrl+Z):
a line break unless the cursor starts a line, each line as `> line` (a blank
source line as `>`; table TAB fields stay), then a blank line. Only after the
editor accepts it does Quote set the reply target (saying when it replaces
another), clear the highlight and focus the composer. It never calls the host
clipboard, so `seams.clipboard` and copy on select do not affect it; a release
still copies. Drag-copy and partial Quote omit the controls shown as
generated format marks, retaining surrounding Markdown in Quote. A full
non-table highlight keeps the original controls in Quote, even when it
selects only generated marks. A partial picture quote keeps its Markdown
syntax and destination while omitting marked controls in the alt text. Rendered table
Quote keeps its cell and tab form and omits those controls.
[1](#source-1) [5](#source-5) [6](#source-6) [10](#source-10)

[FACT] Outside a rendered table the source starts as one contiguous slice of the
message's plain text. Line builders record, on request, where each display
byte comes from: verbatim bytes; units the view writes in place of source
(bullet, tab spaces, escaped character, a link's ` (url)`), mapped only whole;
and dropped markup. Fence frames map only as whole lines (an opener start
includes the opener, a closer end the closer). Markup at either end is tried
first, then the bare slice; edge line breaks are dropped. A
[reference preview](chat-references.md) is one more unit standing for its
token, compared in token form, so the quote keeps the reference. A slice
starting inside a fence gets its opener, one ending inside its closer, or the
opener's marker when the source never closes it. The slice must render to the highlighted rows. If needed, that comparison
uses the original document’s link definitions and their visible or hidden
source rows. For list selections, prose indentation can differ; code rows
must match and prose must stay prose. When the first selected row loses
indentation or its list marker, Quote can remove the corresponding leading
spaces from subsequent rows. An edge within drawn indentation with no
source position uses the row start, or the row's first letter when its
indentation alone would make code. A quote that starts inside a list whose
shown numbers differ from the typed ones (`1. 1. 1.`) carries the numbers
shown. [1](#source-1) [6](#source-6)

[FACT] A highlight touching a recognized rendered table splits into runs of one
table's lines and of other lines, quoted in order without separators. Each
other run is such a slice; one failure refuses all. Next to a table, or reached
to a line's start or end, it takes whole source lines, so markers of lines that
render empty and fenced blank lines stay; blank lines at either end go. A table
run quotes no Markdown: per logical row, one line of its reached cells' displayed
text within the highlight, joined by TAB, an empty cell between them an empty
field, in any layout or wrapping. A row covered from its start or to its
end reaches its first or last cell (a whole row keeps empty edge fields);
padding or a separator at an end adds nothing, and a row reached only there
adds no line. Rule, spacers, markers and unselected headers are not copied;
with nothing left Quote refuses as no highlight; the notice is `Quoted
selected table text`. Source view, rejected tables and fences keep the slice
route; Copy is unchanged. [1](#source-1) [6](#source-6)

[FACT] Refusals change nothing, each with its own notice: no highlight,
several messages, an unconfirmed message, a file or image message outside
source view, an endpoint inside a unit or a slice that renders differently
(widen it or use source view), or a quote over the draft's byte or line limit.
Two lines of a size-rejected table render as a table on their own, so they are
refused. [1](#source-1)

[FACT] Hidden lines (setext underlines, comments, tag-only lines) and `<br>`
parts keep the contiguous source slice; a whole-line end takes a line's hidden
tags and a setext heading's underline, a selection inside tagged text quotes it
bare, and indented code quotes its indentation (see the
[tolerant rules](markdown-tolerant.md)). A line that renders differently alone
is refused if it also fails the comparison with its original context.

[FACT] Quoted Markdown source renders fenced code, tables, lists and inline
formatting inside a quote gutter. A quoted command fence is ordinary code,
with Copy Code reading the block without its enclosing markers. Source and
rendered view pick the same first code block. Rendered table Quote retains
TAB-separated cell text, and Markdown-looking cell bytes
may render once sent. Source view maps every highlight except a cut tab.
[6](#source-6) [11](#source-11) [12](#source-12)

[FACT] Regressions cover the block, reply, clipboard off, links, emphasis,
cuts, source view, markers, placement, undo, fences, a rejected table, every
refusal, the chip, hints, action, help and Enter; table ones cover examples,
cuts, cell edges, endpoints, drags, mixed runs, layouts, code-span pipes, undo
and limits. The mapping returns the renderer's lines, and for eight
short fixtures every pair of grapheme endpoints, frame and rule rows included,
in both views, quotes source rendering to the highlight (allowing list
indentation changes), refuses, or over a
table matches independently derived cell text; a whole message always quotes.
They use fake callbacks, not a live room. [7](#source-7) [8](#source-8) [9](#source-9)

## Sources

1. <a id="source-1"></a> [Chat Quote](../../internal/chatui/quote.go#L26) — refusal notices, `quoteTarget`, `quoteSource`, `quoteSpans`, `quoteBlock`, `quoteSelection`, `insertQuote`; pure mapping delegates to markdownview.
2. <a id="source-2"></a> [Footer](../../internal/chatui/view.go#L977-L1120) — `noticeRuns`, `quoteChip`, highlight hints.
3. <a id="source-3"></a> [Keys and actions](../../internal/chatui/model.go#L1376-L2115) — `quoteKey`, `messageActions`, `runAction` (`quote`); `clickHit` in mouse.go.
4. <a id="source-4"></a> [Mouse mode](../../internal/chatui/view.go#L469) — all-motion reporting; `selectionTarget` (internal/tui/selection.go L58-L69) selects locally only when a live tab tracks no mouse.
5. <a id="source-5"></a> [Help](../../internal/chatui/overlay.go#L114-L132) — Messages and Selecting text rows.
6. <a id="source-6"></a> [Shared line builders](../../internal/markdownview/gm_walk.go#L113) — `gmParseLines`, `gmInlineText`, `prose`, `fence`, `table`; body.go `sourceLines`, `tableLines`, `TableCells`; quote.go `SourceMap`, `TableText`, and selection.go `SourceSelection.Exact`.
7. <a id="source-7"></a> [Quote regressions](../../internal/chatui/quote_test.go#L1-L449) — nine tests, `TestQuoteInsertsTheSourceAndReplies` through `TestQuoteEveryHighlightIsExactOrRefused`; quote_refused_test.go and quote_indent_columns_test.go cover whole indented rows,
continuations, partial indentation and reference links; quote_from_item_text_test.go covers drags across list rows and numbered items; definition_lines_test.go covers selections across hidden definitions; summary_test.go covers visible definitions; `TestTableSpacersCopyNothing` in table_spacing_test.go (L156-L223).
8. <a id="source-8"></a> [Table Quote regressions](../../internal/chatui/quote_table_test.go#L1-L393) — eight table tests; markdown_improvements_test.go covers list drag/Quote, autolink and rule Quote.
9. <a id="source-9"></a> [Enter regressions](../../internal/chatui/quote_enter_test.go#L1-L166) — five Enter tests; `escape` (model.go L1676) and `mouseUp` (mouse.go L325) reset the action.
10. <a id="source-10"></a> [Format-mark copy and Quote](../../internal/chatui/format_marks_test.go#L60) — partial and full highlights, literal diamonds, rendered table cells and whole-message copy.
11. <a id="source-11"></a> [Quoted block regressions](../../internal/chatui/quote_markdown_test.go#L13) — a quoted fence alongside a real command, choice examples, and Quote from a rendered quoted table.
12. <a id="source-12"></a> [Copy Code selection](../../internal/markdownview/render.go#L74) — `FirstCodeBlock`; Chat's `messageCode` in render.go preserves the rendered command card's copy.
