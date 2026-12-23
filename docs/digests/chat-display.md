# Native chat message display

Verification: `c002090eddcdca313757a08ecf853fbffc5779d6` and accompanying changes.

[FACT] Chat uses the shared Markdown parser/layout through thin aliases and
wrappers; identity decoration, loaded previews, caches and host effects remain
in chat. [1](#source-1)

[FACT] A transcript build keeps each shown message's assembled body rows and
reuses them at the next build of the same width when that message's wrapped
rows, mark and inert actions are unchanged, so a new message or a selection
move reassembles only what changed. A build at another width keeps none. [9](#source-9)

[FACT] Display text renders level-styled headings, quotes, bullets, number-aligned
ordered items (both kinds wrap under their text), `---` rules, fenced code and tables,
plus shaded inline code with no added padding, strong, italic, bold-italic, strikethrough and
links with their admitted label once or pending destination echo, including
inside emphasis and strike, and `<http(s)://…>` without brackets; unpaired markers and snake_case stay
literal. Markdown escapes and entities decode. Tables need a matching delimiter
row and end at a blank line or another block; a plain line directly under a
table becomes a row; a pipe inside a code span stays in its cell; past 32 columns, 512 body rows or twice their
source plus 4 KiB once aligned, they stay text. Wider tables water-fill the
view (column floor 4 cells or widest grapheme) and wrap cells in place, or
wrap as prose if floors, that budget or the row limit forbid it. Prose wraps
at spaces, code per grapheme; rows keep their display line's byte range,
table rows their cell fragments. Decorative solid rules separate consecutive
body rows in Chat and Markdown Follow, including wrapped layouts. Horizontal
strokes are dim. Each column divider (` │ `) uses the adjacent content rows'
frame color, keeping its gaps. The header uses the frame-colored `─┼─`.
Decorations add no copied or quoted text. [5](#source-5) A table gets one empty row on each side whose
neighbouring source line is not blank (empty or whitespace-only), never at the
message's edges, once whatever its layout; blank lines stay as written. These
spacers copy nothing, a press on one starts at the line beyond it, and every
row, spacer or frame, counts toward the 16,384-row limit.
Fenced code has the theme’s `Code` shade across the available width inside
its container: a dim label row, the code, a padding row. A non-empty
block's label row ends in a `copy` button (the label truncates first; a card
narrower than the button omits it) that copies the block's source lines.
A built-in lexer colors keywords, strings, comments, numbers, types and keys
for common languages named by the fence's first word (Go, Python, JS/TS, Rust,
C/C++, Java, C#, Kotlin, Swift, Ruby, PHP, Lua, shells, SQL, Dockerfile, Make,
JSON, YAML, TOML, diff), carrying block comments and multi-line strings across
lines; it only styles bytes, and other languages stay plain.
[2](#source-2) [6](#source-6) [7](#source-7) The parser recognizes addresses, including in cells. Chat decorates prose
with `@mentions`, message references and selectable `#channel` names; own
mentions stand out. The same token decorators leave parsed non-prose alone. Source mode shows Markdown syntax.
Incoming terminal controls are inert. [2](#source-2) [3](#source-3) [4](#source-4)

[FACT] Reply rows, the composer and message previews show a whitespace-folded
summary of the first visible parsed block, using the literal question prompt or the established
verified outcome label when applicable. Code body text is literal; fence
markers and link echoes are omitted. A shown unused reference definition can
be the summary’s first block. The summary cache accounts for the message’s
link and picture admission when its text can contain definitions. Reply and reference budgets remain 60
and 24 runes respectively at grapheme boundaries. [12](#source-12)

[FACT] In chat message text including source view, the display replaces
U+202A–U+202E and U+2066–U+2069 with amber `⟐`. Topics, names and
one-line notices replace Unicode format characters (category Cf). The channel
picker marks topics, and the participant card marks away reasons. A
generated mark is inert and hovering it names the original code point.
Alt+Y and code copy keep the original bytes. [10](#source-10) [11](#source-11)

[FACT] Chat layout uses its renderer-compatible width method throughout wrapping,
tables, tab expansion, composer geometry and chrome; supported mode-2027 reports
switch from wcwidth to grapheme widths. [8](#source-8)

## Sources

1. <a id="source-1"></a> [Shared renderer boundary](markdown-renderer.md).
2. <a id="source-2"></a> [Shared body rendering](../../internal/markdownview/body.go#L32) — `DisplayLine`, `bodyRows`, `CodeCards`, `tableLines`, `FitTableLayout`, `WaterFill`; gm_walk.go `gmParseLines`; chat delegates through markdown.go and decorates in body.go.
3. <a id="source-3"></a> [Inline Markdown](../../internal/markdownview/gm_walk.go#L1851) — `node`, `code`, `link`, `autolink`; chatui body.go `decorateTokens`.
4. <a id="source-4"></a> [Rows and wrapping](../../internal/markdownview/rows.go#L21) — `Run`, `Paint`, `WrapRanges`, `HitRun`; chat transcript rows and anchors stay in chatui/rows.go.
5. <a id="source-5"></a> [Table row dividers](../../internal/markdownview/table_row_rules.go#L14-L29) — `TableRowRule` styles body dividers; `internal/markdownview/body.go` `fitTableColumns` has the matching content style. `internal/chatui/table_row_rules_test.go:19` checks themes, widths and gaps, with copy and Quote coverage at L93.
6. <a id="source-6"></a> [Code highlighting](../../internal/markdownview/highlight.go#L182) — `syntaxes`, `syntaxFor`, `tokenStyle`, `highlightLine`; shared body.go owns code-card/copy geometry.
7. <a id="source-7"></a> [Code-block regressions](../../internal/chatui/codeblock_test.go#L41) — exact copy, clipboard off, empty and narrow cards; shared markdownview/highlight_test.go tests lexer classes/state/fallback/tiling, chat highlight_test.go keeps the view integration.
8. <a id="source-8"></a> [Width methods and invalidation](chat-width.md).
9. <a id="source-9"></a> [Reused rows](../../internal/chatui/transcript.go#L514) — `assembleRows`, `assembledBody.reuses`, the `rowCache` use in `transcript`; tests in rowcache_test.go.
10. <a id="source-10"></a> [Message marks](../../internal/markdownview/format_marks.go#L9) — `IsReorderingControl` and `MarkFormats`; `DisplayLine.CopyText` in body.go.
11. <a id="source-11"></a> [Label and hover marks](../../internal/chatui/format_marks.go#L16) — `markedRuns`, `markLabels`, `trackFormatMarks` and `formatHint`; format_marks_test.go.

12. <a id="source-12"></a> [Summary](../../internal/chatui/summary.go#L28) — `messageSummary`, `summaryAdmission`, `clipRunes`, shared `markdownview.Summary` (summary.go L19); replyLabel in transcript.go, previewLabel/previewCell in preview.go. Verified at `955262d06` and accompanying changes.
