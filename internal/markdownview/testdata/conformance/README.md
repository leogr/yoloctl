# Markdown conformance corpus

`TestConformance` (in `internal/markdownview/conformance*_test.go`) runs every
numbered example of the two published specs through the shared renderer and
compares what a reader sees with what the published HTML shows.

## Inputs

| File | Source | SHA-256 |
|---|---|---|
| `commonmark-0.31.2-spec.json` | <https://spec.commonmark.org/0.31.2/spec.json> | `d431b29d97b6f73e69d547109cf5081578fac931e72afe95639ebe766c1b2a20` |
| `gfm-0.29.html` | the published GFM spec, <https://github.github.com/gfm/>, version 0.29-gfm (saved 2026-12-14) | `b153d814fdfc8624bb6da7449162c1cd707a637f7d1c1b636eb44b9cf63fa220` |

The CommonMark Spec is by John MacFarlane; the GitHub Flavored Markdown Spec
is by GitHub and the CommonMark contributors. Both are licensed
[CC BY-SA 4.0](https://creativecommons.org/licenses/by-sa/4.0/); the files
are unmodified. The test refuses a file whose SHA-256 differs.

Extraction: each JSON entry gives `example`, `section`, `markdown` and
`html`. On the GFM page each `div.example` gives its number from its `id` and
two code columns, `language-markdown` and `language-html`, read as text; the
page's `→` is the tab it stands for. The section is the preceding `h2`
without its number. IDs are `CM 1`–`CM 652` and `GFM 1`–`GFM 677`, each
number exactly once; an input both specs share keeps both IDs.

## What is compared

Both sides become one record per block, in reading order:

- the block: paragraph, heading level, code block with its info word and
  lines, rule, table row (header or body, alignment, cells), empty list item;
- its containers: quote depth, and per enclosing list item its marker as
  shown on the item's first block (`-`, or the number with its delimiter),
  followed by `⏎` when the marker stands alone on its row above that block;
- its inline content: text, bold, italic, inline code, strikethrough, link
  destination, picture alt text and destination, and line breaks.

The expected side parses the published HTML as inert data, as a browser
builds the document; no Markdown parser runs on it. Raw HTML in an example
counts as the elements and text a browser shows for it.

The actual side calls `markdownview.Parse` with the shipping options and
in-memory admission (every destination is an address, every picture one
shown now), so recognizing an address is measured apart from permission to
open it, then `Layout` at 160 columns in the dark theme. It reads only
exported output: `DisplayLine` text, pieces, quote depth, list items,
fences, tables and hidden lines, and `BodyRow` runs. A block belongs to the
open list items whose content column it reaches: prose by its text's
indentation, a code card, table or rule by the blank columns drawn before
it (`Indent`), a quote by those before its bars (`QuoteIndent`). Markers
before the innermost one on a row (`• • foo`) open their own items. A marker
alone on its row belongs to the item's next block; an item that ends without
one is empty. Every painted row is
checked against its line: a copyable run shows the line's bytes verbatim and
carries the action of the text under it, the hit test at each column agrees,
no decoration carries a link's action, and no visible byte is left unpainted.
A failure is recorded as a `paint` block.

Deliberate normalizations, applied to both sides:

- ASCII whitespace folds to one space; a run holding a line break becomes
  `⏎`. The terminal keeps source lines, so a soft and a hard break both show
  as a line break: both must appear where the HTML has one. Whitespace at
  either end of a block is not shown. Spaces inside inline code stay.
- A line break shows no marks of its own: it takes those its two
  neighbours share.
- Tabs in code expand at four-column stops.
- Destinations are percent-encoded as the CommonMark reference renderer
  writes `href` and `src`.
- Bold inside a heading or header cell is the block's own appearance.
- The picture caption glyph `▣ ` is a decoration, like a list bullet.
- An ordered item's delimiter: the terminal shows the one its author wrote
  (`.` or `)`), and the published HTML keeps none, so both sides write `.`.
- A paragraph or heading without text shows only spacing, so it is no
  block.
- A line feed written as a character reference (CM 39) reads as the space a
  browser shows; the published HTML writes it like a soft break, so only
  the Markdown source can tell it apart.

Not observed: link titles, tight versus loose lists, the boundary between
two adjacent lists of the same kind, the order of quote and list nesting
(only depths), and how a heading looks (only its reported level).

The record's `normalizations` list names each of these with the examples it
affects, measured on every run, so what a reader sees and the comparison
leaves out still has its IDs. Block boundaries come from `DisplayLine.BlockIndex`;
a renderer that sets none, such as the parent, gets them from blank lines and
line kinds, so two blocks with no blank line between them read as one.
Heading levels come from `DisplayLine.Heading` once it exists; until then the
levels the terminal shows alike are one class (`h1/4-6`), and level 2, bold
body text, reads as a bold paragraph. Chat's own layer is compared with
this renderer in `TestChatConformance` (below); Follow and the preview paths
are not run here.

## The variance record

`variances.json` lists every example that differs, numbered in published
order, with its expected and actual records. Each one belongs to exactly one
reason with a status:

| Status | Meaning |
|---|---|
| `defect` | a divergence this ticket corrects |
| `pending` | awaits leogr's decision; recorded so it stays visible |
| `proposed-limit` | a terminal difference recommended to keep, awaiting approval |
| `limit` | a terminal difference leogr approved; `approval` says where |

A `pending`, `proposed-limit` or `limit` reason shows one of its examples as
a person sees it: the Markdown, the terminal's rows at 60 columns and the
published HTML a browser shows. A defect never reaches leogr as a limit, and
neither does anything the runner causes: that is fixed in the runner.

The test fails on a missing or duplicate ID, a difference that is not
recorded, a recorded result or expectation that changed, an entry for an
example that now matches, an ID without exactly one reason, an empty
reason, an unknown status, a `limit` without an approval reference, a
decision whose example is missing or no longer shows as recorded, and a
stale `normalizations` list.

```sh
nice -n 10 go test -p 2 -count=1 -run '^TestConformance' ./internal/markdownview/
```

After a deliberate renderer change, rewrite the record from the renderer and
review its diff. Reasons keep the examples that still differ, and a defect
keeps its reason when its result changes. New differences, and a pending,
proposed or approved example whose result or expectation changed, land
under `unclassified`, which fails until each gets a reason: no decision
stands beside a result nobody saw.

```sh
YOLOCTL_CONFORMANCE_UPDATE=1 nice -n 10 go test -p 2 -count=1 -run '^TestConformance$' ./internal/markdownview/
```

A finished candidate keeps only approved limits. Its gate runs the test with
`YOLOCTL_CONFORMANCE_FINAL=1`, which also fails on every `defect`, `pending`
and `proposed-limit` reason; a baseline or a build in progress runs without
it.

```sh
YOLOCTL_CONFORMANCE_FINAL=1 nice -n 10 go test -p 2 -count=1 -run '^TestConformance$' ./internal/markdownview/
```

To measure another tree, such as the parent, copy the `conformance*_test.go`
files and this directory into it and run the same test; it reads the new
`DisplayLine` fields (`BlockIndex`, `Heading`, `QuoteIndent`, `Indent`) by
name, so it compiles without them.

`TestChatConformance` in `internal/chatui` runs the same examples through
chat's message body and holds it to this renderer: each example chat paints
differently is in `internal/chatui/testdata/conformance-chat.json` with a
reason.
