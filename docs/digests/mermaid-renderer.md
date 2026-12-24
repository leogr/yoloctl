# Pinned Mermaid WASI artifacts

Verification: `433a380405cd3f5dc4b1b12b2ed06a6c4ed4a96e` and accompanying changes.

Strict-width fitting verified on `b44aebcad9b93b2efaee1db48e34cb2f5982d4df`
and accompanying changes. Return corridors, ports and note order verified on
`e269517af2d237f12ad66d7a7776e62a2834812c` and accompanying changes. Return
ends and exit 6 verified on `0fdcaeaf9221baab0b7a372a07ef5fb9078d8190` and
accompanying changes. The manifest outside the embedding verified on
`e4aeb91579f92e82e7f1b49fc133dbd6744def49` and accompanying changes.

[FACT] `internal/mermaid` embeds a Mermaid text-rendering WASI command. Its
manifest stays beside it in `wasm/manifest.json`; only the artifact test reads
it. Ordinary Go builds use the committed bytes; regeneration is a
maintenance operation requiring Rust 1.95.0 and `wasm32-wasip1`. The pins name
mermaid-text 0.58.0, its registry checksum and upstream revision, the ordered
patch stack, locked dependencies, wrapper and builder hashes, and artifact hash.
The manifest binds these inputs to the embedded bytes. [1](#source-1)
[2](#source-2) [3](#source-3) [5](#source-5)

[FACT] The patch stack contains:
- sequence width fitting, keeping participant names and note words whole when
  any layout fits;
- non-rectangle back-edge port spreading, with its regression and lint fix;
- unshaded sequence block interiors;
- solid lifelines joined to messages;
- subgraph borders crossed perpendicularly, never followed;
- a simple top-down fan-out drawn as one trunk;
- decisions drawn as a shallow diamond, at least 17 columns wide;
- rectangular flowchart source borders joined to the final routed path,
  including return-edge corners and side sources separated from incoming
  arrow ports; shafted arrows at rectangular destinations;
  top-down/bottom-up rectangular fan-in ports ordered by source position and
  spaced across the available border. These changes preserve labels and the
  sequence renderer. Labels cannot overwrite another routed edge, including
  in fallback placement; alternative positions stay within the existing canvas;
- strict-width fitting for uncoloured output using shared leading blank
  columns, with the original spacing of already fitting drawings;
- every return (back edge) end in a cell of its own: a tip and the cell
  outside it belong to the edges into that node; corridors merge only into
  one node and keep their ends; a departure never starts just outside an
  incoming tip (at rounded and decision nodes, between the corners), and
  returns leaving one side spread along it; a return's first cell is crossed
  only by a line into its own node, the next only straight, never by another
  return from that node once drawn. A return label may not cover its own
  line or touch, or be nearer, a line of a return into another node (then it
  sits next to its own line, nearest its tip), nor end against another
  return's separate line into its node when there is room. A departure from
  a rounded or decision node beside a corner, next to another return's tip
  beside one, or without a cell makes the render `LayoutNotDrawn`;
- sequence notes and blocks drawn in statement order (parser order numbers
  on notes, openers, branches and ends), frames widened to their notes and
  inner note-widened frames, and columns shifted right when a left note or
  its frames would pass the left edge. [2](#source-2) [9](#source-9) [10](#source-10) [11](#source-11) [12](#source-12) [13](#source-13) [14](#source-14)

[FACT] The diamond outline uses one-eighth horizontal lines and verticals
(`▁ 🭻…🭶 ▔ ▕ ▏`); the sloped ones are in the Unicode "Symbols for Legacy
Computing" block. Terminals that draw that block themselves (Ghostty, Kitty,
WezTerm, foot) or fonts that include it (Cascadia Code, Iosevka) show the shape;
others, e.g. Terminal.app or iTerm2 with Menlo, substitute fallback or
replacement glyphs. The crate archive's original Cargo manifest is restored during
preparation so added integration tests are discoverable. Upstream and
transitive notices, plus the pinned Rust standard-library notices, are retained
beside the pins. [2](#source-2) [3](#source-3)

[FACT] The WASI command accepts a strict width from 1 through 4096 or
`natural` for an unbudgeted layout in the authored direction. It reads nonempty
UTF-8 source to the end of stdin under the guest memory budget and delegates to
`render_with_options`. In strict-width mode, an overflowing drawing shifts left by
only the missing columns if those columns are blank across its nonblank rows.
Its rows and their relative positions are preserved. Exit 2 rejects
input/arguments, 3 is a renderer error, 4 reports the width of the attempted
drawing after accounting for the shared margin on stderr, 5 reports an
output-write error, and 6 a layout not drawn. A successful drawing goes to
stdout. This command does not implement UI admission, process supervision or
render scheduling. Embedding the artifact alone does not enable Mermaid fences
in chat or follow. [4](#source-4) [5](#source-5) [9](#source-9)

[FACT] The builder verifies source and input hashes, applies patches without
fuzz, uses a locked release/LTO/abort build, and remaps source/cache paths.
Its isolated Cargo graph uses recipe/package/version/target/cfg-derived crate
metadata: source-path remapping alone does not normalize Cargo's crate identity.
`--check` rebuilds in a fresh temporary root and requires exact artifact,
manifest and pinned-output equality. It does not change committed files.
[3](#source-3) [6](#source-6) [7](#source-7)

[FACT] Tests validate committed inputs and instantiate the real module through
wazero with fresh instances for flowchart, sequence, strict-width and invalid
input controls. These finite artifact tests do not establish drawing fidelity
for all inputs, native macOS execution, a total RSS bound or a UI cancellation
guarantee. The cyclic runtime-flowchart regression checks border legs, the
return-edge corner and separated incoming ports against the real embedded
module. Text-cell checks do not establish pixel continuity in every native
terminal/font; that remains a visual check. [5](#source-5) [8](#source-8)

[FACT] The graphical module is a second checked-in WASI artifact, built
from pinned `mermaid-rs-renderer`, `resvg` and an embedded Noto Sans font.
Its offline builder compares a fresh Cargo build with the checked-in bytes.
It gives the crates the same machine-independent names as the text builder.
[6](#source-6) [15](#source-15)

## Sources

1. <a id="source-1"></a> [Embedding](../../internal/mermaid/artifact.go#L1).
2. <a id="source-2"></a> [Pins](../../third_party/mermaid-text/pins.json#L1) — with internal/mermaid/wasm/manifest.json and adjacent patches/licenses.
3. <a id="source-3"></a> [Builder](../../scripts/build-mermaid.py#L1) — `load_inputs`, `prepare`, `build_env`, `collect_licenses`, `main`.
4. <a id="source-4"></a> [WASI command](../../third_party/mermaid-text/worker/src/main.rs#L1).
5. <a id="source-5"></a> [Artifact tests](../../internal/mermaid/artifact_test.go#L1) — `TestArtifactManifestMatchesPinnedInputs`, `TestPinnedWASICommand`.
6. <a id="source-6"></a> [Crate identity](../../third_party/mermaid-text/rustc-repro.py#L1).
7. <a id="source-7"></a> [Maintenance regressions](../../scripts/test_mermaid_build.py#L1).

8. <a id="source-8"></a> [Routing regression](../../internal/mermaid/edge_routing_test.go#L1) — `TestRuntimeFlowEdgesJoin`, with testdata/fixtures/runtime-edges.mmd.
9. <a id="source-9"></a> [Strict-width fitting](../../third_party/mermaid-text/patches/10-fit-strict-width-with-blank-margin.patch#L26) — `fit_strict_width` and its unit regression.
10. <a id="source-10"></a> [Return corridors](../../third_party/mermaid-text/patches/11-separate-return-corridors.patch#L1) — `Grid::reserve`, `route_all`, `plan_parallel_merges`, `misreads_as_other_line`; tests/yolo_return_corridors.rs.
11. <a id="source-11"></a> [Return ports](../../third_party/mermaid-text/patches/12-separate-return-ports.patch#L1) — `compute_spread_attaches` (`inward`, `taken_by_incoming`); `lr_return_leaving_a_node_another_return_enters_has_its_own_port`.
12. <a id="source-12"></a> [Note order](../../third_party/mermaid-text/patches/13-notes-in-statement-order.patch#L1) — `NoteEvent::seq`, `Block::open_seq`/`close_seq`, `BlockBranch::seq`, `steps_at`, `note_overhang`, `frame_ranges`; tests/yolo_note_placement.rs.
13. <a id="source-13"></a> [Return exits](../../third_party/mermaid-text/patches/14-spread-return-exits-along-their-side.patch#L1) — `spread_sources` (`below_or_above`); `lr_two_returns_leave_a_node_a_third_enters_below_its_border`.
14. <a id="source-14"></a> [Return ends](../../third_party/mermaid-text/patches/15-own-cells-for-return-ends.patch#L1) — `Departure`, `departure_blocks`, `beside_corner`, `NOT_DRAWN`, `spread_sources` (`side_exit`), `Error::LayoutNotDrawn`; tests/yolo_return_ends.rs.
15. <a id="source-15"></a> [Offline graphics builder and pins](../../scripts/build-mermaid-graphics.sh#L1).
