# Shared Markdown renderer

Verification: `c002090eddcdca313757a08ecf853fbffc5779d6` and accompanying changes.

[FACT] `internal/markdownview` owns the pure Markdown parsing,
lexer, logical lines, layout, source maps and copy/hit geometry. `Parse` takes
text, source mode, theme, `ansi.Method` and optional synchronous decorator and explicit-link policy;
`Layout` produces styled rows with logical byte ranges, table fragments and
an explicit display-limit flag. `Paint` converts those runs to terminal text.
The package owns no model, transport, file reader, cache, clipboard or opener.
Styles and themes reuse `spaceview`. Rendered mode uses Goldmark v2.1.17,
vendored with a patch for linear column counting on nested TAB markers.
Source mode uses `sourceLines`, with no Markdown parsing. [22](#source-22)
[1](#source-1) [2](#source-2) [3](#source-3)

[FACT] Layout seeks through ordered, nonoverlapping pieces when a line has
enough repeated fragment scans to pay for one order check. Fitted tables
seed one cursor per column because their visual rows interleave columns.
Small piece lists and reordered or overlapping decorator output use the
full scan in supplied order. [21](#source-21)

[FACT] Parsing sanitizes invalid UTF-8 and controls, normalizes line endings
before parsing. Display lines expand tabs with the chosen width method;
styled spans and source maps move with them. Tables retain 32-column,
512-body-row and aligned-text budgets; layout defaults to the 16,384-row bound and
its existing notice. `LayoutOptions.UnlimitedRows` lets the file view render
its complete admitted document; chat leaves that option unset. Code-card copy intents retain block source bytes. These
are the display limits; see [conformance](markdown-conformance.md) for the recorded spec differences.
[2](#source-2) [4](#source-4) [5](#source-5)

[FACT] Styled run boundaries survive in the composed cells. Measuring a
stripped row can join a Prepend or spacing mark with its neighbour and report
a different width. The width tests put a sentinel after the composed row and
check its cell. Prepend marks remain visible and copyable. On host emission,
the shared writer can correct width drift after sufficient cleared padding.
A suffix with too little padding can remain locally displaced.
[20](#source-20) [Host rendering](terminal-rendering.md#source-29)

[FACT] Within that subset: a table pipe inside a code span on its line stays in
its cell (`tableSeparators` pairs backtick runs as inline code does, in one
pass with a binary search per run); headings stay bold at cell size, level 1 in
the accent, 2 in body text, 3 in the label colour, 4–6 in the accent. Ordered
items count from their list’s start number and retain the author’s delimiter; decorative padding right-aligns
the numbers of a run of same-indentation items (deeper items continue it, other
lines end it). Ordered and bullet items wrap under their text unless that column
would be under 8 cells. A rule line is a decorative rule as wide as the text;
table delimiters win. Rule spellings, setext and closing-hash headings, nested
quotes, TAB-indented items, indented code and a small HTML subset are in the
[tolerant rules](markdown-tolerant.md). `<http(s)://…>` shows without brackets as a
URL intent that decorators never re-style. Padding, gutters and rules are
never copied; source maps drop the brackets as markup.
[2](#source-2) [5](#source-5) [14](#source-14)

[FACT] Every inline code span has the theme’s `Code` shade, including a span
of spaces. Fenced code fills the text width beside its container’s gutter.
A selection overrides the shade. For 16-color hosts Chat and Follow use gray
(palette 8 in dark, 7 in light); the TUI passes the host profile in
`YOLOCTL_TUI_HOST_COLORS`. Source view stays literal. [24](#source-24)

[FACT] Fitting tables keep alignment. If a viewport allocation exceeds the
byte budget, layout tries tighter allocations and keeps the widest that fits
before fallback: widening alone retains an admitted table form.
Aligned/natural-width padding keeps `2*source+4096`; genuinely narrowed table
layouts use the larger of that allowance and 2 MiB (the existing whole-file
follow size), so ordinary long wrapped tables stay open. Repeated labels keep
the source-relative check. The allowance is never lower than before. [19](#source-19)
Cached cell measurements reject impossible retry widths before full wrapping.
[17](#source-17) Noncompact layouts retain their 16-cell readability cutoff. Rejected padding keeps bounded
unpadded logical cells; neither natural fit nor the final text route rebuilds
padding beyond `2*source+4096` bytes. Labelled output counts repeated headers,
notices, indentation and blank rows before emission. If it
cannot fit, a limit notice precedes bounded text; over 32 columns/512 records
keeps the existing literal route with a notice. Notices/labels are decorations;
copy keeps logical cell ranges, Quote keeps TAB-separated cells and source mode
is unchanged. The notice anchors to the first visible value, not a hidden
header. Matched-mode tests do not establish native terminal parity. [15](#source-15)

[FACT] Chat/follow use width-only table choices. If columns can hold their
longest unbreakable runs, headers/cells wrap with all rows open, no controls
or reserved gutter. Table-only breaks follow spaces, `- / _`, or adjacent
two-cell graphemes. Otherwise compact columns require their widest grapheme
plus an ellipsis (capped by natural width); headers wrap whole runs or truncate
with …, body rows start closed. Labelled rows follow only after compact refusal.
Explicitly opened compact body cells may break long runs. [18](#source-18)

[FACT] In compact tables ▸ opens clipped cells, ▾ closes;
expansion shares the table byte/row budget and refuses visibly. Controls and …
are decorations. Ellipsis hits include the hidden tail; crossing compact cells
copies whole reached cells, while within-cell partial drags stay partial.
The pure renderer emits inert toggle intents; views own state. [16](#source-16)

[FACT] Ordinary `Parse` omits per-byte source maps. `MapSource` explicitly
requests `LineSource` mappings into sanitized source, including dropped markup
and whole replacement units. `SourceSelection.Exact` tries the same bounded
source/fence reconstruction and re-render comparison; `TableText` returns
selected table cell text. Callers provide the matching pure renderer and
retain selection eligibility, refusal messages and insertion effects. Quote
validation can restore the original link definitions and their hidden source
rows. List excerpts may change prose indentation and remove corresponding
leading spaces from subsequent rows. Code rows still match exactly, prose
stays prose, and mapped units stay whole.
[6](#source-6) [7](#source-7)

[FACT] Caller admission can render an explicit clickable link's label once,
with its destination retained in a typed local-file or URL intent. Inert links
keep their destination echo; source mode remains literal. Matching brackets, nested emphasis, code,
reference definitions, escapes and destination parentheses are interpreted by
the parser. Only a first reference definition used by a clickable link or
picture is hidden; unused definitions are literal source lines with ordinary
address and token actions. A hidden definition’s list marker moves to the
item’s visible text or remains on a marker-only row. Links and
their echoes inherit enclosing emphasis and strike.
Code spans close at the next backtick run of the opener’s length, including
inside styled runs, and stay opaque to token decoration. Struck pictures
remain literal. An empty link label shows the
destination once as plain text. Replacement mapping preserves whole-link
Quote, including beside autolinks. The raw-destination pass uses the same
grammar and excludes destinations or message labels tainted by removed
controls. Table-cell checks apply the same tolerant tag removal and inline-only
paragraph grammar as display. HTTP(S) addresses in literal text use the existing scanner and caller
admission. A split literal address can be reparsed as plain text in the
affected document or cell, retaining its original bytes and source offsets.
All bare HTTP(S) addresses use the same trailing punctuation trim.
A message link label is checked after inline projection so removed tags cannot
disguise a different reference. A bare URL is admitted only after the visible row is complete; it stays inert when removed markup
or escapes make the visible address extend past its target. Decoded controls cannot enter destination policies or painted
link echoes and picture captions. The parser performs no readability or opener work. See
[Markdown navigation](markdown-navigation.md). [5](#source-5) [7](#source-7)
[23](#source-23)

[FACT] Shared URL, local-file, message and code-copy regions carry inert intents. Other action kinds
and payload strings are opaque caller data. With no decorator, mentions and
bare message references and channel names remain ordinary text. Matching
explicit `m:` links show one token in Follow; only a caller-admitted message
intent acts in Chat. Message URIs stay outside file admission. Chat supplies its token
recognition/style ordering through a decorator and thin adapters. Identity
resolution, loaded-preview lookup, table-preview eligibility, cache invalidation,
message selection, Quote/reply/undo and host effects stay in chat.
[1](#source-1) [8](#source-8) [9](#source-9)

[FACT] `ApplyReplacements` updates text, spans and original-copy ranges for
ordered, nonoverlapping replacements whose endpoints align to piece boundaries.
Chat chooses those ranges and labels. `ReplacementBounds` widens hits to whole
replacements; `ReplacementSourceMap` composes with explicit source maps, so
whole previews copy/quote their original token and partial ones stay inexact.
A table row's cell ranges and forced breaks move with the text, and so do an
earlier pass's copy ranges that no new replacement covers (a file chip's
label beside an expanded message reference keeps both); text inserted at such
a range's start moves it, and ranges are kept by start, end, then copy
offset, so copying a line gives back its original text. An `Atomic`
replacement stands for its original in a table: the layout measures it as the
original and table wrapping offers no break inside it. `DrawnWhole` reports
whether a layout draws a byte range in one piece on one row. Table Quote builds
each field with the replacement-aware copy.
[10](#source-10) [11](#source-11)

[FACT] Frozen chat fixtures, updated only by intended rendering changes, cover 192 combinations of eight content domains,
widths 20/80/120, both themes, both width methods and source/rendered mode:
styles, rows, painted text, hit/action ranges, copy and source-selection results.
Plain-consumer tests exercise the same package without chat resolution, lazy
maps, opaque replacements and the existing row limit. These tests establish
component parity, not native terminal, live-room or future file-view behavior.
[12](#source-12) [13](#source-13)

## Sources

1. <a id="source-1"></a> [Public document API](../../internal/markdownview/document.go#L1) — `ParseOptions`, `Parse`, `Layout`, `RenderText`, intents and default URL decoration.
2. <a id="source-2"></a> [Logical lines and layout](../../internal/markdownview/body.go#L32) — `DisplayLine`, `sourceLines`, `bodyRows`, `tableLines`, `CodeCard`; document.go `Parse` chooses source or rendered mode.
3. <a id="source-3"></a> [Rows and painting](../../internal/markdownview/rows.go#L21) — `Run`, `Paint`, `WrapRanges`, `HitRun`, `ActionAt`.
4. <a id="source-4"></a> [Sanitization and tabs](../../internal/markdownview/render.go#L11-L26) — `Plain`, `ExpandTabsMap`, fence helpers; width.go owns selected-method clipping.
5. <a id="source-5"></a> [Inline walk](../../internal/markdownview/gm_walk.go#L1851) — `node`, `text`, `code`, `link`, `image`, `picture`, `autolink`, and `expandLineTabs`. highlight.go holds the code lexer.
6. <a id="source-6"></a> [Source mapping](../../internal/markdownview/quote.go#L10) — `SourceMap`, `LineSource`, `TableText`, `LineStart`, `LineEnd`, `Fenced`.
7. <a id="source-7"></a> [Source selection](../../internal/markdownview/selection.go#L22) — `SourceSelection.Blank`, `Exact`.
8. <a id="source-8"></a> [Chat adapters](../../internal/chatui/markdown.go#L10) — aliases, `chatDecorator`, `displayLinesMap`, `bodyRows`.
9. <a id="source-9"></a> [Chat Quote effects](../../internal/chatui/quote.go#L26) — eligibility, source assembly, `quoteSpans`, `quoteSelection`, `insertQuote`; body.go keeps token identity recognition and preview.go keeps preview lookup/cache decisions.
10. <a id="source-10"></a> [Generic replacements](../../internal/markdownview/replacement.go#L10) — `Replacement`, `ApplyReplacements`; atomic measuring in table_words.go `measuredText`, unbroken wrapping in rows.go `wrapRanges`, quote.go `TableText`.
11. <a id="source-11"></a> [Replacement geometry](../../internal/markdownview/preview.go#L5) — `TextSub`, `ReplacementBounds`, `ReplacementSourceMap`, `DrawnWhole`, `atomicIn`.
12. <a id="source-12"></a> [Frozen chat parity](../../internal/chatui/markdown_parity_test.go#L1) — `TestMarkdownFrozenParity`, testdata/markdown-parity.json; no regeneration path.
13. <a id="source-13"></a> [Plain-consumer regressions](../../internal/markdownview/document_test.go#L15) — generic render/layout, explicit maps, replacement copy/refusal and limit metadata; highlight_test.go retains the lexer corpus.
14. <a id="source-14"></a> [Display rules](../../internal/markdownview/improvements_test.go#L64-L324) — list alignment, wrapping, rule and autolink tests; gm_walk.go `prefix`, `prose`, `number`, `drawnMarker`; body.go `HeadingColor`, `listRanges` and `tableSeparators`; inline.go `alignOrdered`.

15. <a id="source-15"></a> [Counted table fallbacks](../../internal/markdownview/table_fallback.go#L12) — `TableFitReason`, `labelledTable`, `fitTableInView`; body.go `tableLines`, `FitTableLayout`, `bodyRows`; table_fallback_test.go covers cutoffs, budgets, source/Quote and matched modes; wide_window_test.go covers widening and the widest admitted allocation.

16. <a id="source-16"></a> [Compact rows](../../internal/markdownview/table_compact.go#L1) — `compactTable`, `CompactSelection`; table_compact_test.go covers bounds, copy and matched width modes.

17. <a id="source-17"></a> [Retry cost bound](../../internal/markdownview/table_budget.go#L1) — `measureTableBudget`, `couldFit`; table_budget_test.go checks conservative admission and benchmarks the guarded sparse case.

18. <a id="source-18"></a> [Width-only table choices](../../internal/markdownview/table_words.go#L1) — `tableRunWidth`, `tableLayoutLines`; body.go `tableLines`, `fitTableColumns`; rows.go `tableWrapRanges`; table_compact.go `compactTable`; table_responsive_test.go and table_words_test.go cover shape, headers, width modes and table-only breaks.

19. <a id="source-19"></a> [Pane-bounded allowance](../../internal/markdownview/table_limit.go#L1) — `tableLayoutBudget`; table_long_test.go covers ordinary45/120-row tables, width sweeps, expansion and generated sparse output; body.go `tableLines` keeps its aligned guard.

20. <a id="source-20"></a> [Styled width and copy](../../internal/markdownview/width_limit_test.go#L23) — `assertStyledWidth`, `TestStyledGraphemeRenderWidth`, `TestPrependMarksArePreserved`.

21. <a id="source-21"></a> [Piece traversal](../../internal/markdownview/piece_seek.go#L1) — `canSeekPieces` and `piecesAt` in `bodyRows`, `fitTableColumns`, `labelledTable` and `compactRecord`. Verified at `6411776` and accompanying changes.

22. <a id="source-22"></a> [Parser](../../internal/markdownview/gm.go#L61) — `newGMParser`; gm_addresses.go `gmLiteralAddresses`, `sameParsedLinks`; go.mod pins the replacement; third_party/goldmark.patch and scripts/vendor-goldmark.py `--check --test` reproduce the vendor.
23. <a id="source-23"></a> [Raw destination admission](../../internal/markdownview/unsafe_links.go#L16) — `UnsafeDestinations`; gm_walk.go `labelEnd`, links.go `linkShape` and `messageShape`.
24. <a id="source-24"></a> [Code shade](../../internal/markdownview/body.go#L214) — `CodeCard`, `CodeCards`; gm_walk.go `code`; spaceview theme.go `BasicColors`; chatui and followview `setTheme`; termio hostcolors.go, tui/term session.go `childEnv`; code_shade_test.go in all three packages.
