# Command cards for ```yoloctl fences

Verification: `6c45cda6cf6e68be9f714daaed9c99b4fedb0453` and accompanying changes; Show with the path before the flags re-read at `f57e5f5bfc8200dfc4e7ca47de8cd9916abcdb60` and accompanying changes; re-read cited symbols when changing behavior. Chat Show admission verified at `6c1a31b6c61afad0dcdd10225bacb573e3800cee` and accompanying changes.

[FACT] Chat and Markdown Follow read a closed, top-level fence whose info
string is exactly `yoloctl` and whose body is one nonblank line as one palette
command: the line is split on whitespace as the palette splits it, and one
leading `yoloctl` word is dropped. A fence in a list item, a quote or an
unclosed fence, and a line with quotes, escapes or shell characters
(`` "'`\$|;&<> ``) or any character a terminal does not draw stays an
ordinary code card: only `unicode.IsPrint` characters other than the
default-ignorable ones, variation selectors and U+2800 are accepted (spaces
other than U+0020, controls, format, unassigned and private-use code points
are not). Each fence is decided on its own original bytes before chat or
Follow cleans the text for display (in chat after its attachment chips are
substituted, also as a table widens them, and before its image characters
become spaces; a lone carriage
return ends a line, as cleaning reads it), and a card is attached only to the
cleaned fence that starts at the same position with the same line; invalid
UTF-8 makes no fence a command.
[1](#source-1)

[FACT] A command card shows the command as it would be typed in the palette
of the window showing it: `--space` is written in when the command takes one
and names none, before any `--`. A chat's commands mean its space; a VM
Follow file's mean its space; a host Follow file's mean the TUI window's
`YOLOCTL_SPACE`, and none outside a TUI. A command that takes no space,
names one, or whose last `--host` or `--all-spaces` is true is not changed
(a false one still gets the space); an unknown or hidden command,
or one with an unknown or hidden flag, gets no card. The card's Copy button and
chat's Copy code copy that line. When it differs from the fence, the line is
shown under the card on rows that wrap at the width and are never copied as
message text. [2](#source-2) [3](#source-3) [4](#source-4) [5](#source-5)

[FACT] A `follow [--space S | --host] [--] PATH` command (the path also before
the flags, as pinning writes it) with no other flag
gets **▤ Show** when the view can open the same file: same mode and space as
the view's navigation, and an absolute path, or a relative one with `--space`
in a VM Follow whose default workdir is known (resolved there, as the CLI
does; a relative `--host` path, a `~` path or a relative path in chat gives
no Show). The
chip is admitted, checked and opened in the pane’s original navigation
context. A Chat card uses the absolute VM path under its pinned default
workdir, even if an ordinary Markdown link searches other roots. Outside a
TUI the card says "Open in the full yoloctl TUI to show". [3](#source-3)
[6](#source-6)

[FACT] Hovering a chip or focusing it from the keyboard shows its whole
command and then the file it opens on wrapped rows: in Follow over the last
document rows, in chat over the rows above the input (the end of the
transcript and the divider, up to the top band), never over the input. When
both do not fit the command is shown alone; where the window cannot hold it
the hint ends visibly cut (the card itself always holds the whole line;
Follow's footer marks a hint with no row left). The hint never covers the
row under the pointer or a focused chip's first visible row; its rows are no
click target, and a hover names the chip under the pointer before a focused
one. In Follow, Tab and Shift+Tab focus the admitted chips on screen and
Enter shows the focused one; a held key, an Enter inside a paste and one after
Ctrl+S (which retires the focus) do nothing, and Esc clears the focus; a
changed or removed fence retires it. In chat a Show chip is one of the
selected message's actions, shown once per Enter; typing in the input never
activates one. [7](#source-7)
[8](#source-8)

[FACT] Two Follow views of one file in different formats are different
views: the lookup key holds the format `follow` would use (`auto` by the
`.md`/`.markdown` extension). A saved layout keeps the opener's flags, not
this key field, so its files are unchanged. [9](#source-9)

## Sources

1. <a id="source-1"></a> [Parser](../../internal/markdownview/command.go#L37) — `commandFences`, `CommandArgv`; tests in command_test.go.
2. <a id="source-2"></a> [Card rows](../../internal/markdownview/body.go#L1397) — `appendCommandRows`, the `dl.Command` layout case; `CommandCard`, `localChip` in document.go.
3. <a id="source-3"></a> [Pinning and Show](../../cmd/yoloctl/presenter_commands.go#L36) — `presenterView.commands`, `followTarget`, `pinCommand`; tests in presenter_commands_test.go.
4. <a id="source-4"></a> [Follow's view](../../cmd/yoloctl/follow.go#L478) — `followPresenter`.
5. <a id="source-5"></a> [Chat's view](../../cmd/yoloctl/chat_view.go#L198) — the chat's `presenterView`.
6. <a id="source-6"></a> [Raw check in Follow](../../internal/followview/model.go#L174) — `renderFileTables`.
7. <a id="source-7"></a> [Follow keys](../../internal/followview/model.go#L1014) — `commandChips`, `focusChip`, the footer hint; tests in command_test.go.
8. <a id="source-8"></a> [Chat actions](../../internal/chatui/model.go#L1815) — `messageChips`, the Show action, Copy code; `stampFileAction`, `chipHint` in file_links.go; tests in command_test.go.
9. <a id="source-9"></a> [View key](../../internal/tui/views.go#L78) — `followFormat`, `viewKey.shows`; tests in views_format_test.go.
