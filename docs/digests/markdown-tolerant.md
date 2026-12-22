# Markdown grammar and tolerant rules

Verification: `c002090eddcdca313757a08ecf853fbffc5779d6` and accompanying changes.

[FACT] Rendered Markdown is read with Goldmark v2.1.17's CommonMark parsers,
registered once in Goldmark's own order with its defaults off, plus GFM
strikethrough and autolinks and this package's table rule. Wrappers record where each
link or image ends, the line that explicitly closed a fence (a fence ended by
EOF or by leaving its container records none) and the HTML blocks these rules
end after one line. Table cells are read by an inline-only parser with the
same inline rules and the document’s reference definitions. Source mode applies none of this. [1](#source-1)

[FACT] A walk turns the tree into display lines, one per source line
(except that a code span's line endings become spaces, as in CommonMark,
so the lines it spans show as one: `gmInline.joined`, leogr's 08:38
choice), and
numbers blocks (`BlockIndex`) and heading levels (`Heading`). A line no block
took shows as written. A bullet marker shows as `•`. Where a code block,
table, raw HTML or rule starts on a list marker's line, the markers show on a
line of their own before it. A marker alone on its line shows its item's
first text line (a paragraph or heading on the next line) on its row
(`markerRow`, leogr's 08:39 choice); code, a table, a rule or raw HTML there
still starts on the next row. Headings, setext underlines (hidden lines),
closing `#` runs, rules, quotes, list items, code and escapes follow
CommonMark. A reference link
resolves against the document's definitions, later ones included; a
definition's visibility follows the admission rule below. A picture inside a link captions with the
link's action. Code inside emphasis keeps that style. A fence left open runs
to the end of its container; the empty line after a final line break is not
code. Tables, lists and
code cards fit within the quote gutter, one bar per level that fits; original
quote markers remain in source maps. A quote, code card, table or rule inside a
list item starts at the item's content column. The indentation is gutter, never
copied; below 8 text cells the block starts at the margin. [2](#source-2) [3](#source-3) [9](#source-9)

[FACT] List items are drawn at their parsed depth (leogr's choice 4.4): each
item takes its marker and the 1 to 4 spaces CommonMark counts before its
content, and the indentation typed before a marker is not drawn, so siblings
share one column and a lazy line shows at its item's content column. A
paragraph line's typed indentation is not drawn either; its first shown byte
maps over it. Quote may adjust list indentation across selected rows;
the quoted rows must preserve the highlighted text and code. Markers of items
around a quote that its line holds before the quote marker still show from the
source. Raw HTML lines keep their source column. [2](#source-2) [10](#source-10)

[FACT] An unmarked line after a paragraph inside a quote or list item
continues that paragraph, as CommonMark's lazy continuation does
(`lazyContinuation` is true). [1](#source-1) [4](#source-4)

[FACT] Lists nest at most 10 deep and quotes 256 (`maxListDepth`,
`maxQuoteDepth`, leogr's choice B and values): a deeper marker opens nothing,
so it and its text stay visible in the deepest container. [1](#source-1) [11](#source-11)

[FACT] The table rule splits a paragraph at each header line followed by a
delimiter row with the same number of cells. Prose before it stays a
paragraph. As in GFM 202 (leogr's choice 4.3), body rows continue until a
blank line or another block (`TableRow`): a line without a separator pipe is
a one-cell row (`TableBodyCells`). A line indented four columns in its
container ends the table and starts a native indented code block.
`gmCodeBlockParser` recognizes the pending table before its paragraph closes,
so Goldmark handles the code, including blank continuations. Ordinary paragraphs
retain their normal continuation. A header whose cell count differs stays prose.
[1](#source-1) [5](#source-5) [4](#source-4)

[FACT] A reference definition is drawn literally at its source position unless
its first matching declaration enables a clickable link or picture elsewhere
in the document. The actual resolved definition determines visibility;
duplicate unused definitions remain visible (leogr,
m:NkHe1dPRS2e1RvD3u9mxPA). A list marker whose definition is hidden moves
to the item’s first visible text or stays on its own row for a block or empty
item. A moved marker and intervening blank rows share the visible text row; each nested item keeps its own marker, including one surrounding a quote. Visible definition text retains its ordinary URL and token actions.
[1](#source-1) [2](#source-2)

[FACT] HTML is tolerated, never rendered:

- A comment closed within its lines is hidden; text after its `-->` shows as
  written. An unclosed `<!--` stays text and the Markdown after it is read
  as usual (D1). An inline comment must close on its own line, or it stays
  text (D2). The parser remembers the last possible comment closer and
checks the inline closer once per line.
- A line holding only recognized tags, such as `<details>` or
  `<summary>…</summary>`, is an HTML block of that one line: its tags hide
  and the next line is Markdown again. `<details>` collapses nothing (D3).
- `<b>`/`<strong>`, `<i>`/`<em>` and `<kbd>`/`<code>` pairs without
  attributes, matched on one line innermost first, style their text. `<br>`
  ends a display line and starts another from the same source line.
- Every other tag and attribute stays literal and inert. A block opened by
  another tag, such as `<html>`, runs to the next blank line as CommonMark
  says, and its lines show as written.
- Valid entities and escapes decode once in prose, each as one source unit.
  Decoded whitespace shows as a space and any other decoded control as U+FFFD.
  Code, raw tags and bare address bytes stay literal.

[1](#source-1) [6](#source-6) [7](#source-7)

[FACT] In a table cell `<br>` is one space with a forced break: such a table
always goes through the fit, a collapsed row shows its first line with …, and
labelled rows give each segment its own line. A `<br>` inside a link shown by
its label alone stays a space: the label maps as one unit. Cell parsing
accepts leading indentation left by removed tags or breaks. [8](#source-8)

[FACT] A hidden line keeps its place and `LineSource`, is `Decor` (never
copied) and gets no row. A `<br>` part has its own `LineSource`, the tag's
bytes ending the part before it. A dropped tag joins the character before an
opening tag or after a closing one, so a selection inside tagged text quotes
it bare and a whole line quotes its tags. Quote of table rows is the cells'
displayed text (`a b` for `a<br>b`). The re-render check uses original link definitions and accepts list
indentation changes that preserve the highlighted text and code rows. [2](#source-2) [6](#source-6)

[FACT] `tolerant_test.go` covers each rule, the corpus cases in
`testdata/tolerant` (reviewed after-text), Copy and Quote mapping and
`FuzzTolerantMarkdown`, whose seeds run in every test run. Conformance with
the published specs is in [Markdown conformance](markdown-conformance.md).
[6](#source-6)

## Sources

1. <a id="source-1"></a> [gm.go](../../internal/markdownview/gm.go#L61) — `newGMParser` (with `lazyContinuation`), `gmRecord`, the `gm…Parser` wrappers, `gmTableTransformer`, `gmCodeBlockParser`, `gmCellParagraph`, `gmBoundaryParser`, `gmDepthParser`; go.mod pins v2.1.17.
2. <a id="source-2"></a> [gm_walk.go](../../internal/markdownview/gm_walk.go#L113) — `gmParseLines`, `gap` (L190), `prefix` (L568), `prose` (L716), `markerLine` (L947), `definition` (L967), `hideUsedDefinitions` (L1093), `keepDefinitionMarker` (L1135), `html` (L1376), `table` (L1481), `dropTag` (L1574).
3. <a id="source-3"></a> [Inline walk](../../internal/markdownview/gm_walk.go#L1851) — `node`, `text`, `cleanDecoded` (L2032), `code`, `link`, `withLink`, `picture`, `autolink`.
4. <a id="source-4"></a> [Boundary and table-end tests](../../internal/markdownview/tolerant_test.go#L279) — `TestIndentedCode` ("a | b\n---|---\n    x"; "> q\n    x" continues lazily), `TestSetextHeadings` (an empty list item, CommonMark 0.31.2 example 280); table_end_test.go `TestTableEndsOnlyAtABlankLineOrAnotherBlock`, `TestIndentedCodeUnderTable`; lazy continuation matches CM 93, 232, 233, 238, 247, 250, 251 and 290–293 and GFM 63, 210, 211, 216, 225, 228, 229 and 268–271 in conformance_test.go `TestConformance`.
5. <a id="source-5"></a> [Table rows](../../internal/markdownview/body.go#L1296) — `TableRow`, `tableSeparators`, `TableCells`, `TableBodyCells`, `TableAlign`; gm.go `gmTableTransformer`.
6. <a id="source-6"></a> [tolerant_test.go](../../internal/markdownview/tolerant_test.go#L1) — rule, corpus, mapping and fuzz tests; `TestInlineTags` decodes `&amp;` once; chatui markdown_parity_test.go (an `<html>` block runs to the blank line).
7. <a id="source-7"></a> [Inline tags](../../internal/markdownview/gm_walk.go#L1757) — `tagStyled`, `tagPairs` (L1802), `bareTag`, `rawHTML`; html_inline.go `pairTags`, `stripTags`.
8. <a id="source-8"></a> [Table cells](../../internal/markdownview/body.go#L289) — `tableCell`, `cellBreaks`, `tableLines`; table_compact.go `rowClipped`; table_fallback.go `labelledTable`; `TestTableCellLineBreakInLinkLabel`.
9. <a id="source-9"></a> [Container indentation](../../internal/markdownview/body.go#L702) — `gutterColumns`, `listMinText`, `DisplayLine.QuoteIndent` and `Indent` (L42); container_indent_test.go `TestContainerIndentation`.
10. <a id="source-10"></a> [Parsed depth](../../internal/markdownview/gm_walk.go#L503) — `itemWidth`, `column` (L541), `prefix` (L568), `outerMarkers` (L666), `indent` (L302) and the first byte's map in `prose` (L810-L820); list_depth_test.go `TestListItemsDrawAtParsedDepth` and `TestItemBlocksFollowTheDrawnColumn`.
11. <a id="source-11"></a> [nesting_cap_test.go](../../internal/markdownview/nesting_cap_test.go#L32) — `TestNestingCap`, `TestNestingCapKeepsFollowingBlocks`; cost_bench_test.go `nested-markers-1MiB`, `nested-quotes-1MiB`.
