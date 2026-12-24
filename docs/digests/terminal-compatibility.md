# Terminal compatibility evidence and limits

Verification: `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; soft reset on `eace98ecbb1991693f7b8629d8bc6d95452b3cad`; VS16 display and fixtures on `dbe3cb27ecc8ff07220e1380205b743f57061416` and accompanying changes; the Make anchor re-checked at `9817080f121bde8e0154e9e8ca6f0e1c5a0f2de8` and accompanying changes.

[FACT] `make test-terminal-fidelity` runs both the strict VT corpus and the
host-compatibility tests; ordinary `make check` also includes them. The core
corpus has 36 independent expected results, each tested with five write chunk
schedules. Host cases use literal input/output bytes and both whole-stream and
bytewise reads. Passing this gate measures those cases, not a percentage of all
terminal behavior. [1](#source-1) [2](#source-2) [3](#source-3)

## Input boundary

[FACT] The host-input fixture runs Bubble Tea's actual reader/model, yoloctl's
encoder and ordered input queue, and a raw local PTY peer. The peer selects
its own modes and records input until an ordered sentinel. This detects lost,
changed and extra bytes without accepting only a prefix. The scripted host uses
`TERM=xterm-256color` and leaves geometry/mouse queries unanswered; unknown
capabilities stay unknown. It is not an actual xterm process. [3](#source-3)

[FACT] Cases cover legacy control/navigation/application-cursor keys, a legacy
host feeding a Kitty-enabled child, bracketed/unbracketed Unicode paste, CJK,
combining accents and emoji text, composed-key associated text, and text-only
IME events. Palette input receives committed text too. These tests cover text
already delivered by the host, not its composition interface. [3](#source-3)

[FACT] Kitty key 0 with associated text denotes text without a known key. The
pinned decoder represents it as `KeyExtended`, avoiding its legacy NUL mapping.
The child encoder emits key 0 plus text when both report-all and associated-text
flags are set; otherwise a text-only event retains its UTF-8 payload. It has no
release owner, and a release cannot insert the text again. Key 0 without text
and explicit Ctrl+Space keep their control meaning. [4](#source-4)
[5](#source-5) [6](#source-6)

## Focus and display boundary

[FACT] The focus fixture drives the real host reader with blur/refocus and
palette/tab changes while three PTYs record their input. Two request mode 1004;
one does not. Assertions require each requested transition exactly once at its
owner and no unsolicited reports at the third peer. [7](#source-7)

[FACT] Cursor/cell tests compose the host-facing view in tab and standalone
layouts. They check all DECSCUSR values 0–6, hide/show, suppression after exit,
and fixed cell positions for ASCII, CJK, combining accents and a single-codepoint
emoji under both host width methods. The grapheme-width view also checks the
cells and cursor after skin-tone modifiers on narrow and wide emoji, next to an
ordinary combining cluster. That case exercises both undivided and split views.
Concurrent frame tests separately check
that cursor and grid are coherent. These fixtures do not measure glyph rasterization,
cursor blink timing, ZWJ font policies or desktop IME candidate placement.
[8](#source-8) [9](#source-9)

[FACT] On a host in fallback width mode, the TUI preserves an intact VS16
cluster that occupies two columns in the composed frame and one in wcwidth.
In a split the scope is every content row intersecting a visible Follow pane,
including cells from neighboring panes. An undivided Follow tab marks its
clipped display rows. The hint follows the intact cell through popup splicing.
It is consumed in the display decoder. The writer reserves the continuation
and can restore the next column when the prefix permits repositioning without
overwriting ink. [14](#source-14) [15](#source-15) [16](#source-16) [17](#source-17)

[FACT] The VS16 host fixtures draw real TUI frames through the fallback writer
and check physical columns in the embedded Ghostty VT at `573c4a21`, with mode
2027 both enabled and disabled. They include a right-hand Follow pane, its
divider and hit coordinates before and after a redraw and split move, and
guards for styled spaces and Prepend ink. Native kitty and Ghostty checks
are separate. The inner core corpus also checks that `A▶️ B│` leaves the cursor
at zero-based column six. [18](#source-18) [19](#source-19)

[FACT] The embedded core acts on the soft terminal reset (DECSTR, `CSI ! p`).
DECSTR restores selected modes and the margins, pen and cursor style to their
defaults. It clears the saved cursor and palette overrides and preserves the
screen contents and current cursor position. A passthrough view forwards the
control to the host terminal, as it does a full reset; the literal-stream test
includes it. [11](#source-11) [12](#source-12) [13](#source-13)

[FACT] The isolated live attach smoke covers transport across TUI, standalone
managed and compatibility views, including input, resize, slow readers and
exit. Its guest audit is not a graphical-terminal oracle. [10](#source-10)

## Sources

1. <a id="source-1"></a> [Makefile](../../Makefile#L174-L177) — `test-terminal-fidelity`.
2. <a id="source-2"></a> [fidelity_test.go](../../internal/tui/term/fidelity_test.go#L47-L128) — `TestTerminalFidelity`, independent expectations and chunk schedules.
3. <a id="source-3"></a> [host_compatibility_test.go](../../internal/tui/host_compatibility_test.go#L19-L152) — raw peer, input harness, literal wire and palette cases.
4. <a id="source-4"></a> [Kitty text events](https://sw.kovidgoyal.net/kitty/keyboard-protocol/#text-as-code-points) — text-only key 0 and associated codepoints; accessed 2026-10-06.
5. <a id="source-5"></a> [decoder.go](../../third_party/ultraviolet/decoder.go#L1395-L1543) — `parseKittyKeyboard`, text-only and control-key distinction.
6. <a id="source-6"></a> [terminal_keys.go](../../internal/tui/terminal_keys.go#L47-L260) — `sendKey`, `childKey`, `kittyKey`.
7. <a id="source-7"></a> [host_compatibility_test.go](../../internal/tui/host_compatibility_test.go#L154-L174) — `TestHostCompatibilityFocusOwnership`.
8. <a id="source-8"></a> [host_compatibility_test.go](../../internal/tui/host_compatibility_test.go#L179-L252) — `TestHostCompatibilityUnicodeCellsAndCursor`.
9. <a id="source-9"></a> [frames_test.go](../../internal/tui/frames_test.go#L25-L53) — `TestViewCapturesCursorWithGrid`, concurrent coherent-frame assertions.
10. <a id="source-10"></a> [attach-mixed.py](../../scripts/smoke/attach-mixed.py#L1) — PTY frontends, guest input/resize audit and completion checks.
11. <a id="source-11"></a> [Ghostty Terminal.zig at the pinned revision](https://github.com/ghostty-org/ghostty/blob/573c4a21e02311ae87844af26b6a7a179f82858e/src/terminal/Terminal.zig#L5973-L6024) — `softReset`; the stream handler calls it for `.soft_reset` (`src/terminal/stream_terminal.zig` L754). The native patch does not touch it.
12. <a id="source-12"></a> [bridge.zig](../../internal/terminal/wasm/bridge.zig#L238-L256) — `PassthroughHandler.vt` publishes `.full_reset` and `.soft_reset`.
13. <a id="source-13"></a> [passthrough_test.go](../../internal/terminal/passthrough_test.go#L50-L71) — `TestPassthroughPreservesOrdinaryDisplayAndInputModes`, a stream ending in `CSI ! p` passes unchanged.
14. <a id="source-14"></a> [Pane composition](../../internal/tui/panes/compose.go#L61) — `ComposeWithFollowRows` and `renderRow`.
15. <a id="source-15"></a> [Host View](../../internal/tui/tui.go#L2118) — split and undivided display copies.
16. <a id="source-16"></a> [Display decoder](../../third_party/ultraviolet/styled.go#L51) — `DisplayLines` and `printString`; `spliceRow` in internal/tui/pane_menu.go retains surviving cells.
17. <a id="source-17"></a> [Fallback writer](../../third_party/ultraviolet/terminal_renderer.go#L1096) — `repaintUncertainCells`.
18. <a id="source-18"></a> [Follow host fixtures](../../internal/tui/follow_vs16_test.go#L111) — physical columns, hit coordinates, popup and writer guards.
19. <a id="source-19"></a> [Core fixture](../../internal/tui/term/testdata/fidelity.json#L518) — `vs16-emoji-before-divider`.
