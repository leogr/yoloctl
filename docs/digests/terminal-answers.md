# Open questions to the terminal

Verification: `bb321130f10972d5bed15f93b502a19fc1c19f79` and accompanying changes; Bubble Tea 2.4.1.

[FACT] Every view that takes over the terminal starts through
`termgate.NewProgram`: the TUI, standalone attach, chat, activity, audit,
Follow, the file picker and the space view. While a view runs, all its output
passes the gate. A write that holds a question to the terminal (modes, colors,
cell size, device attributes, pictures) gets a marker question, `CSI 5 n`,
appended in the same write. [1](#source-1) [2](#source-2)

[FACT] When the view ends, on every way out that returns from `Run`, the gate
reads until the answer to the last marker, `CSI 0 n`, is in. Only then does it
leave raw mode. It takes no byte after that answer, so keys typed later reach
the shell. With no question open it reads nothing and quitting takes no longer.
The wait also ends when reading fails, or 2 seconds after the last question was
written, for a terminal that never answers. [1](#source-1) [3](#source-3)

[FACT] If raw mode or the size fails before Bubble Tea runs, the gate ends the
program with `Kill`. A stream that already sends to the view is then released,
as it is when Bubble Tea's own start fails. [1](#source-1) [3](#source-3)

[FACT] The gate counts only the markers' answers. An answer that a terminal
sends after the marker's, or later than the limit, stays for the shell. Keys
typed before the last answer are read with it and dropped when the view ends. [1](#source-1)

[FACT] A view hands the terminal to another program through
`termgate.ExecProcess`: the same wait, then the program gets the real terminal
files in their ordinary mode. Afterwards the view gets raw mode, the current
size and the keys and answers that came in during the wait. [1](#source-1) [3](#source-3) [4](#source-4)

[FACT] The gate's reader is a file for Bubble Tea, which can stop reading only
then; its writer is none, which switches off Bubble Tea's own question and wait
at the end. Bubble Tea then no longer reads the size and color depth itself, so
the gate supplies both. A view's own color depth wins. Without a terminal on
both sides a view runs as plain Bubble Tea. [1](#source-1) [3](#source-3) [5](#source-5)

`box attach --passthrough` doesn't use the gate: it isn't a Bubble Tea view.

## Sources

1. <a id="source-1"></a> [termgate.go](../../internal/termgate/termgate.go#L103-L354) — `NewProgram`, `Program.Run`, `gate.write`, `gate.wait`, `answerLimit`, `ExecProcess`, `size`.
2. <a id="source-2"></a> [tui.go](../../internal/tui/tui.go#L275) — `Run`; the other callers of `termgate.NewProgram` are `RunAttached`, `runChatView`, `newActivityCmd`, `runAuditView`, `followview.Run`, `linkview.ResolveInitial` and `spaceview.Run`.
3. <a id="source-3"></a> [termgate_test.go](../../internal/termgate/termgate_test.go#L28-L305) — `TestBubbleTeaSeesOneFile`, `TestMarkerFollowsEachQuestion`, `TestAnswersAreCounted`, `TestWaitTakesNoByteAfterTheAnswer`, `TestAMarkerCountsUntilTheLimit`, `TestWaitEnds`, `TestRunReleasesSendersWhenItCannotStart`, `TestExecProcessHandsOverTheTerminal`.
4. <a id="source-4"></a> [chat_view.go](../../cmd/yoloctl/chat_view.go#L1191) — `chatAttacher`; the other caller of `termgate.ExecProcess` is `Model.attach` in internal/tui/spaceview/model.go.
5. <a id="source-5"></a> [Bubble Tea 2.4.1 tty.go](https://github.com/charmbracelet/bubbletea/blob/v2.4.1/tty.go) — `drainQueryReplies`, `checkResize`: what the library does only when input or output is a terminal file.
