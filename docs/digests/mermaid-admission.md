# Mermaid admission and fidelity corpus

Verification: `9829771d01bcb3ca14f7ec99e8b064f6ac77d4ba` and accompanying changes; render deadline on `910bb54b2de768615ffda1dff1d11a236b77a04a`; sequence statements, returns and note placement on `e269517af2d237f12ad66d7a7776e62a2834812c` and accompanying changes; return ends, layouts not drawn and the corpus count on `0fdcaeaf9221baab0b7a372a07ef5fb9078d8190` and accompanying changes.
Top-down renderer copy verified on `5d86629a11863f4f62a3c5cf955c87fcd0167217` and accompanying changes.

[FACT] `admit.Check` decides whether a fence may be drawn. The worker alone
prepares a renderer copy, through `RendererSource` or `TopDownSource`. The check accepts
`graph|flowchart` with TD, TB or LR (RL/BT refused) and `sequenceDiagram`; every non-blank, non-`%%` line
must be recognized, otherwise the fence is refused with `line N: reason`. A
header-less fence (only `;`, blanks or comments) is an empty diagram. Besides
syntax, only what the renderer cannot take is refused: invalid UTF-8 and
control characters other than LF (TAB included, which the worker protocol
refuses). [1](#source-1)

[FACT] Flowcharts admit ids of letters, digits and `_`; plain, quoted, `{…}`
and `(…)` nodes; `-->`, `---`, `-.->`, `==>` with `|label|` or
`-- label -->`; chains; `&` groups; `subgraph id`, `id[title]` or plain-word
titles with `end`. Other shapes, styles (`:::`, `classDef`, `style`,
`click` …), edge variants and quoted subgraph titles (drawn with their quotes)
are refused. Sequences admit `participant`/`actor` with `as`, the arrows
`->>`, `-->>`, `->`, `-->` with `+`/`-`, `Note left of|right of|over`
(two ids only with over), `alt/else/opt/loop/par/and/critical/break … end`,
`activate`, `deactivate` and `autonumber`. [1](#source-1)

[FACT] An edge label may also be one quoted Mermaid string, `|"label"|` right
after the operator or `-- "label" -->`: text without a quote, not blank and
not a Markdown string (`` "`…`" ``). The pinned renderer removes the quotes and
draws the text as it draws the same text unquoted (`#34;` becomes a quote in
both). Mermaid draws every entity code (`#name;`, `#digits;`) as its
character but the renderer only `#34;`, so a quoted label with another one
(e.g. `#quot;`) is refused naming it; `#` without that form stays text. A
quoted pipe label may hold any other character. `-- "…" -->` refuses
`-->`, `|`, `-.` and `.-` in the text: the renderer ends this form at its
first `-->`, drops the arrowhead after a `|` and draws the edge dotted after
`-.` or `.-`. A space between pipe and quote or just inside a quote (the
renderer keeps it, where an unquoted label is trimmed), a quote inside, an
unbalanced quote or text beside the string is refused. [1](#source-1) [2](#source-2) [4](#source-4)

[FACT] Shapes the pinned renderer misdraws are refused with a reason, so the
view shows their source: a pipe label after a space (drawn as part of the next
node); a `;` in an unquoted edge label (it ends the statement there; quoted, it
draws); `-.` or `.-` in an unquoted `-- … -->` label (the edge turns dotted);
entity codes other than `#34;` in node text, and every entity code in a
subgraph title or a sequence diagram, where the renderer draws even `#34;` as
typed (checked before a line's final `;` is dropped); and Markdown node text
(`` ["`…`"] ``). A `;` ending a plain subgraph title is drawn as in Mermaid and
stays admitted. [1](#source-1) [2](#source-2)

[FACT] In a sequence diagram each `;` before the first `#` ends a statement, as
in Mermaid, header line and line ends included; each is checked at its physical
line. The renderer never splits there (it draws `hi;`, fails on `end;`), so
`RendererSource` gives it one statement per line, other lines unchanged. A `%%`
statement comments out its line's rest, entity codes included; one starting
with `#` is refused. A `#`
in sequence text, and any `;` after it, is drawn as text where Mermaid starts a
comment: a known difference, kept so a `#` can be shown. [1](#source-1) [2](#source-2) [5](#source-5)

[FACT] Every note placement is admitted: renderer patch 13 draws notes and
blocks in statement order (a note after `end` below that block, one after
`alt`/`else` in that branch) and widens each frame to the notes inside it.
A block with no message inside it (nested blocks' messages count) is refused:
the renderer frames it around the next message or draws no frame.
[1](#source-1) [2](#source-2) [3](#source-3)

[FACT] Return arrows into different nodes with overlapping ranks (`C --> A`
with `D --> B`), leaving a node another return enters, or beside a forward
arrow that skips a box draw as separate lines; where a return leaving a
rounded or decision node has no cell of its own the golden is
`status: not_drawn` (renderer patches 11, 12, 14, 15; fixtures `repro-d3-*`,
`repro-split-lr`, `repro-two-*`, `repro-three-out-td`, `repro-return-*`,
`repro-skip-*`). [3](#source-3)

[FACT] Admission sets no size, count, label-length or nesting limit: diagram cost is
bounded by the worker's 64 MiB and 20 s per diagram and the 120-row drawing cap
(leogr's approved limits). [1](#source-1) [2](#source-2)

[FACT] The fidelity corpus holds 46 admitted fixtures (the earlier experiment's
samples, back-edge repros, the runtime edge-routing flowchart, narrow and rich
sequences, one construct fixture per type, CJK and combining labels, note placements) and 10
refused ones. A test draws each admitted fixture at 40, 60 and 80
columns with the embedded artifact and requires the stored golden (drawing or
status, e.g. too wide with its columns); `-update` rewrites them, after which
they need a human review. Matching goldens show the artifact is unchanged, not
that every admitted combination draws correctly. [3](#source-3)

## Sources

1. <a id="source-1"></a> [Validator](../../internal/mermaid/admit/admit.go#L44) — `Check`, `checkFlowchart`, `statement`, `node`, `edge`, `quotedReason`, `entityCode`, `anyEntityCode`, `dashQuotedLabel`, `pipeLabel`, `plainLabelReason`, `subgraphTitle`, `checkSequence`, `sequenceStatements`, `RendererSource`, `TopDownSource`, `message`, `note`.
2. <a id="source-2"></a> [Admission tests](../../internal/mermaid/admit/admit_test.go#L1) — accept/reject table (admitted note placements, quoted edge labels and misdrawn shapes included), empty headers, no size limits, unchanged source, corpus split, `TestRendererSourceSplitsSequenceStatements`, `FuzzAdmission`.
3. <a id="source-3"></a> [Fidelity corpus](../../internal/mermaid/fidelity_test.go#L1) — `TestFidelityCorpusMatchesReviewedGoldens` over testdata/fixtures and testdata/golden.
4. <a id="source-4"></a> [Quoted label drawings](../../internal/mermaid/quoted_labels_test.go#L1) — `TestQuotedEdgeLabelsDrawAsUnquoted`, `TestQuotedEdgeLabelSpecialCharactersDrawVerbatim` with the embedded artifact at 40, 60 and 80 columns.
5. <a id="source-5"></a> [Sequence statements drawn](../../internal/mermaid/sequence_statements_test.go#L1) — `TestSequenceStatementsDrawAsSeparateLines`: drawn as the same statements on separate lines.
