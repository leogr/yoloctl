# TUI empty panes, tab moves and docking

Verification: `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; re-read cited symbols when changing behavior. Attach reuse and paste refusal re-read at `01e0ad3e5c7020b0a153eaf1948795ce19925441` and accompanying changes. The swap drag re-read at `1f1ef9c465a984b8c1ff2745281beb40f4901165` and accompanying changes.

[FACT] An **empty pane** is a pane with no session (`Pane.Empty`); a tab
holds at most one. The pane prefix with `|` or `-` splits the focused pane at
once with one, which takes focus; bars carry no split buttons. A second is refused with `fill or close the
empty pane first`; a split below 20×5 is refused as any split. Its bar says
`empty` with only ✕; its content is a dim hint naming the ways to fill it.
Focus landing on it, or a press on it, opens the palette: its input.
[1](#source-1) [2](#source-2) [3](#source-3)

[FACT] Transitions:
- **Live palette command:** fills the current tab's empty pane, whichever
  pane is focused, in place, before [reuse](tui-palette-reuse.md); prefix `c`
  bypasses it for a new tab.
- **Other command:** runs in the overlay; the empty pane stays.
- **Attach request:** from a pane of its own tab, an open pane showing the
  same view gets focus and the empty pane stays. If no pane matches, the
  attach fills the requesting tab's empty pane or opens a new tab.
- **Tab moves:** prefix `j` or a dock drag fill it with a whole tab.
- **Remove:** Esc on its empty palette line with no suggestion shown, its
  ✕, prefix `x` or `Ctrl+W`; the sibling takes the space. Esc in a draft
  only hides the palette; the next key opens it again.
- **Unchanged:** a failed start (persistent toast), a tab switch and back.
- A tab left with only its empty pane closes.
[1](#source-1) [4](#source-4) [5](#source-5)

[FACT] Every session path checks `Empty`: rendering, the tab title (the
first live pane's), cursor, focus reports, host mouse mode, wheel, selection,
copy, paste (“No input target here. Open the palette or focus a live pane.”), errors, colours, resize, close
(no `Session.Close`) and shutdown (`eachSession`). [3](#source-3)
[6](#source-6)

[FACT] A **move** grafts a tab's whole pane tree into the current tab as one
operation (`tabs.Model.Join`, `Layout.Graft`): beside a target pane with
half its space, or in place of the empty pane. The preflight lays the joined
tree out as if unzoomed, bars included, and needs every pane at 20×5. A
refusal changes nothing: `that is this tab`, `no tab N`, `tab N has an
empty pane`, `too small for tab ❷'s panes`. A commit closes and starts no
session and keeps every pane; zoom clears, the joined tree's focused pane
takes focus, the source tab leaves the strip and the destination stays
active. Exits, bells and requests find their pane by session where it is now.
[7](#source-7) [8](#source-8)

[FACT] Prefix `j` opens the tab picker in join mode: below the focused pane,
or into the empty pane, as its title says. Rows the move would refuse are
grey with their reason. A digit or Enter acts with the preflight repeated; a
refusal stays in the footer for at least 3 s. The destination (tab, and its
empty or focused pane) is captured at open; a change cancels it with an
inert notice ([pane menu](tui-pane-menu.md)).
Prefix `!` moves the focused pane of a divided tab to a new last tab, which
becomes active (`already its own tab` otherwise). [4](#source-4) [9](#source-9)

[FACT] **Dock drag** (a chrome gesture): a press on a tab label that then
moves by a cell keeps the shown tab and drags the pressed one, its label in
reverse video. The target is the visible pane under the pointer and its
nearest edge, a column counting half a row; the empty pane is whole. Each
motion runs the preflight: a passing half is tinted 256-colour 94 with the
pane's border orange; a refused one is hatched grey with the reason on the
ephemeral content hint, otherwise `drop on a pane: left · right · top · bottom · Esc
cancels`. Borders, bars, the strip and the palette are no target; the active
tab gets `drop needs another tab`. The release re-resolves and re-checks; a refusal becomes a persistent global toast. Esc, host blur, a tab switch, another button, the
dragged tab going or its layout changing cancel. No child receives it. [2](#source-2) [10](#source-10) [11](#source-11)

[FACT] **Swap drag**, a chrome gesture begun by Ctrl or Alt on a bar's
title or band: the target is another visible pane of the tab under the
pointer, by its content or bar title or band, an empty pane included, tinted
whole (`Drop.Whole`). The source, buttons (an ended view's Close and
Reopen or Re-attach on its last content row too, by `endedButtonAt`), borders,
the strip and the palette are none. The release re-resolves it in the current rectangles and calls
`Layout.Swap`, as prefix `{`/`}` do but without adjacency: slots keep their
sizes, focus follows the dragged pane, sessions resize once. The dock drag's
cancels apply, plus the dragged pane going. No child receives it. A terminal
that keeps both chords never reports the press; the pane menu and `{`/`}`
remain. [2](#source-2) [10](#source-10) [14](#source-14)

[FACT] Tests cover graft sides, filling, refusal, drop sides and drawing
(goldens) and the bars, `Swap` and a whole drop; PTY model tests cover the
transitions, the audit, `j`, `!`, the picker, a held key and a gesture across
a move, dock targets and cancels, and swap drags from decoded SGR reports
(non-neighbours, first motion, modifiers, cancels, resize, close, buttons,
ended-view buttons, empty target, child input). The acceptance driver adds the empty pane, a
break, a join and dock drags.
[12](#source-12) [13](#source-13) [15](#source-15)

## Sources

1. <a id="source-1"></a> [Empty pane](../../internal/tui/placeholder.go#L1-L102) — `openPlaceholder`, `fillPlaceholder`, `inChooser`, `syncPlaceholder`, `placeholderRows`.
2. <a id="source-2"></a> [Bar buttons and drop](../../internal/tui/panes/layout.go#L304-L480) — `Pane.Empty` at L65; `Layout.Empty`, `Replace`, `barButtons` at L761, `barSegs`, `Drop`, `DropAt`, `SetDrop`, `ShownDrop`, `Drop.rect`.
3. <a id="source-3"></a> [View and keys](../../internal/tui/tui.go#L2119-L2216) — `View`, `hostCursor` (L2368); `handleKey` (L1676), `handleChromeClick` (L1551), paste in `Update` (L1420).
4. <a id="source-4"></a> [Pane keys](../../internal/tui/pane_prefix.go#L406-L480) — `splitAct`, the `!` and `j` rows of `paneKeys`.
5. <a id="source-5"></a> [Requests](../../internal/tui/tab_requests.go#L123-L160) — `handleTabRequest`; `dispatch` in tui.go.
6. <a id="source-6"></a> [Session paths](../../internal/tui/frames.go#L20-L220) — `eachSession`, `tabFrame`, `scroller`, `syncFocus`; guards in selection, mouse and geometry files.
7. <a id="source-7"></a> [Graft](../../internal/tui/panes/layout.go#L336-L403) — `CanGraft`, `Graft`, `graft`, `fits`.
8. <a id="source-8"></a> [Tab moves](../../internal/tui/tabs/tabs.go#L32-L256) — `Join`, `CanJoin`, `Break`, `ClosePane`, `Tab.Title`; `tabExitMsg` in tui.go.
9. <a id="source-9"></a> [Join picker](../../internal/tui/tab_picker.go#L47-L242) — `openJoinPicker`, `checkPicker`, `pickerOverlay`, `pickTab`; `joinTab`, `canJoin`, `breakPane` in placeholder.go (L105-L171); `popup.Dimmed`.
10. <a id="source-10"></a> [Dock and swap gestures](../../internal/tui/chrome_gestures.go#L120-L327) — `chromeMotion`, `dockTarget`, `dockMotion`, `dockRelease`, `endDock`, `swapTarget`, `swapMotion`, `swapRelease`, `cancelChrome`; `endedButtonAt` in reattach.go (L220-L230); the reversed label in `tabStrip`.
11. <a id="source-11"></a> [Drop drawing](../../internal/tui/panes/compose.go#L43-L158) — `drawDrop`, the orange target border in `Compose`.
12. <a id="source-12"></a> [Layout tests](../../internal/tui/panes/move_test.go#L1-L220) — graft, replace, drop (whole drop in `TestComposeDrop`) and bar tests; goldens `drop-tint`, `drop-hatch`; `TestSwapAnyTwoPanes` in layout_test.go.
13. <a id="source-13"></a> [Model tests](../../internal/tui/pane_moves_test.go#L1-L479) — moves, picker, break, audit, dock; `TestEmptyPaneTransitions` in pane_input_test.go; `TestPanesAcceptanceDriver`.
14. <a id="source-14"></a> [Pane exchange](../../internal/tui/panes/layout.go#L635-L670) — `SwapFocused`, `Swap`.
15. <a id="source-15"></a> [Swap drag tests](../../internal/tui/pane_swap_test.go#L1-L464) — decoded SGR helpers, `fourPanes`, the swap tests.
