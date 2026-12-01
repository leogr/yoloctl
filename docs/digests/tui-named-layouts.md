# TUI named layouts

Verification: `a25bc1d8d28e0fed8b8a60ece4b2ca7bb0ed26a9` and accompanying changes.

[FACT] Beside its unnamed layout ([layout restore](tui-layout-restore.md)), a
space can keep named layouts, each a full set of tabs and splits. A window is
on exactly one layout: a space and a name, none for the unnamed one. Every
save, restore and label goes through that pair. Named layouts are saved by the
same `layout_restore` rules as the unnamed one: a named layout keeps changing as
the window works in it. A new window starts on its space's unnamed layout.
The chip and the switch dialog say `dev (review)`. [1](#source-1) [4](#source-4) [5](#source-5)

[FACT] A named layout's file is `<config root>/tui/layouts/<space>-<disk>/<name in
lower case>.yaml` (directory 0700, file 0600), beside the unnamed layout's
file. The file keeps the spelling shown in its `name`. The unnamed file never
carries a name and is encoded as before. Names use the general entity grammar.
Every write or removal in the folder holds the folder's `flock` lock,
`.lock`: ordinary saves, Save as, Rename and Delete. A taker waits for another
window's hold, with one two-minute fail-safe, then reports that another window
holds the layouts. The unnamed file takes no lock. [1](#source-1) [5](#source-5)

[FACT] The switch popup lists each space's unnamed layout, then its named ones,
sorted. A row shows the saved tab count and ` · current` for this window's
layout, where the count is what the window would save now. A file that does not
decode shows ` · cannot be read` without a count. A space whose disk cannot be
read shows its unnamed row only. Under the list are **Save as…**, **Rename** and
**Delete**: Tab, Shift+Tab, Left and Right reach the ones that can act, and a
click on a dim one says why. Only a drawn button acts on a click; the header's ✕
closes the popup. Rename and Delete stay on the row they were opened on while
the list moves, and the name field keeps its insertion point in view. A popup
narrower than its widest button shows no buttons. Enter on another row, including another layout of the same space, opens
the switch dialog, and Enter on the current row does nothing. [2](#source-2) [3](#source-3) [6](#source-6)

[FACT] Save as first saves the layout the window leaves, then publishes the
tabs under the new name with a hard link that never replaces a file, and puts
the window on it. Rename publishes the new name the same way, then removes the
old file inside one hold of the lock, so another window's overlapping save
lands wholly before it or wholly after it. A window that renames its own
layout without unsaved edits writes nothing over the moved file when it
leaves; its unsaved edits are saved as before. A change of case only rewrites the
file. A name taken in any spelling is refused, and the field keeps its text.
A file that cannot be read is refused by Rename. Delete asks first and removes
only the saved arrangement; it is refused for the window's own layout.
Another window on a renamed or deleted layout writes the old name again at its
next save. [1](#source-1) [2](#source-2)

[FACT] A named row keeps the disk it was listed from. The switch dialog, Rename
and Delete read the space's disk again before their first effect. If the space
was replaced, the tabs and the new disk's files are kept and the list is read
again. A restore reads the row's disk, so a window on a replaced space cannot
save into the replacement. Another window's change of case keeps the row
current, with Delete dim; when the list shows the new spelling, the same rule
as Rename keeps an unedited window from writing when it leaves. [2](#source-2) [3](#source-3) [4](#source-4)

[FACT] Fixtures cover the file and the unchanged unnamed encoding, competing
names and spellings, Rename against a save in both orders, the lock's wait and
fail-safe, the popup at 120, 80 and 40 columns, keys and clicks, a switch within
one space, a replaced space for each action and the restore, an unreadable
file, and two windows. These tests are not native macOS proof. [7](#source-7)

## Sources

1. <a id="source-1"></a> [Named layout files](../../internal/tui/layout_named.go#L18) — `namedLayoutPath`, `lockNamedLayouts`, `createNamedLayout`, `renameNamedLayout`, `removeNamedLayout`, `listNamedLayouts`.
2. <a id="source-2"></a> [Popup layouts and actions](../../internal/tui/layout_picker.go#L15) — `listSpaceLayouts`, `pickerRows`, `isCurrentRow`, `pickerWhy`, `pickerFooter`, `pickerSubmit`, `saveLayoutAs`, `pickerDelete`, `pickerReplaced`.
3. <a id="source-3"></a> [Popup and switch](../../internal/tui/space_switch.go#L242) — `spacePickerKey`, `spacePickerOverlay`, `spacePickerClick`, `chooseSpace`, `acceptSpaceSwitch`, `switchTo`.
4. <a id="source-4"></a> [Restore](../../internal/tui/layout_restore.go#L243) — `restoreLayoutAt`, `snapshotLayout`; `contextChip` in tui.go.
5. <a id="source-5"></a> [Layout file](../../internal/tui/layout_file.go#L26) — `savedLayout.Name`, `writeLayoutFile`.
6. <a id="source-6"></a> [Popup faces](../../internal/tui/popup.go#L36) — `BodyStyle`, `Disabled`.
7. <a id="source-7"></a> [Regressions](../../internal/tui/layout_named_test.go#L98) — `TestNamedLayout*`, `TestSaveAs*`, `TestRename*`, `TestTheFolderLock*`, `TestThePopup*`, `TestSwitchWithinOneSpace`, `TestAReplacedSpace*`, `TestACaseOnly*`, `TestAnUnreadableNamedLayout`, `TestTwoWindowsOnOneSpace`; the picker golden in space_switch_test.go.
