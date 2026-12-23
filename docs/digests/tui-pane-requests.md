# TUI pane requests, attention and shared sessions

Verification: `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; the four exact-session guard flags re-read at `f57e5f5bfc8200dfc4e7ca47de8cd9916abcdb60` and accompanying changes; re-read cited symbols when changing behavior. Attach reuse re-read at `01e0ad3e5c7020b0a153eaf1948795ce19925441` and accompanying changes.

[FACT] An attach request from a `space view` or `chat` pane resolves in this
order:
1. **Reuse:** a pane that shows the same view is reused; its tab is selected
   and the pane focused. One lookup finds it, by what the pane shows: for an
   attach the same space, box and every other flag with its value, the
   exact-session `--chat-disk-id`, `--chat-declaration-id`,
   `--chat-generation` and `--chat-holder` included (argument
   order, `--flag=value` against `--flag value` and the `attach` alias aside,
   and an explicitly empty `--space` counts as none); a repeated flag, `--`
   or a command the attach parser does not know keeps the identical command
   text; a Follow view is the same when its path, link root, navigation
   root, space, host mode and resolved format match (or its argv is
   identical). A pane and
   its own opener argv always have the same key. Only a
   live pane is reused: one whose session is done is skipped even before its
   exit event arrives. It looks in the current tab first, then in tab and
   pane order.
   Reuse focuses the existing pane and leaves any empty pane in the
   requesting tab available.
2. **Empty pane:** otherwise, if the requesting pane's tab (where it is now)
   has an empty pane, the attach fills it
   ([empty panes and moves](tui-pane-moves.md)).
3. **New tab:** otherwise it opens in a new tab.

A reused or filled pane that a zoomed sibling hides ends the zoom.
A request never moves an existing view. Each pane's request carries its
session, set when its child starts; a request that arrives before then names
no pane. [1](#source-1) [2](#source-2) [7](#source-7) [13](#source-13)

[FACT] Each tab and each pane has an ID within its window. A tab's ID stays
while tabs are added, moved or closed around it. A pane's ID stays while the
pane moves between splits and tabs, and when an ended view reopens in its
place, so a second copy of the same box keeps its own instance. Every view
opens through one path, `openView`: into an empty pane, in place of an
ended view (the reopen), or in a new tab. The palette's new copy, tab
requests, file requests and Reopen use it; a typed live command first
looks for its open view ([palette reuse](tui-palette-reuse.md)).
[13](#source-13)

[FACT] Browser and image-paste requests are matched against every pane of
every tab. A browser prompt still opens at once, as for a background tab.
A tab other than the current one is badged, and a pane other than the
focused one is marked. [3](#source-3)

[FACT] Tab-owned notices use a separate `!`, cleared by an explicit tab visit,
with the persistent toast retained; it takes precedence over the dot below.
See [persistent notices](tui-notice-toasts.md) for source ownership. [12](#source-12)

[FACT] Existing bell/exit/request attention marks:
- **Triggers:** a bell, an exit or a browser request in a pane that is not
  the focused pane of the current tab (or while the palette has focus).
- **Mark:** that pane gets a mark, drawn as a bold orange `●` leading its bar
  ([pane chrome](tui-pane-chrome.md)).
- **Tab badge:** the tab is badged when not current, as before panes.
- **Clearing:** focusing the pane, by key, click or tab selection, clears the
  mark.
- **Bells:** they still reach the host live.
[4](#source-4) [5](#source-5) [8](#source-8)

[FACT] One managed session in two panes (D1) is two viewers of its single
holder. Each sends its own pane size, and the latest resize wins: the other
pane renders a short frame (blank rows below) or a clipped one (cut at its
border, a wide cell becoming a space). Its border stays intact until the pane
resizes again and takes the size back. A test checks this against a real holder
(`session.RunHolder`) and real managed views relayed by `session.Relay`;
only the OpenShell sandbox is faked. [6](#source-6) [9](#source-9)

[FACT] A pixel-mouse child in a pane the host is not reporting pixels for
(it was not focused) receives the cell's centre in measured pixels, relative
to its pane. With no measured cell size the event is not delivered.
An undivided tab keeps its previous behaviour. [10](#source-10)

[FACT] An opt-in acceptance driver (`YOLOCTL_PANES_ACCEPT_OUT=DIR`) runs the
real TUI program with real pane sessions: managed views of the real holder, a
space view sending real attach requests, shells, cell- and pixel-mouse
children and a bell. It feeds the bytes a host terminal sends:
- the palette key, the pane prefix and its keys;
- SGR cell and pixel mouse reports;
- the answers to the cell-size and pixel-mode queries.

The driver records 57 captures as plain text and ANSI. They cover the close
popup, prefix keys, tab picker, empty pane, moves, dock drags and the pane menu
staying open on `?`.
Browser and image requests and real host rendering are not covered.
[11](#source-11)

## Sources

1. <a id="source-1"></a> [Tab requests](../../internal/tui/tab_requests.go#L1-L110) — `tabRequestMsg.from`, `tabRequestHandler`, `handleTabRequest`.
2. <a id="source-2"></a> [Empty pane](../../internal/tui/placeholder.go#L35-L53) — `fillPlaceholder`; `Layout.Empty` in panes/layout.go.
3. <a id="source-3"></a> [Browser requests](../../internal/tui/host_actions.go#L72-L111) — `browserRequest`: badge and mark.
4. <a id="source-4"></a> [Bells and marks](../../internal/tui/bell.go#L1-L48) — `paneBellMsg`, `paneBellHandler`, `markUnfocused`; exits in tui.go `Update` (`tabExitMsg`).
5. <a id="source-5"></a> [Mark drawing](../../internal/tui/panes/compose.go#L261-L321) — `drawBar`; cleared by `Layout.SetFocus` and `tabs.Model.Select`.
6. <a id="source-6"></a> [D1 test](../../internal/tui/pane_session_test.go#L17-L82) — `TestOneSessionInTwoPanesLatestResizeWins`; `TestPanePTYsHaveTheirPaneSize` follows.
7. <a id="source-7"></a> [Request tests](../../internal/tui/pane_input_test.go#L317) — `TestEmptyPaneTransitions`.
8. <a id="source-8"></a> [Mark tests](../../internal/tui/pane_input_test.go#L431) — `TestBellAndExitMarkAnUnfocusedPane`; composer `TestComposeAttentionMarkAndState` in panes/compose_test.go.
9. <a id="source-9"></a> [Holder fixture](../../internal/tui/holder_fixture_test.go#L1-L280) — fake sandbox, `startManagedHolder`, `TestManagedRelayChild`, `managedView`.
10. <a id="source-10"></a> [Pixel conversion](../../internal/tui/mouse.go#L138-L179) — `deliverMouse`; `TestPixelChildInAnUnfocusedPaneGetsTheCellCentre` in pane_input_test.go.
11. <a id="source-11"></a> [Acceptance driver](../../internal/tui/panes_acceptance_test.go#L1-L586) — `TestPanesAcceptanceDriver`, `fakeHost`, `driverScript`, `TestFakeSpaceViewChild`.

12. <a id="source-12"></a> [Notice ownership](../../internal/tui/notices.go#L33) — `postTabNotice`, `postSurfaceNotice`; tabs.go `Select`; tui.go `tabStripLabels`.
13. <a id="source-13"></a> [View lookup](../../internal/tui/views.go#L26) — `viewKey`, `viewKeyOf`, `attachViewKey`, `repeatsAFlag`, `live`, `openView`, `findView`; `Pane.ID` in panes/layout.go, `Tab.ID` and `Model.Add` in tabs/tabs.go, `reattachPane` in reattach.go; tests in views_test.go and `TestEndedCopyReattachesInItsOwnSplit`.
