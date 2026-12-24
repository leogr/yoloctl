# VT rendering and PTY child lifecycle

Verification: `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; keep-history reset on `003c44131ad5ea54194391b96821ddf3cbfd0aba` and accompanying changes; split-terminator fix `a062b10` and accompanying changes; slave retention on `0d2ab61` and accompanying changes; core memory allocator on `c6eca54e3cbaaba438bc3cd130a6d19e115ff5c5` and accompanying changes; re-read cited sources when changing behavior. Sources 6 and 28 verified on `ea2f6d0b`. Width-drift handling on `1f96bab0` and accompanying changes.

[FACT] Each terminal owns an isolated libghostty-vt WebAssembly instance under
wazero; its compiled core may come from an on-disk cache ([terminal core compile cache](terminal-core-cache.md)). The embedded artifact pins
libghostty-vt 1.1.0 at `58deb5fb92503433c9da25047f9e7932b0ef1a2c` and Zig 0.17.1.
The bridge, native patch and artifact have manifest hashes. The mouse patch
handles buttons 10/11 and already-routed pixel coordinates. The upstream
encoder handles UTF-8 mouse fields. The formatter emits literal blanks and
preserves the background of erased cells carrying one. The bridge owns
hyperlinks in display rows. Unstyled erased cells close an open VT style,
so their spaces keep the default pen. [19](#source-19) [20](#source-20)
Appended emoji skin-tone modifiers keep the base width so pane grapheme
placement agrees with the embedded grid. [26](#source-26) A patched
`resetKeepHistory` (bridge ABI 8, Go `ResetKeepHistory`, emulator
`ClearKeepHistory`) resets like a full reset but keeps primary rows and
scrollback and continues on a fresh line below them; it also ends any selection
gesture and makes new cells output again (OSC 133 state). [25](#source-25) Normal builds use Go alone.
The maintenance builder needs `patch`, verifies the source archive, rebuilds the private bridge and can require byte
identity. Module memory is capped at 256 MiB, with only reply/row/event imports
and no WASI, filesystem or network imports. Owners serialize calls and close
instances. [1](#source-1) [2](#source-2) [3](#source-3) On Unix the memory is
an address reservation outside the Go heap, committed as the core grows; a
failed reservation or commit falls back to wazero's heap growth. [27](#source-27)

[FACT] Native snapshots restore a separate instance after exact core/version,
size and decoder validation. Snapshot creation does not emit past effects.
Managed attachment restores this state over a private channel; compatibility
attachment retains byte replay.
[15](#source-15)

[FACT] The core owns parsing, screens, native scrollback, modes, color state,
cursor position and Kitty keyboard stacks. The bridge enables grapheme mode
2027 by default, including after RIS; a child can change it. History has a
64 MiB native budget and the adapter bounds visible history to its configured
line count. Rows are formatted as text/SGR/OSC 8 without forwarding terminal
modes, queries or clipboard effects. The TUI captures styled grid/history and
cursor state together; synchronized output, anchored history and focus are
covered by the display adapter. [2](#source-2) [4](#source-4) [6](#source-6) [13](#source-13) [28](#source-28)

[FACT] OSC 52 interception precedes core parsing. Measured host foreground and
background become virtual defaults; pending OSC 10/11 queries are answered once
colors arrive. Child color changes remain local; unmodified palette entries
inherit host SGR colors. Live bells cross the host boundary, while native snapshot restoration is quiet and compatibility replay neutralizes
retained bells. These are bounded adapter contracts, not proof of
complete host-terminal fidelity. [1](#source-1) [2](#source-2)
[4](#source-4) [5](#source-5) [14](#source-14)

[FACT] Bubble Tea uses the pinned local Ultraviolet copy with color, mouse,
text-input, split-terminator and width-drift fixes; a nonexpired read of 7-bit input
ending at an ST's ESC waits instead of turning the next `\` into a key. The
maintenance checker reproduces the patched sources. Measured geometry and
pixel routing have separate bounded contracts. [14](#source-14) [17](#source-17) [18](#source-18) [21](#source-21)
[22](#source-22)

[FACT] The host writer repaints dirty rows that contain width-sensitive cells,
including multi-scalar graphemes, combining and format marks, and Prepend
characters. A fixed-size per-renderer cache reuses rune classifications.
For the tested width modes, an absolute cursor position can
recover the intended columns once the row presents enough cleared blanks
to absorb the possible extra advance. A row that matches the model is skipped
unless the row above may have run into it. Autowrap is off only while a row that
itself holds wide cells is written, since a mark in the last column can get lost
then. The corner write retains the accent of a lower-right grapheme. A tight gap
can leave a suffix displaced, and unknown cursor motion prevents a mid-row correction.
[29](#source-29) [30](#source-30)

[FACT] Typed input and replies share an asynchronous PTY queue, bounded to
4 MiB and 4096 packets including in-flight input. A rejected packet is never
partially enqueued. Partial transport failure stops delivery without retry;
rejection and errors reach the UI. Closing interrupts blocked PTY I/O even when
a descendant retains the slave. Prepared input (such as an image transfer)
reserves one queue position and a 32 KiB result budget. Preparation errors
are visible and skip that packet; later input retains its order.
[7](#source-7) [8](#source-8)

[FACT] Local PTY children receive `TERM=xterm-256color` and `YOLOCTL_TUI=1`. Managed session data uses a separate trusted channel. The parent
keeps its PTY slave until the direct child is reaped, so a child exiting before
the first read keeps its output. One 200 ms post-reap budget covers the slave
drain and final reads; pumps then close the pollable master,
join input/output workers and drain the managed channel with a bounded wait.
Completed managed views recover their local dimensions before appending the
exit banner; resizing an exited tab remains local. A console cannot replace
its command before the old reader and filters finish. Closing releases its
core; session close kills the local client, whose managed attach detaches from
the persistent holder. In-place reset preserves the visible screen;
host-boundary reset also leaves the alternate screen, focus reports and
application cursor keys. A `--passthrough` attachment in the person's shell
gets it from its worker, because the request says `HostTerminal`. [9](#source-9)
[10](#source-10) [11](#source-11) [23](#source-23) [24](#source-24)

[FACT] Lifecycle tests use real child processes and PTYs to combine sustained
output, concurrent resize/rendering, bounded ordered history and final exit status.
A retained descendant attempts late output after console replacement; repeated
commands must not inherit its text or unfinished clipboard control. These tests
check local process/transport boundaries, not live Lima or graphical-host parity.
[16](#source-16)

[FACT] Ordinary tests include 35 hand-authored core scenarios, each written
whole and in 1/2/3/7-byte chunks: controls, scrolling, editing, wrapping, screens,
reset, replies, Unicode geometry, simple reflow and keyboard negotiation.
`CSI ?0u` reports supported Kitty flags; it does not decline the protocol.
The historical sequence plus resize is tested, but is not a reconstruction of
the lost session. No case is skipped or blessed as current-output goldens.
This corpus checks selected text/cursor/reply contracts, not graphical rendering
or native application parity. [12](#source-12)

## Sources

1. <a id="source-1"></a> [terminal.go](../../internal/terminal/terminal.go#L1-L369) — imports, memory, ownership, rows, events, cleanup.
2. <a id="source-2"></a> [bridge.zig](../../internal/terminal/wasm/bridge.zig#L43) — private ABI, defaults, native rows, keyboard encoder.
3. <a id="source-3"></a> [build-terminal.py](../../scripts/build-terminal.py#L1-L80) — pins, hashes, regeneration, reproduction.
4. <a id="source-4"></a> [emulator.go](../../internal/tui/term/emulator.go#L1-L319) — synchronization, interception, reset, close.
5. <a id="source-5"></a> [handler.go](../../internal/tui/term/handler.go#L10) — `SetColors`; shared query handling in `internal/terminal/colors.go`.
6. <a id="source-6"></a> [Display frames](../../internal/tui/tui.go#L2147-L2253) — `View` captures the console and visible pane frames and selects the focused frame.
7. <a id="source-7"></a> [input.go](../../internal/tui/term/input.go#L11) — queue bounds, prepared input, failures, close.
8. <a id="source-8"></a> [pty_test.go](../../internal/tui/term/pty_test.go#L1-L52) — PTY close with blocked I/O, retained slave.
9. <a id="source-9"></a> [session.go](../../internal/tui/term/session.go#L133) — `Start`, pumps, reset/banner, `Wait`, `Close`.
10. <a id="source-10"></a> [console.go](../../internal/tui/term/console.go#L15-L274) — direct-child completion, ordered reuse, `Kill`, `Close`.
11. <a id="source-11"></a> [reset.go](../../internal/termio/reset.go#L1-L49) — `SessionEndResetInPlace`, `SessionEndResetHost`.
12. <a id="source-12"></a> [fidelity_test.go](../../internal/tui/term/fidelity_test.go#L1-L128) — strict harness, JSON/source map, fragmented writes.
13. <a id="source-13"></a> [Display snapshots, history and focus](terminal-display.md) — frames, synchronized output, acceptance.
14. <a id="source-14"></a> [Host colors and live terminal bells](terminal-colors-bells.md) — palette overrides, deferred queries, event filtering.
15. <a id="source-15"></a> [Native terminal snapshots](terminal-snapshots.md) — encoding, restoration, limits.
16. <a id="source-16"></a> [lifecycle_test.go](../../internal/tui/term/lifecycle_test.go#L92) — descendant console reuse, sustained-output contracts.
17. <a id="source-17"></a> [Measured geometry and pixel input](terminal-geometry.md) — queries, geometry transport, input decoding.
18. <a id="source-18"></a> [Compatibility evidence](terminal-compatibility.md) — text, focus/cursor, host-input/PTY acceptance.
19. <a id="source-19"></a> [native.patch](../../internal/terminal/wasm/native.patch#L239-L317) — literal VT cells, hyperlink ownership and style closure before erased cells.
20. <a id="source-20"></a> [terminal_test.go](../../internal/terminal/terminal_test.go#L96-L114) — `TestErasedCellsDoNotInheritStyle`.
21. <a id="source-21"></a> [terminal_reader.go](../../third_party/ultraviolet/terminal_reader.go#L293-L300) — split string-terminator wait.
22. <a id="source-22"></a> [stray_backslash_test.go](../../internal/tui/stray_backslash_test.go#L159) — `TestSTReplySplitAtEveryPoint`, OSC/DCS/APC splits.
23. <a id="source-23"></a> [pty.go](../../internal/tui/term/pty.go#L28-L90) — retained slave, bounded release.
24. <a id="source-24"></a> [pty_output_test.go](../../internal/tui/term/pty_output_test.go#L23-L103) — late-read regression.
25. <a id="source-25"></a> [native.patch](../../internal/terminal/wasm/native.patch#L65-L342) — `resetKeepHistory`, `resetTransient`; bridge `yolo_vt_reset_keep_history`; reset_keep_history_test.go and term handler_test.go `TestClearKeepHistoryKeepsRowsResetsState`.
26. <a id="source-26"></a> [native.patch](../../internal/terminal/wasm/native.patch#L388-L420) — the embedded Unicode width table uses uucode’s width flag for appended skin-tone modifiers.
27. <a id="source-27"></a> [core_memory_unix.go](../../internal/terminal/core_memory_unix.go#L1) — wazero experimental allocator, reservation, commit, heap fallback; maintenance in third_party/README.md.
28. <a id="source-28"></a> [Frame cursors](../../internal/tui/tui.go#L2332-L2380) — `hostCursor` uses the focused tab frame and `runningCursor` uses the console frame.
29. <a id="source-29"></a> [terminal_renderer.go](../../third_party/ultraviolet/terminal_renderer.go#L904-L1163) — row classification, guarded repaint, safe gap and corner handling.
30. <a id="source-30"></a> [styled_grapheme_test.go](../../internal/chatui/styled_grapheme_test.go#L92) — short and sufficient padding, corner writes and captured chat rows in the pinned Ghostty grid.
