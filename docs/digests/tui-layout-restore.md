# TUI layout restore

Verification: `9932541254f4cde3b3e82b0d5537f28cba179ce7` and accompanying changes.

[FACT] The host TUI keeps each space's tabs and splits. `layout_restore` in
`tui.yaml` selects what happens: `autosave_closed` (the default, also for an
unknown value) saves about a second after a layout change and shows the
saved panes closed on return; `save_on_switch_or_quit` saves only on a clean
space switch or Ctrl+D; `reopen_all` saves like the default and reopens
every eligible pane on arrival. An in-box, operator or standalone attach
view keeps nothing. [1](#source-1) [2](#source-2)

[FACT] What is kept, per pane, is the action its button would run once it
ends (today's Re-attach or Reopen) and that action's view key, only when a
restore would accept it (the one decision behind the switch dialog's count,
the save and the restore); other panes (editors, prompts, finite commands,
an exact-session attach) are left out and their split closes as if they had
been closed. Tab order, the shown tab, each
split's direction and ratio and the focused pane are kept; scrollback,
drafts and zoom are not. [2](#source-2)

[FACT] The file is `<config root>/tui/layouts/<space>-<disk>.yaml`, one per
data disk, owner-only
(0600, directory 0700), replaced atomically with fsync; a failed save keeps
the previous file and says so. It records the space's data disk identity: a
layout of another disk (the space destroyed and created again) is ignored,
and `space recreate` keeps it. A window saves only for the disk it entered
(a window that found no space binds once the space exists, at its first real
layout edit; an edit made before its own space was created from its palette
is saved when that create succeeds) and only after its layout was read; a file it could not read
stays as it is until a real layout change. Autosave compares, on each update,
a signature of the tabs, layout generations, focus and a hash of each pane's
argv and published Re-attach target, in memory without parsing, and reads
the space's bootstrap only when it saves. The disk part of the file name
follows the bootstrap's own grammar (32 hexadecimal digits, either case). On load each line must still pass today's
button rules as it is, name this space, parse with the attach flags this TUI
knows and match its saved view key; any other line is dropped with a notice
and never run. [3](#source-3)

[FACT] On return a saved pane is a closed view that runs nothing: it shows
its command, when it was kept and, for a box, that it reopens that box by
name, with today's Close and Reopen / Re-attach buttons. **Reopen all**
ends the tab strip while such panes remain and reopens each in its place,
as the same view instance, keeping the shown tab and each split's focus; it
keeps the strip's last cells at every width, `[Reopen all]` from 12 columns
and `↻` below, and its cells come before any tab under them. A saved split in a smaller window is squeezed as today's
splits are when the window shrinks. Automatic `reopen_all` opens chat only
when its room is ready. Otherwise the pane offers Reopen chat. The individual
button and the person's Reopen all use the ordinary interactive open.
Reopen all first checks the VM for the saved layout's space. A confirmed stop
offers one Start/Cancel popup before any pane runs. Start runs `space start
SPACE` in the palette and the panes reopen in place after that command
succeeds and the saved disk still matches. Cancel or a failed start leaves
the saved panes closed. A new input action during the status read discards
the pending request. [2](#source-2) [4](#source-4) [5](#source-5) [8](#source-8) [9](#source-9)

[FACT] A space switch saves the layout before its tabs close and restores
the new space's; teardown never saves, so it cannot replace a good layout
with an empty one, while closing the last tab yourself saves the empty
layout. The switch dialog says how many tabs and panes are kept, what the
mode does on return (closed, or reopened with `reopen_all`, which can start
a stopped box or its agent) and lists what is not; with something kept its
button reads **Switch**. Two windows
on one layout: the last successful save wins; a space can also keep named
layouts. Chat Settings shows the value
read-only. [2](#source-2) [6](#source-6) [7](#source-7)

## Sources

1. <a id="source-1"></a> [Config](../../internal/config/tui.go#L307) — `LayoutRestoreMode`, `TUI.LayoutRestore`, the template entry.
2. <a id="source-2"></a> [Save and restore](../../internal/tui/layout_restore.go#L39) — `snapshotLayout`, `saveLayout`, `syncLayoutSave`, `restoreLayout`, `keptPane`, `reopenAll`, `reopenAllButton`; tests in layout_restore_test.go.
3. <a id="source-3"></a> [Layout file](../../internal/tui/layout_file.go#L78) — `layoutFilePath`, `writeLayoutFile`, `readLayoutFile`, `checkOpener`.
4. <a id="source-4"></a> [Closed view](../../internal/tui/term/kept.go#L24) — `Kept`, `Session.Kept`.
5. <a id="source-5"></a> [Split shape](../../internal/tui/panes/shape.go#L1) — `Shape`, `Layout.Shape`, `FromShape`.
6. <a id="source-6"></a> [Switch dialog](../../internal/tui/space_switch.go#L598) — `switchSummary`, the save in `acceptSpaceSwitch`, the restore in `switchTo` (through `switchSpace` too); `confirmCloseLabel` in confirm_close.go.
7. <a id="source-7"></a> [Settings row](../../internal/chatui/overlay.go#L175) — `settingRows`: Layout restore.
8. <a id="source-8"></a> [Explicit Reopen all](../../internal/tui/reopen_all.go#L34) — `requestReopenAll`, `receiveReopenAll`, `startSpaceAndReopen` and `syncReopenStart`.
9. <a id="source-9"></a> [Confirmed stopped VM](../../cmd/yoloctl/view_space_status.go#L52-L64) — `lookupStoppedSpace` verifies the selected VM status and data disk.
