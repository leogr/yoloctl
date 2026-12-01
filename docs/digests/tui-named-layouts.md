# TUI named layouts

Verification: `a25bc1d8d28e0fed8b8a60ece4b2ca7bb0ed26a9` and accompanying changes.

[FACT] Beside its unnamed layout ([layout restore](tui-layout-restore.md)), a
space can keep named layouts, each a full set of tabs and splits. What the
person sees calls a layout a **view** (one constant, `viewWord`), as in
"unnamed view", "named view" and the popup's `View` row; files and code names
keep saying layout. A window is
on exactly one layout: a space and a name, none for the unnamed one. Every
save, restore and label goes through that pair. Named layouts are saved by the
same `layout_restore` rules as the unnamed one: a named layout keeps changing as
the window works in it. A new window starts on its space's unnamed layout.
The chip and the switch dialog say `dev (review)`; the chip cuts a long name, down to
`…`, so the command line keeps 40 cells, or half the row when that is less, as
far as cutting the name allows. [1](#source-1) [4](#source-4) [5](#source-5)

[FACT] A named layout's file is `<config root>/tui/layouts/<space>-<disk>/<name in
lower case>.yaml` (directory 0700, file 0600), beside the unnamed layout's
file. The file keeps the spelling shown in its `name`. The unnamed file never
carries a name and is encoded as before. Names use the general entity grammar, and a refused name is explained in plain
words.
Every write or removal in the folder holds the folder's `flock` lock,
`.lock`: ordinary saves, Assign name, Rename and Delete. A taker waits for another
window's hold, with one two-minute fail-safe, then reports that another window
holds its views. The unnamed file takes no lock. [1](#source-1) [5](#source-5)

[FACT] The switch popup lists each space's unnamed layout, then its named ones,
sorted. A row shows the saved tab count and ` · current` for this window's
layout, where the count is what the window would save now. A file that does not
decode shows ` · cannot be read` without a count. A space whose disk cannot be
read shows its unnamed row only. Under the list, a `View` row holds the buttons
for the view this window is on: **Assign name** and **Delete** on the unnamed
view, **Rename** and **Delete** on a named one. Tab, Shift+Tab, Left and Right
reach the ones that can act, and a click on a dim one, or Tab or an arrow
passing over it, says why; the reason goes when the selection moves, but a
refusal of the name being typed stays. Up and Down give focus to the list, and
the wheel leaves it. Only a drawn button acts on a click; the header's ✕ closes
the popup. The name field keeps its insertion point in view. A popup narrower
than its widest button shows no buttons. A row only switches: Enter on another
row, including another view of the same space, opens the switch dialog, and
Enter on the current row does nothing. [2](#source-2) [3](#source-3) [6](#source-6)

[FACT] Assign name first saves the unnamed view the window leaves, then
publishes the tabs under the new name with a hard link that never replaces a
file, and puts the window on it. Rename publishes the new name the same way, then removes the
old file inside one hold of the lock, so another window's overlapping save
lands wholly before it or wholly after it. A window that renames its own
layout without unsaved edits writes nothing over the moved file when it
leaves; its unsaved edits are saved as before. A change of case only rewrites the
file. A name taken in any spelling is refused, and the field keeps its text.
A file that cannot be read is refused by Rename. Delete on the unnamed view
asks in the popup, then forgets its saved file on the disk the window opened
(refused when the space is no longer on it) and keeps the tabs open, which
become what is saved: nothing is written again until the next change. Delete on a named view asks in the
switch dialog ("Delete view dev (review) and switch to dev?", **Delete &
switch**), which lists what closing the tabs may end; on accept the file is
removed, the tabs close without saving the deleted view, and the window
switches to the unnamed view. Another window on a renamed or deleted layout
writes the old name again at its next save. [1](#source-1) [2](#source-2)

[FACT] A named row keeps the disk it was listed from. The switch dialog, Rename
and Delete read the space's disk again before their first effect. If the space
was replaced, the tabs and the new disk's files are kept: a switch to a named
row and Rename read the list again, and the two Delete paths say why nothing
was deleted. A restore reads the row's disk, so a window on a replaced space cannot
save into the replacement. Another window's change of case keeps the row
current; when the list shows the new spelling, the same rule as Rename keeps an
unedited window from writing when it leaves. [2](#source-2) [3](#source-3) [4](#source-4)

[FACT] Fixtures cover the file and the unchanged unnamed encoding, competing
names and spellings, Rename against a save in both orders, the lock's wait and
fail-safe, the popup at 120, 80 and 40 columns, keys and clicks, a switch within
one space, a replaced space for each action and the restore, an unreadable
file, and two windows. These tests are not native macOS proof. [7](#source-7)

## Sources

1. <a id="source-1"></a> [Named layout files](../../internal/tui/layout_named.go#L18) — `namedLayoutPath`, `lockNamedLayouts`, `createNamedLayout`, `renameNamedLayout`, `removeNamedLayout`, `listNamedLayouts`.
2. <a id="source-2"></a> [Popup layouts and actions](../../internal/tui/layout_picker.go#L18) — `listSpaceLayouts`, `pickerRows`, `isCurrentRow`, `pickerWhy`, `pickerFooter`, `pickerSubmit`, `saveLayoutAs`, `pickerDelete`, `pickerReplaced`.
3. <a id="source-3"></a> [Popup and switch](../../internal/tui/space_switch.go#L254) — `spacePickerKey`, `spacePickerOverlay`, `spacePickerClick`, `chooseSpace`, `acceptSpaceSwitch`, `switchTo`.
4. <a id="source-4"></a> [Restore](../../internal/tui/layout_restore.go#L243) — `restoreLayoutAt`, `snapshotLayout`; `contextChip` in tui.go.
5. <a id="source-5"></a> [Layout file](../../internal/tui/layout_file.go#L26) — `savedLayout.Name`, `writeLayoutFile`.
6. <a id="source-6"></a> [Popup faces](../../internal/tui/popup.go#L36) — `BodyStyle`, `Disabled`.
7. <a id="source-7"></a> [Regressions](../../internal/tui/layout_named_test.go#L98) — `TestNamedLayout*`, `TestSaveAs*`, `TestRename*`, `TestTheFolderLock*`, `TestThePopup*`, `TestSwitchWithinOneSpace`, `TestAReplacedSpace*`, `TestACaseOnly*`, `TestAnUnreadableNamedLayout`, `TestTwoWindowsOnOneSpace`; the picker golden in space_switch_test.go.
