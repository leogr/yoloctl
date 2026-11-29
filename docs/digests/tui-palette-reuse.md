# TUI palette reuse of open views

Verification: `11f937a2c03829ed4936d93f8902abd1ab975cd3` and accompanying changes; re-read cited symbols when changing behavior.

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
These are leogr's answers to the design's questions (Q1 a, Q2 a; Q3 keeps
slice A's key; Q4 b, below), each one package switch
(`reuseEveryLiveCommand`, `emptyPaneFirst`), not a setting. [1](#source-1)

[FACT] The lookup pins the typed argv as a launch does (`pinLaunchArgs`,
also used by `startPane`), so `box attach coder` finds the pane opened as
`box attach coder --space dev` in a window on dev; an explicit other space,
other flags or a chat click's exact-session guards stay separate views
(slice A's view key). A pane keeps the argv it was opened with (`Opened`)
beside `Args`, which a follow replaces with its resolved form when it
registers; a typed line matches either. Only running panes count. The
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

[FACT] A relative follow line in a space matched only by what a registered
pane was opened with comes forward without reading the space's default
folder again, so it may show an earlier file; the notice then names the file
it brought forward (`follow /old/docs/x.md was already open · …`), also when
that view was in front.
[1](#source-1)

[FACT] Tests cover the attach forms, other space, flags, an ended view, a
shell, every-command reuse, chat, space view and a followed log, the empty
pane both ways, the focused copy, a zoom, prefix `c` and a palette command,
a relative follow line before and after its pane registered, follow formats
and the header status at 120 and 80 columns with its fade. [2](#source-2)

[FACT] The lookup uses slice A's view key as it is, which holds a follow's
resolved format: `follow --format text notes.md` opens anew beside the
Markdown view of that file, and the same format, explicit or by the
extension, comes forward, also after the pane registered its file.
[4](#source-4) [5](#source-5)

## Sources

1. <a id="source-1"></a> [Palette reuse](../../internal/tui/palette_reuse.go#L25) — the switches, `reusableView`, `pinLaunchArgs`, `typedMatchOf`, `reuseTyped`, `relativeVMFollow`, `bringForward`, `reuseStatus`; `dispatch` and `openLive` in tui.go.
2. <a id="source-2"></a> [Tests](../../internal/tui/palette_reuse_test.go#L52) — `TestPaletteBringsAnOpenAttachForward` and the tests after it.
3. <a id="source-3"></a> [Opened argv](../../internal/tui/panes/layout.go#L51) — `Pane.Opened`; set in `startPane`, tui.go.
4. <a id="source-4"></a> [View key](../../internal/tui/views.go#L191) — `shows` compares a follow's `format`, set by `followFormat`.
5. <a id="source-5"></a> [Format test](../../internal/tui/palette_reuse_test.go#L334) — `TestPaletteFollowFormatsStaySeparate`.
