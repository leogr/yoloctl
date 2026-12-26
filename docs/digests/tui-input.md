# TUI routing, keyboard, mouse, and paste

Verification: `d0825d0c4b8e4656e1c523f6ecbe94c57aaca552` and accompanying changes (holder-closed feedback); notice placement re-verified at `16684468` plus accompanying changes; other facts at `1d265df3`; palette tab shortcuts and idle-palette Ctrl+D re-verified at `bed24c41066911ae40a5f9c835122716c00f9263` and accompanying changes; modified arrow routing re-verified at `f75fb9b22c2a9db0644f328c05d55e426bbe7d18` and accompanying changes; tab legend re-verified at `76bcf960c0d8d07faae06258f1fb1088bef24bdd` and accompanying changes; window title re-verified at `7902b51f` and accompanying changes; Tab completion off the event loop (source 39) verified on `f57e5f5b` and accompanying changes.

[FACT] `opensLiveSurface` routes box attach, exec/edit, space shells, catalog
editors and following logs to tabs; lifecycle commands use attachment flags.
There is no universal help override. Dispatch executes the current binary.
[1](#source-1)

[FACT] Palette editing converts whitespace to spaces and drops other terminal
controls, preserving its single-row layout and child cursor alignment. It
submits `strings.Fields` argv without shell interpretation. Completion runs the
same binary's Cobra `__complete`, parses descriptions/directives and uses a
two-second deadline, always off the event loop: Tab with no matching shown
suggestion completes when its answer arrives for the same line, unless the
menu was steered since. A new word shows no list until its own arrives. The
menu and Tab leave out a value with white space, which the line would split.
[2](#source-2) [3](#source-3) [20](#source-20) [39](#source-39)

[FACT] The palette ends with the bold, right-aligned `(space)` label. Command
echoes omit the working directory. Busy commands replace the left `yoloctl`
brand with a fixed-width ASCII wave; right-hand status and input do not move.
Width budgeting reserves a gap and trailing paint column to prevent wrapping.
The palette cursor uses the cell width of the displayed text before its edit
point, including any left overflow marker.
[21](#source-21) [22](#source-22) [40](#source-40)

[FACT] The window title uses `yoloctl⇢SPACE · TAB`. The space `default` or
an absent space uses `yoloctl · TAB`. The main TUI uses its selected space and
updates the title on an accepted space switch. With no tab or an empty or
app-name-only title, it shows `yoloctl⇢SPACE` or the compact `yoloctl`.
Standalone managed attachment uses its resolved request space. Standalone
chat and space view also pass their resolved space to the same formatter.
Leading generated wrappers from nested views collapse to a single outer
wrapper. The tab strip removes one wrapper from its display label before
icon spacing and truncation. Stored titles, interior text and lookalikes
keep their original text. [23](#source-23) [24](#source-24) [25](#source-25)
[26](#source-26) [33](#source-33) [34](#source-34) [35](#source-35)
[36](#source-36) [37](#source-37) [38](#source-38)

[FACT] Palette Tab accepts suggestions with Caps/Num Lock state. Tests cover
raw input through Bubble Tea, including releases. [7](#source-7)
[9](#source-9)

[FACT] A live tab reserves the configured palette chord and explicit copy of an
existing local selection. Enabled managed PNG paste can consume Ctrl+V and
insert a guest path through the ordered queue. Other keys reach its terminal encoder; the palette
owns tab selection/closing and history. Its Ctrl+Left/Right and Alt+Left/Right tab
shortcuts also close a focused notice. Live agent and standalone input retain
those keys. Literal xterm, SS3 and Kitty sequences exercise the host input
loop. [29](#source-29) [30](#source-30)
The dashboard palette advertises `⌃⌥←/→` on macOS and `^←/→` elsewhere.
The label applies to the idle and running legends. All three modifier
combinations (Ctrl, Alt and Ctrl+Alt) still switch tabs. [21](#source-21)
[30](#source-30)
In the idle palette Ctrl+D quits the TUI even with an unsubmitted draft;
it does not execute that draft. [28](#source-28)
Ctrl+R toggles the console history view; a running overlay command and a focused tab receive
Ctrl+R themselves. A running
overlay sends Ctrl+C to its command; a second within two seconds kills the local
command group. Leaving the overlay does not stop that command. [4](#source-4)
[15](#source-15)
[19](#source-19)

[FACT] A managed build mismatch leaves the [resolved remedy](session-remedies.md) in the attach pane. Other private attachment failures appear as wrapped palette results. A busy
palette command delays their display. Background failures mark their tabs
without stealing focus. For `session.ErrSessionClosed`, the ended tab or pane
shows “session ended without an exit status (the box stopped or restarted)” in
its failure banner, with the usual close and re-attach actions where available.
The failure banner replaces the notice and its `!` marker for this case. The
terminal pump reads the retained stream error after joining the stream, so consuming
the UI diagnostic earlier cannot erase the banner reason. Standalone attachment
keeps the numeric banner, notice and returned diagnostic.
[17](#source-17) [31](#source-31) [32](#source-32)

[FACT] Host Bubble Tea keyboard enhancements request event types, alternate
keys, all keys and associated text. The core owns child Kitty negotiation and
screen stacks; a Go encoder preserves the host's logical key/text and all eight
modifier bits. Release events go to the terminal which received their press,
even after focus changes; palette-owned releases are consumed. This cannot
recover events or alternate keycodes the host never reported. [5](#source-5)
[6](#source-6) [13](#source-13)

[FACT] With no child Kitty flags, the native core encoder follows its legacy
modes, including application cursor and modifyOtherKeys. Distinguishable
Control combinations may use CSI-u in that profile. Bare Enter is CR; the
adapter does not turn every modified Enter into LF. The pinned Ultraviolet
functional-key decoder leaves Kitty Meta/Super positions unconverted; a
support-aware workaround normalizes them, with an independent byte oracle.
[5](#source-5) [7](#source-7) [8](#source-8)

[FACT] Host LF decodes as Ctrl+J, distinct from CR/Enter. With restored Kitty
flags 3, Ctrl+J becomes `CSI 106;5u` while bare Enter remains CR. The PTY smoke
sends CR to submit shell commands; LF is not a mode-independent Enter shortcut.
[7](#source-7) [16](#source-16)

[FACT] Keyboard tests cover 11 forms × 256 modifiers × 3 event types, explicit
bytes, negotiation, ownership and legacy modes. Dependency regressions cover
combining text, OSC 8 and host keyboard-stack restoration. This is automated
coverage, not native terminal acceptance. [7](#source-7) [8](#source-8) [9](#source-9)

[FACT] Committed IME text has separate real reader/PTY and palette coverage.
Kitty text-only key 0 preserves its payload, independently of Ctrl+Space.
[18](#source-18)

[FACT] Paste routes to the busy overlay, editable palette or live tab; child
mode controls bracketed wrapping. A bounded queue reports rejection and
transport errors instead of waiting for the PTY reader. Resize reaches child
surfaces; measured host default colors reach emulators. [6](#source-6)

[FACT] Host focus reports and tab/palette ownership determine which child has
focus. Mode 1004 gates child reports; its observed initial state and subsequent
changes use the ordered input queue, with duplicates suppressed. A real local
PTY regression covers host blur/refocus and palette transitions. [14](#source-14)

[FACT] Mouse gestures retain their original application or chrome owner through
focus/size changes. The native encoder applies effective child mouse modes;
busy palette commands also receive live-grid input. Alternate-screen wheel
events become application-cursor-aware arrows when mode 1007 requests it;
otherwise the TUI scrolls history. Tab content without application mouse input
supports local selection; host selection/copy remains independent. [10](#source-10)
[15](#source-15)

[FACT] Inside a live child only two keys are reserved: the palette key and
the pane prefix (`Ctrl+Q`), which reaches pane and tab actions from every
focus [27](#source-27).

[FACT] Defaults: Ctrl+Y palette, Ctrl+Q pane prefix, 10,000 scrollback lines, bounded palette height.
`LoadTUI` writes missing defaults and uses non-strict YAML decoding. Input debug
uses `YOLOCTL_TUI_DEBUG` and `YOLOCTL_TUI_DEBUG_LOG`. [11](#source-11)
[12](#source-12)

## Sources

1. <a id="source-1"></a> [tui.go](../../internal/tui/tui.go#L526) — `opensLiveSurface`, dispatch and `openTab`.
2. <a id="source-2"></a> [palette.go](../../internal/tui/palette/palette.go#L27) — `Insert`, `set`, `singleLine`, `Submit`, `CompletionInput`.
3. <a id="source-3"></a> [complete.go](../../internal/tui/yoloctlcli/complete.go#L1-L103) — `Complete` and result parsing.
4. <a id="source-4"></a> [tui.go](../../internal/tui/tui.go#L1647-L1884) — `handleKey`, `handleRunningKey`, tab close.
5. <a id="source-5"></a> [terminal_keys.go](../../internal/tui/terminal_keys.go#L1-L310) — host normalization, `sendKey`, `childKey`, `kittyKey` and functional mapping.
6. <a id="source-6"></a> [tui.go](../../internal/tui/tui.go#L1081) — `Update`, release/paste routing, `sendInput`, input notices and `reportViewErrors`.
7. <a id="source-7"></a> [terminal_keys_test.go](../../internal/tui/terminal_keys_test.go#L1) — negotiated bytes, restored Enter/Ctrl+J, modifier matrix, release ownership, independent modifier oracle and palette Tab reports.
8. <a id="source-8"></a> [keys_test.go](../../internal/tui/keys_test.go#L1-L122) — legacy decode/encode, Control text, reserved chords and DECCKM.
9. <a id="source-9"></a> [dependencies_test.go](../../internal/tui/dependencies_test.go#L1-L136) — pinned host decoder/renderer/keyboard-stack regressions and palette input loop.
10. <a id="source-10"></a> [Mouse delivery and selection boundaries](terminal-mouse.md) — native encoding, gesture ownership, console coordinates and selection limits.
11. <a id="source-11"></a> [tui.go](../../internal/config/tui.go#L1-L482) — configuration, commented defaults and load.
12. <a id="source-12"></a> [debug.go](../../internal/tui/debug.go#L1-L28) — opt-in input diagnostics.
13. <a id="source-13"></a> [tui.go](../../internal/tui/tui.go#L2147) — `View`, host keyboard enhancement requests.
14. <a id="source-14"></a> [Display snapshots, history and focus](terminal-display.md) — focus state, mode gating and input-delivery regressions.
15. <a id="source-15"></a> [Native selection and explicit copy](terminal-selection.md) — local selection and conditional copy-key ownership.
16. <a id="source-16"></a> [box-attach.sh](../../scripts/smoke/box-attach.sh#L77) — scripted Enter bytes in `pty_run` and shared detach/reattach input fixtures.
17. <a id="source-17"></a> [view_errors_test.go](../../internal/tui/view_errors_test.go#L93) — inherited-channel rejection, palette wrapping/defer, background focus and standalone diagnostics;
    [holder_closed_test.go](../../internal/tui/holder_closed_test.go#L17-L108) — exitless holder closes in tab and standalone views, and other failures in the palette.
18. <a id="source-18"></a> [Compatibility evidence](terminal-compatibility.md) — legacy input, committed text, focus/cursor coverage and limits.
19. <a id="source-19"></a> [Host integrations](host-integrations.md) — explicit PNG paste ownership and live browser approval.
20. <a id="source-20"></a> [palette_paste_test.go](../../internal/tui/palette_paste_test.go#L13) — host-reader paste/focus and cursor alignment regression.
21. <a id="source-21"></a> [Palette input row](../../internal/tui/tui.go#L2587) — `inputLine` lays out the palette legends and budgets header width. Related helpers are `contextChip` and `promptLine`.
22. <a id="source-22"></a> [tui_test.go](../../internal/tui/tui_test.go#L878) — wave width, context position and command echo regressions.

23. <a id="source-23"></a> [Tab labels](../../internal/tui/tui.go#L2851) — `tabStripLabels`.
24. <a id="source-24"></a> [Tab title regressions](../../internal/tui/microfix_ui_test.go#L12) — `TestTabStripStripsOnlyExactLeadingYoloctlPrefix`.
25. <a id="source-25"></a> [Window title format](../../internal/tui/windowtitle/title.go#L11-L59) — `trimWrapper`, `Format` and `TabLabel`.
26. <a id="source-26"></a> [Window title regressions](../../internal/tui/microfix_ui_test.go#L50) — `TestWindowTitleCollapsesOnlyExactGeneratedPrefixes`.
27. <a id="source-27"></a> [TUI pane prefix](tui-pane-prefix.md) — precedence and pane keys.
28. <a id="source-28"></a> [palette_quit_test.go](../../internal/tui/palette_quit_test.go#L9-L26) — empty/nonempty idle-palette draft quit regression.
29. <a id="source-29"></a> [Palette arrow routing](../../internal/tui/pane_prefix.go#L138) — notice precedence before the palette handles modified arrows.
30. <a id="source-30"></a> [Host arrow regression](../../internal/tui/palette_arrows_test.go#L10) — wire sequences with and without notice focus.
31. <a id="source-31"></a> [session.go](../../internal/tui/term/session.go#L450-L515) — `pump` joins the private stream before `writeExitBanner` uses its retained error.
32. <a id="source-32"></a> [tui.go](../../internal/tui/tui.go#L1481-L1520) — `reportViewErrors` routes private attachment diagnostics.
33. <a id="source-33"></a> [Selected space update](../../internal/tui/space_switch.go#L571) — `switchTo` (also through `switchSpace`) changes `ctxSpace`; `initSpace` initializes it.
34. <a id="source-34"></a> [Space switch title regression](../../internal/tui/space_switch_test.go#L49) — `TestSpaceSwitchConfirmationAndWarnings`.
35. <a id="source-35"></a> [Window title inputs](../../internal/tui/tui.go#L2211-L2219) — `View` uses the selected or attached space and current tab title.
36. <a id="source-36"></a> [Chat window title](../../internal/chatui/view.go#L470) — `View` formats its title using `opts.Space`.
37. <a id="source-37"></a> [Space view window title](../../internal/tui/spaceview/model.go#L734) — `View` formats its title using `opts.Space`.
38. <a id="source-38"></a> [Standalone attachment space](../../cmd/yoloctl/controller_client.go#L470-L495) — `callControllerTerminal` passes `req.Space` to `RunAttached`.
39. <a id="source-39"></a> [Tab completion](../../internal/tui/tui.go#L2052-L2103) — `matchCandidates`; `TestPaletteOffersOnlyNamesItsLineCarries`; `completePalette` asks `askCompletion`; `tabCompletionMsg` applies only to its line; `TestTabCompletionRunsOffTheUpdateLoop` in palette_tab_async_test.go.
40. <a id="source-40"></a> [Host palette cursor](../../internal/tui/tui.go#L2369-L2401) — `hostCursor` maps the edit point to displayed cells (`TestBughuntF4PaletteCursorFollowsWideText` and `TestPaletteCursorFollowsWindowedText` in `palette_cursor_test.go`).
