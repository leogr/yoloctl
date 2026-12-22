# Markdown conformance

Verification: `c002090eddcdca313757a08ecf853fbffc5779d6` and accompanying changes.

[FACT] `TestConformance` runs every numbered CommonMark 0.31.2 and GFM
0.29-gfm example (CM 1–652, GFM 1–677) through `markdownview.Parse` and
`Layout` with the shipping options, the dark theme and 160 columns. Admission
is in memory: every destination is an address and every picture is shown, so
recognizing an address is measured apart from permission to open it. Both
input files are checked in unmodified with their attribution and CC BY-SA 4.0
licence; the test refuses a file whose SHA-256 differs. An input both specs
share keeps both IDs. [1](#source-1) [2](#source-2)

[FACT] Both sides become one record per block in reading order: the block
kind and heading level, code with its info word, table rows with alignment
and cells, quote depth, each enclosing list item's marker, and inline text,
styles, link destinations, picture alt and destination and line breaks. The
expected side parses the published HTML as inert data; no Markdown parser runs
on it. The actual side reads only exported output and checks every painted
row against its line: copyable bytes, the action under each column and no
action on a decoration. Whitespace folds the same way on both sides; link
titles, list tightness, adjacent same-kind lists and the order of quote and
list nesting are not observed. Chat's own layer is compared separately
(below); Follow and previews are not run here. [1](#source-1) [3](#source-3)

[FACT] `testdata/conformance/variances.json` gives each differing example
exactly one reason with a status: `defect` (to correct), `pending` (awaits
leogr's decision), `proposed-limit` (a terminal difference recommended to
keep) or `limit` (approved, with an approval reference). It lists 217 approved differences. Leogr’s decisions on
2026-12-15 cover literal raw HTML 130 and address without action 27 (08:36), a
block that cannot share its marker's row 14 (08:39), bare addresses 4 (choice
4.1), picture in a link 4, empty picture caption 2 and empty link label 1
(08:42-08:43), HTML comment rule 2 (choice 4.5). The visible unused reference
definition rule (m:NkHe1dPRS2e1RvD3u9mxPA) accounts for 31 examples, including
CM 536 and GFM 545 which supersede their earlier raw-HTML approval. CM 602
and GFM 611 keep the bare address action up to a space as on the urgent base
(team decision m:CjF0tem7T1OF547wg33jVw), so `YOLOCTL_CONFORMANCE_FINAL=1`
passes. A row holding only a code span's spaces is not blank to the runner,
as its shade shows them (08:41 rule). Each reason shows one example as a
person sees it: the Markdown, the terminal rows at 60 columns and the
published HTML. A difference the runner causes is fixed in the runner, never
recorded as a limit. The test fails on a missing or
duplicate ID, an unrecorded or changed result, an entry for an example that
now matches, a reason count other than one, an unknown status, a `limit`
without approval, a decision whose example no longer shows as recorded and a
stale `normalizations` list, which names each normalization with the
examples it affects. `YOLOCTL_CONFORMANCE_UPDATE=1` rewrites the record for
review: a defect keeps its reason when its result changes, while a new
difference, or a pending, proposed or approved example whose result changed,
lands under `unclassified` and fails until it gets a reason.
`YOLOCTL_CONFORMANCE_FINAL=1`, for a finished candidate's gate, also fails on
every reason but an approved `limit`. [1](#source-1) [4](#source-4)

[FACT] `TestChatConformance` in `internal/chatui`, an ordinary test, runs
the same 1,329 examples through chat's message body and through the shared
renderer with this test's options and admission, and compares the rows
painted at 160 columns run by run: text, style, copy bytes and action. Chat
adds its decorator (mentions, message references, channel links), visible
format marks and its message-link wrapper. `testdata/conformance-chat.json`
in that package holds each example chat paints differently, with both rows
and a reason: CM 606 and GFM 615 (`chat-mention`: in
`<foo+@bar.example.com>` the run `@bar` is a mention). The test fails on an
unrecorded or changed difference, an entry that now agrees and an unknown
reason, so chat is held to the published HTML through the shared record.
`TestChatConformanceModel` also runs every example through the actual Chat
model’s update, view and reply summary path without requesting source maps.
[5](#source-5)

## Sources

1. <a id="source-1"></a> [Conformance test](../../internal/markdownview/conformance_test.go#L21) — `TestConformance`; testdata/conformance/README.md gives the inputs, hashes, extraction, compared records, normalizations, statuses and commands.
2. <a id="source-2"></a> [Corpus reader](../../internal/markdownview/conformance_corpus_test.go#L16) — both inputs, their SHA-256 check and their IDs.
3. <a id="source-3"></a> [Observations](../../internal/markdownview/conformance_actual_test.go#L17) — `conformanceWidth`, the actual records and paint checks; conformance_expect_test.go reads the HTML.
4. <a id="source-4"></a> [Record checks](../../internal/markdownview/conformance_record_test.go#L18) — statuses, `unclassified` and the record rules; testdata/conformance/variances.json holds the reasons and IDs.
5. <a id="source-5"></a> [Chat comparison](../../internal/chatui/conformance_test.go#L43) — `TestChatConformance`, `chatConformanceRows`, `chatConformanceReasons`; testdata/conformance-chat.json in internal/chatui.
