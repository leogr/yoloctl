# TUI palette reuse of open views

Verification: `9366049efd5160f3b9fa61672e38b88d9e084c28` and accompanying changes.

[FACT] A live command typed in the palette brings forward the running view
that already shows it instead of opening a second copy. Prefix `c` never
looks: it opens a second copy in a new tab. A command the palette runs
itself (`box list`) never looks. [1](#source-1) [2](#source-2)

[FACT] Which commands look (`reusableView`): views that show the same thing
each time, `attach`/`box attach`, `follow`, `chat`, `space view` and a
followed log (`box logs -f`, `space logs -f`, with any other options; only
the identical command line matches, so a bare `--host`, which follows every
space, differs from `--host` with a space name). A shell, an SSH session, an
editor or any other live command opens anew. An empty pane in the current
tab takes the command first, as before; reuse applies when there is none.
The live-command and empty-pane choices use two package switches
(`reuseEveryLiveCommand`, `emptyPaneFirst`), not a setting. [1](#source-1)

[FACT] The lookup pins the typed argv as a launch does (`pinLaunchArgs`,
also used by `startPane`), so `box attach coder` finds the pane opened as
`box attach coder --space dev` in a window on dev; an explicit other space,
other flags or a chat click's exact-session guards stay separate views
(slice A's view key). A pane keeps the argv it was opened with (`Opened`)
beside `Args`, which a follow replaces with its resolved form when it
registers. A relative VM Follow line is resolved afresh against the registered target as described below. Only running panes count. The
focused pane of the current tab comes first, then the current tab, then
tab and pane order. A match hidden by a zoomed sibling ends the zoom.
[1](#source-1) [3](#source-3)

[FACT] One function says what a reuse did (`reuseStatus`): the right side
of the header line shows it in place of the key hint, in orange, until it
fades after `noticeTime` (3 s) or the next palette submission; a newer
status keeps its own expiry. A view
already in front gets no message; being moved to another tab or pane, or out
of a zoom, shows `already open · ^Q c opens it again in a new tab` (the
configured prefix). leogr chose this placement for now, to be reviewed.
[1](#source-1)

[FACT] A typed relative VM Follow line without an explicit navigation boundary resolves afresh off the input loop. Each accepted relative line completes even when another line is submitted while it resolves; a space change invalidates the old result. A line with an explicit link or navigation root retains that invocation. A unique match can focus a live view with the resolved path, space, root and format. The notice names the file it brought forward. On a miss, tie or incomplete lookup the normal Follow command handles resolution and selection.
[1](#source-1)

[FACT] Tests cover the attach forms, other space, flags, an ended view, a
shell, every-command reuse, chat, space view and a followed log, the empty
pane both ways, the focused copy, a zoom, prefix `c` and a palette command,
a relative follow line that resolves to an open bounded pane and a later tie, follow formats
concurrent relative submissions, and the header status at 120 and 80 columns with its fade. [2](#source-2)

[FACT] The lookup uses slice A's view key as it is, which holds a follow's
resolved format: `follow --format text notes.md` opens anew beside the
Markdown view of that file, and the same format, explicit or by the
extension, comes forward, also after the pane registered its file.
[4](#source-4) [5](#source-5)

## Sources

1. <a id="source-1"></a> [Palette reuse](../../internal/tui/palette_reuse.go#L25) — the switches, `reusableView`, `pinLaunchArgs`, `typedMatchOf`, `reuseTyped`, `relativeVMFollow`, `finishRelativeFollow`, `bringForward`, `reuseStatus`; `dispatch` and `openLive` in tui.go.
2. <a id="source-2"></a> [Tests](../../internal/tui/palette_reuse_test.go#L52) — `TestPaletteBringsAnOpenAttachForward` and the tests after it.
3. <a id="source-3"></a> [Opened argv](../../internal/tui/panes/layout.go#L51) — `Pane.Opened`; set in `startPane`, tui.go.
4. <a id="source-4"></a> [View key](../../internal/tui/views.go#L191) — `shows` compares a follow's `format`, set by `followFormat`.
5. <a id="source-5"></a> [Format test](../../internal/tui/palette_reuse_test.go#L334) — `TestPaletteFollowFormatsStaySeparate`.
