# Pinned host renderer

`ultraviolet/` contains the production Go sources, module files and license from
[Ultraviolet 878653296cfd](https://github.com/charmbracelet/ultraviolet/tree/878653296cfd),
with only [ultraviolet.patch](ultraviolet.patch) applied. The module version and
checksum are pinned by [vendor-ultraviolet.py](../scripts/vendor-ultraviolet.py).
The root [go.mod](../go.mod) uses this copy for both yoloctl and Bubble Tea.
Normal builds remain Go-only.

The patch makes color equality preserve palette identity. Upstream compares
RGB values using its built-in palette, incorrectly merging different indices
or an index and a true color. A host theme can make those colors different.
Basic and indexed spellings of the same palette entry remain equivalent.
The fix covers foreground, background and underline colors, including updates
to existing cells. The regression runs the actual renderer:
[palette_identity_test.go](../internal/tui/palette_identity_test.go).

The input patch parses SGR mouse coordinates as signed decimal fields. The
generic CSI parser stops at a minus sign, causing the rest of a valid pixel
report to become keystrokes. The replacement preserves the decoder's existing
one-based-to-zero-based convention; callers must account for pixel protocols'
different origin. It retains button/modifier classification and bounds numeric
fields. [host_mouse_decoder_test.go](../internal/tui/host_mouse_decoder_test.go)
uses zero/negative reports from a native Ghostty capture and the real fragmented
Bubble Tea input path. It does not enable pixel reporting by itself.

The Kitty decoder also distinguishes key 0 with associated text from legacy
NUL/Ctrl+Space. Text-only events use `KeyExtended`; explicit modifier fields
are retained. Without associated text, the existing control-key decoding stays
unchanged. The real reader/model/PTY and palette regressions are in
[host_compatibility_test.go](../internal/tui/host_compatibility_test.go). The
[protocol](https://sw.kovidgoyal.net/kitty/keyboard-protocol/#text-as-code-points)
defines key 0 for text with no known key; the patch prevents IME text becoming
a shortcut. The yoloctl encoder emits that text according to child negotiation.

The reader patch waits when a read ends between the ESC and `\` of a 7-bit
string terminator. Upstream's OSC and APC/PM/SOS parsers cancel such a reply
and its DCS parser accepts it early, so the next read's `\` became a key (the
TUI's OSC 4 probe, re-sent on every focus-in, made this frequent). The rule
applies only before expiry, to ESC-introduced OSC, DCS, APC, PM and SOS events
longer than two bytes whose last consumed byte is the buffer's final ESC. Lone
Esc and Alt keys, the escape timeout, cancellation and bracketed paste keep
their outcomes. [stray_backslash_test.go](../internal/tui/stray_backslash_test.go)
splits OSC, DCS and APC replies at every byte through the real reader; PM and
SOS share the same guard.

The writer repaints dirty rows with width-sensitive graphemes. It can
restore columns at the end of cleared padding that can absorb the possible
extra advance. The existing lower-right grapheme write remains available.
[styled_grapheme_test.go](../internal/chatui/styled_grapheme_test.go) checks the
output in the pinned Ghostty grid in both negotiated width modes.

The outer Follow display can mark the continuation of an already composed
two-column VS16 cluster whose wcwidth is one. The styled decoder reserves the
column in the fallback buffer. The guarded writer can restore the cursor after
the glyph, and the marker stays in the display copy.
[follow_vs16_test.go](../internal/tui/follow_vs16_test.go) checks the real View
in both modes of the embedded VT.

Reproduce with `python3 scripts/vendor-ultraviolet.py --check`; omit `--check`
to regenerate. Maintenance regeneration requires Go and `patch`, and may fetch
the checksum-verified upstream module. Upstream tests are not vendored; yoloctl's
dependency and rendering regressions run in its normal test suite.

When upstream fixes these boundaries, evaluate a pinned upgrade using those
regressions and the terminal corpus, then remove this replacement and patch.
Do not edit other upstream files in this copy.

## Pinned Markdown parser

`goldmark/` contains the production Go sources, module files and license from
[Goldmark v2.1.17](https://github.com/yuin/goldmark/tree/v2.1.17), with only
[goldmark.patch](goldmark.patch) applied. The module version and checksum are
pinned by [vendor-goldmark.py](../scripts/vendor-goldmark.py). The root
[go.mod](../go.mod) pins this copy for the shared rendered Markdown grammar.

The patch makes `text.reader.LineOffset` count a line's columns once. Upstream
forgets the counted column whenever the reader advances over a TAB and then
counts again from the line head, so a line of N nested containers separated by
TABs (`-\t-\t…x`, `1.\t1.\t…x`) costs O(N²): chat's 1 MiB message limit filled
that way took minutes to parse. The reader now remembers the last column it
counted on the head line and counts on from there; the memory is dropped where
the head changes (`AdvanceLine`). The sum is over the same bytes as before, so
every offset is unchanged. The regression is `TestNestedTabMarkersParseInLinearTime`
in [tab_markers_test.go](../internal/markdownview/tab_markers_test.go). It times
Goldmark's default parser, because yoloctl's own reader stops opening lists after
ten and would pass without the patch.
Nested quotes separated by TABs (`>\t>\t…`) have a second quadratic cost in
upstream's `PeekLine`, which copies the rest of a padded line per level; this
patch does not change it.

`python3 scripts/vendor-goldmark.py --check --test`, run by `make check`,
compares every vendored file with the pinned upstream module plus the patch
and runs upstream's test suite, CommonMark's examples included, on the patched
module. Omit both flags to regenerate. Both need Go and `patch`, and may fetch
the checksum-verified upstream module. Upstream tests are not vendored.

When upstream fixes `LineOffset`, evaluate a pinned upgrade with the
conformance record and the regression above, then remove this replacement and
patch. Do not edit other upstream files in this copy.

## Pinned terminal core

The embedded Ghostty WASM uses the archive, Zig version and bridge recorded by
[`build-terminal.py`](../scripts/build-terminal.py). Its
[`native.patch`](../internal/terminal/wasm/native.patch) adds the standard mouse
button 10/11 codes (130/131) missing from the pinned native encoder and adjusts
the upstream unknown-button test. Upstream libghostty-vt 1.0.2 encodes the
mode 1005 fields as UTF-8. An explicit
already-routed option skips physical-window admission for pixel reports whose
host padding is unknown, preserving valid signed coordinates. Tracking,
modifiers, format encoding and release rules remain native. The adapter tests independent wire bytes
in [`mouse_test.go`](../internal/terminal/mouse_test.go), including legacy
releases and X10 exclusion; TUI tests use a real PTY to check gesture ownership.

The bridge selects literal blanks and owns OSC 8 serialization for display
rows. The formatter also closes an open VT style before it counts an
unstyled empty cell as blank. Upstream wrote those spaces under the previous
cell's style, so an underline or background ran into cells that a renderer had
erased with ECH. [`terminal_test.go`](../internal/terminal/terminal_test.go)
checks both cases. Appending a skin-tone modifier retains the base's width
in the embedded grapheme grid, matching the pinned host grapheme renderer for
these clusters. Standalone modifiers use their codepoint width. The
[host fixture](../internal/tui/host_compatibility_test.go) checks the rendered
cells and cursor with narrow and wide bases and an ordinary combining cluster.

The patch adds `resetKeepHistory`, a reset that keeps the primary
screen's rows: `Terminal.resetKeepHistory` repeats `fullReset` except
`Screen.reset`'s page reset (it resets the same cursor pen, hyperlink, semantic
content, charset, keyboard, protection, semantic-prompt, selection and Kitty
graphics state, removes the
alternate screen, and moves the cursor to a fresh line below the last text),
`Handler.resetTransient` drops in-progress APC/DCS/Kitty clipboard state and
grants, and the C wrapper's `resetKeepHistory` returns the stream to a new
parser, UTF-8 decoder and continuation. The Go caller also ends the separate
selection gesture first. The upstream DECSTR implementation leaves existing rows and the cursor in
place. The adapter's reset moves the cursor below retained text. [`reset_keep_history_test.go`](../internal/terminal/reset_keep_history_test.go)
compares the next command against a fresh terminal after unfinished controls.
The freestanding build excludes Kitty graphics. The snapshot regression
feeds an image upload and checks the snapshot bytes.

Regeneration requires the pinned Zig toolchain and `patch`; normal builds need
neither. The builder hashes the source archive, copied patch, bridge and
artifact, then `--check` requires byte-identical reproduction. Review this
patch when upgrading Ghostty and remove each part once upstream covers its
boundary. Keep the manifest check and focused mouse and row regressions passing.

### Core memory allocator

[`core_memory_unix.go`](../internal/terminal/core_memory_unix.go) gives each
core instance its linear memory through wazero's experimental allocator API:
`experimental.WithMemoryAllocator`, `experimental.MemoryAllocator` and
`experimental.LinearMemory`, at the pinned wazero v1.12.0. It reserves the
instance's maximum (256 MiB) as `PROT_NONE`, `MAP_NORESERVE` address space,
commits pages with `mprotect` as the core grows, returns slices whose capacity
ends at the committed length, and unmaps the reservation in `Free`. When the
reservation fails, or a later commit fails, that instance continues with
wazero's own heap growth, copying what it holds. Other systems keep wazero's
own growth ([`core_memory_other.go`](../internal/terminal/core_memory_other.go)).
Because `Free` unmaps the memory, and a Go cleanup closes the module once a
`Terminal` is unreachable, code outside the core's own callbacks reaches the
memory only through the `Terminal` helpers in `terminal.go` (`appendCore`,
`stringCore`, `uint32Core`, `writeCore`). They finish each copy before they let
the `Terminal` go, so no slice of mapped memory outlives its owner.

The experimental package has no compatibility promise. When upgrading wazero,
a changed signature fails the build: adapt the allocator, or delete both files
and the `withCoreMemory` call in `newInstance`, which restores wazero's own
growth and changes nothing else. Also check that wazero still calls
`Reallocate` for every growth, treats a nil result as a refused growth,
assigns the returned slice before the guest runs again, and calls `Free` once
when the module closes.
[`core_memory_unix_test.go`](../internal/terminal/core_memory_unix_test.go)
compares every path with wazero's own growth, including a restore.

## Pinned SFTP server

`sftp-v2/` contains production Go sources, module files and LICENSE from
[pkg/sftp v2.0.0-alpha2](https://github.com/pkg/sftp/tree/af6546591fe76b27784e97e5aa6bc11538b719b5),
with two patches. The root module replaces only `github.com/pkg/sftp/v2`;
Firecracker's host share uses its typed handle API. The stable v1 module is an
independent test client. Normal builds need only Go.

- [Count bounds](sftp-v2-count-bounds.patch) takes the decoder changes from
  [upstream PR 649 at a422f1388530](https://github.com/pkg/sftp/pull/649/commits/a422f1388530aaa616ebe3de224d9f6bb6a313cb).
  Counted attributes/names are bounded by available packet bytes before allocation.
- [Server cleanup](sftp-v2-cleanup.patch) registers cleanup before negotiation and
  closes the connection and all remaining file/directory handles on `Serve`
  exit, before releasing its wait group. It does not redesign `GracefulStop`.

Reproduce with `python3 scripts/vendor-sftp.py --check`; omit `--check` to
regenerate. Regeneration uses Go and `patch`, checks the upstream module checksum,
and may download it. Do not directly edit vendored files: keep source, patches
and reproduction synchronized. The license remains alongside the source.

This dependency is an alpha release. Upgrades must retain the independent wire,
v1-client and handle/cleanup/permission/fsync regressions in `internal/vmshare`
(including `go test -race ./internal/vmshare`) and the actual mounted-filesystem
lifecycle smoke. Upstream tests are not vendored. Remove patches only when a
verified pinned upstream version covers their cases. See the
[share contract](../docs/digests/vm-shares.md) for durability and filesystem limits.

## Pinned audit extraction plugin

The yoloctl-owned C++ plugin uses the pinned Falco C ABI and static C++ runtime
notices in [audit-plugin](audit-plugin/README.md). Ordinary Go builds embed the
qualified Linux artifacts; maintenance regenerates with Zig 0.15.2 and checks
both targets twice. See the [metadata digest](../docs/digests/audit-metadata.md)
for the snapshot and qualification limits.

## Pinned Mermaid text renderer

`mermaid-text/` records the registry archive checksum, upstream revision, ordered
patches, Rust 1.95.0 toolchain, WASI target, Cargo lock, wrapper/builder hashes and
notices for the embedded `internal/mermaid/wasm/mermaid.wasm`. Normal builds need
only Go. This artifact does not itself enable fenced diagrams in chat or follow.

Maintenance requires Rust 1.95.0, its `wasm32-wasip1` target, Python and `patch`:

```sh
python3 scripts/build-mermaid.py --check
```

The source archive is fetched from the pinned registry URL and checked before
extraction; `--source-archive PATH` reuses an already downloaded copy with the
same check. Regeneration without `--check` writes the artifact/manifest and
updates the output hash in `pins.json`. `--collect-licenses` additionally
refreshes the selected transitive notices before building; retain the Rust
standard-library notices when changing its pin. Intentionally update source,
patch, wrapper and builder input hashes when maintaining the recipe, then
regenerate, review the changes, and require byte-identical `--check`.

Cargo's local crate identities can affect stripped LTO output even after source
paths are remapped. The maintenance-only `rustc-repro.py` supplies stable crate
metadata from this locked recipe and each package/version/target/cfg. Do not use
it as a general Cargo wrapper. Its hash is part of the pinned inputs; any change
requires regeneration and the independent-root reproducibility check.

The patches, in order:
- 01: sequence width fitting (names and note words kept whole when they fit);
- 02–03: non-rectangle back-edge port spreading, with its regression and lint fix;
- 04: unshaded sequence block interiors;
- 05: solid sequence lifelines joined to messages;
- 06: subgraph borders crossed, never followed;
- 07: a simple top-down fan-out drawn as one trunk;
- 08: decisions drawn as a shallow diamond (one-eighth lines, `▕ ▏` ends);
- 09: rectangular flowchart borders joined to routed paths, shafted arrowheads,
  and spaced vertical fan-in ports, with the embedded-artifact routing regression;
- 10: overflowing drawings shift by the missing columns when the shared
  blank left margin covers them;
- 11: return arrows into different nodes keep their own lines: each return
  tip is reserved for its node, corridors merge only into one node, and an
  LR/RL return label stays beside its own line, clear of other returns;
- 12: a return leaving a rectangle that another return enters starts on its
  own border cell, never just outside the incoming tip;
- 13: sequence notes and blocks drawn in statement order, frames widened to
  their notes, and left notes never cut at the left edge;
- 14: in LR/RL, several returns leaving one box spread across its bottom
  border, never into the box or onto a tip entering it;
- 15: every return end gets a cell of its own: departures move off incoming
  tips at rounded and decision nodes too, TD/BT returns spread over a side's
  rows, other lines keep off a return's start, same-node merges keep their
  ends, and return labels stay beside their own line. Where a return leaving
  a rounded or decision node has no such cell (beside a corner, or next to
  another return's tip beside one), the worker exits 6 and the view shows the source.

Drop each when upstream covers it, keeping its fixtures and goldens. Detailed artifact boundaries and source links:
[Mermaid artifact](../docs/digests/mermaid-renderer.md).

### Mermaid graphics

The graphical worker embeds the checked-in
[`mermaid-graphics.wasm`](../internal/mermaid/wasm/mermaid-graphics.wasm).
Its [Cargo lockfile](mermaid-graphics/Cargo.lock) pins the registry crates.
[Toolchain components](mermaid-graphics/rust-components.tsv) identify Rust
1.95.0 and `wasm32-wasip1`. The [artifact manifest](../internal/mermaid/wasm/graphics-manifest.json)
records the builder, lock, wrapper and font hashes. The font comes from
Noto Sans Regular revision `ffebf8c1ee449e544955a7e813c54f9b73848eac`.
The release notice includes the retained crate notices and the font's OFL.

With Rust and Cargo 1.95.0, `wasm32-wasip1` and the locked crates cached,
run `bash scripts/build-mermaid-graphics.sh /absolute/new-target-directory`
to compare a fresh offline build against the checked-in bytes. For an
intentional update, pass `--write` and update the artifact manifest and
notices with the changed inputs.
