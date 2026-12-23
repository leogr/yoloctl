# Activity view

Verification: `5a96980ff100e3d001aba01e8025dd80e06e58cf` and accompanying changes. Activity's controller note re-read at `01e0ad3e5c7020b0a153eaf1948795ce19925441` and accompanying changes. Columns re-read at `86c1afda7764ed5ba941b126a6f65cfdf6a49f75` and accompanying changes.
Updated worker and controller anchors checked at `eb2f9469` and accompanying changes.
Watch loss verified on tree `e64d2a5a3029` and accompanying changes.

[FACT] `yoloctl activity [SPACE] [--operation ID]` is a live, read-only view
of the operations the space's controller records. On the host, SPACE defaults
to the space in use and needs its running controller: the target check never
boots a VM. The operator command guard admits `activity`; a box operator
watches only its own space, and another SPACE is refused ("limited to its
current space"). Without an interactive terminal the user error names the
host's JSON `yoloctl space operation SPACE`. [1](#source-1)

[FACT] The view sends only `control.receipts.watch`, which reads no client
input. The controller writes one JSON line per frame:
`operations` (the records `control.receipts` lists), `history_complete`
(false when the durable list or the orphan inventory could not be read) and
`note` (the controller's summary without the orphan count, which remains in
the explicit receipt list). Each record also carries `explanation`, the
controller's sentence for it. The frame and the change signal are taken
under one lock and written outside it, so a change made during a write wakes
the next frame. Changes during a write are coalesced, an unchanged frame is
not repeated, and there is no timer. The watch ends with its client
or the controller; a drain never waits for it.
[2](#source-2) [3](#source-3)

[FACT] The change signal, shared with reservation gates, is raised by every
receipt update (stored or in memory, admission included), each image-job save,
a recovered historical close, native storage failing or verified again, and
maintenance starting or ending. [4](#source-4) [5](#source-5)

[FACT] The handshake checked an operator box's live grant, and the
request must name the controller's space. The host and that box receive the
same frame: every record of the space, other principals, notes and
explanations included. `control.receipts` stays host-only. The grant is
checked once, at the handshake; an open watch is not re-authorized.
[2](#source-2) [6](#source-6)

[FACT] Admission records `target` for `box start`, `stop`, `restart`,
`recreate` and `destroy` when the request has exactly one argument, and for
`box exec` from its first argument. Only a valid box name is kept, never a
command, flag or payload. Other methods record none. [7](#source-7)
Receipts decode strictly: an unknown field makes `Receipts.Read` fail, and one
failed read fails `Receipts.List`. [8](#source-8)

[FACT] When the stream ends, the view shows "the controller is not answering;
trying again". A lost watch reports the connection error alone, since the
controller records no operation for the watch. Two seconds later the view
selects again the controller of the space
resolved at start (the header's, never the space now in use), with a
restarted controller's generation, and reopens the watch under a new request
ID, one try at a time until the view closes. [1](#source-1) [2](#source-2)

[FACT] The running section shows START and sorts by start time, newest
first. Below a divider, the finished section shows END and sorts by end
time, newest first. Each header also shows WHO, WHAT, ON and STATE. The
END column uses the recorded finish, completion or recovery time, in that
order. It shows `—` when none exists and uses the start only to place that
row. Off-day times include the short date, as in the steps.
[17](#source-17) [18](#source-18)

[FACT] ON is the recorded scope (an image build's tag when it names one),
else the target, else `—`. STATE comes only from typed facts: `preparing` (no
permission yet), `running`, `done`, `failed (exit N)`, `recovered` for a result
taken from a completion record, `nothing was changed` for not-applied,
`account declaration` or `revocation on disk` for applied, and `outcome
unknown` for an interrupted close without a completion; other states have
their own labels.
Steps name the asker. A failure before permission says "the controller never
allowed it to change anything". They show the controller's sentence and any
earlier, unrelated record with the same ID. The host also sees a `space operation`
hint. Steps wrap to the panel width. Short panes mark omitted details with
`… more details`. The controller's summary note also wraps. When height is
tight, it shows an ellipsis and leaves room for an operation row and the footer.
[9](#source-9)

[FACT] Enter toggles the steps, `/` filters on WHO, WHAT, ON and the shown
STATE, and Esc clears a filter; only `q` closes the view. ▸ marks the selected
row. A frame never
changes the selected record (`--operation ID` names it first); only a key does.
Its row follows it when rows reorder, and the table stays within the rows a
shorter list still has. While it is absent, its steps panel, or
a notice when the steps are closed, gives the history state: "not in the
controller's list (running ones and up to 256 finished are kept)" or "not
among the known records; the durable history is unavailable now"; ↑↓ picks
another.
STATE keeps 29 columns where it can. At tight widths, WHO, WHAT and ON can
shrink to their headings to make room for the result. The list and the
steps use the pane's actual size, reserving the last row for the footer
and clipping each line to the available cells. [9](#source-9)

[FACT] The TUI opens `activity` in a tab (not for help). The same typed line
brings that tab forward, an ended tab with an explicit space offers a reopen,
and completion offers running spaces. [10](#source-10)

[FACT] A saved action's detail names the source box, entry and event. It
links the originating operation and admitted child operations when present.
Recipe stops show the outcome, step, author-written literal reason and
supported remedy when present. agy's registered listener remedy uses the
validated target box, space and requested wake mode. Recreate without
confirmation has its own remedy. This receipt owns no mutation reservation.
Bound values, argv, command output and expanded stop reasons stay in the
recipe run. [11](#source-11) [12](#source-12) [13](#source-13) [14](#source-14)

[FACT] Activity explains a known saved-entry, declaration, run or session
refusal and points to the source box and entry. The private controller
exit and worker outcome carry that typed reason. If the attempt also has a
recipe outcome, Activity shows both. A generic failed attempt points to
child operations only when it has a child admission.
[12](#source-12) [15](#source-15) [16](#source-16)

[FACT] The controller marks the automatic listener attempt separately in
its receipt. Activity shows that attempt’s recipe outcome and operation
links. A proven target change takes precedence over a generic unconfirmed
result. Missing evidence retains the generic result. Results describing
submitted text, partial input or unknown delivery retain their recipe
outcomes. Saved-entry advice applies to saved actions.
[11](#source-11) [12](#source-12) [19](#source-19)

## Sources

1. <a id="source-1"></a> [Command and stream loop](../../cmd/yoloctl/activity.go#L28-L185) — `selectActivityTarget`, `newActivityCmd`, `streamActivity`, `activityLines`; `operatorTarget` (L78), `hostTarget` (L101) in cmd/yoloctl/controller_client.go; `guardOperatorCommands` in cmd/yoloctl/controller_mounts.go. Tests in cmd/yoloctl/activity_test.go and cmd/yoloctl/activity_watch_test.go.
2. <a id="source-2"></a> [Watch frames](../../internal/controller/receipt_watch.go#L15-L102) — `ReceiptWatchFrame`, `receiptList`, `watchFrame`, `watchReceipts`; dispatch in internal/controller/server.go `ServeConn` (L499–L503).
3. <a id="source-3"></a> [Watch tests](../../internal/controller/receipt_watch_test.go#L163) — blocked write, idle client and drain, operator access, history availability.
4. <a id="source-4"></a> [Change signal](../../internal/controller/live_receipts.go#L86) — `persistExecution`, `saveImageJob` (L240), `publishHistorical` (L267), `noteNativeStorageFailure` (L406); `receiptsChanged`, `notifyReceipts` in internal/controller/holds.go.
5. <a id="source-5"></a> [Storage and maintenance signals](../../internal/controller/recovery_scheduler.go#L234) — `repairStorage`; `Drain` (L163) and `reopenLocked` (L252) in internal/controller/server.go.
6. <a id="source-6"></a> [Handshake check](../../internal/controller/server.go#L320) — `Server.check` and the request space check in `ServeConn` (L404–L407).
7. <a id="source-7"></a> [Recorded target](../../internal/controller/receipt_target.go#L7-L27) — `boxTargetMethods`, `RequestTarget`; `beginExecution` in internal/controller/live_receipts.go (L42).
8. <a id="source-8"></a> [Strict receipt decoding](../../internal/controller/receipts.go#L22) — `Receipt`, `Receipts.Read` (L63), `Receipts.List` (L311).
9. <a id="source-9"></a> [View](../../internal/activityui/view.go#L335) — `state`, `stepsAt` (L392), `clock`, `wrapped`, `on` (L286), `visible` (L127), `selectedIndex`, `record`, `layout` (L593), `View` (L715), `noteRows`. Rendered regressions in internal/activityui/layout_theme_test.go and internal/activityui/small_pane_test.go. Small panes verified on tree `e64d2a5a3029` and accompanying changes.
10. <a id="source-10"></a> [TUI routing](../../internal/tui/tui.go#L535) — `opensLiveSurface`; `parseReopenView` in internal/tui/reopen_args.go; `reusableView` in internal/tui/palette_reuse.go; the completion table in cmd/yoloctl/completion.go.
11. <a id="source-11"></a> [Trigger Activity fields and recording](../../internal/controller/trigger_activity.go#L54).
12. <a id="source-12"></a> [Activity details](../../internal/activityui/view.go#L405-L450).
13. <a id="source-13"></a> [Non-reserving attempt](../../internal/controller/holds.go#L29).
14. <a id="source-14"></a> [Literal stop projection](../../internal/recipe/run.go#L78-L84).
15. <a id="source-15"></a> [Known private admission refusals](../../internal/controller/server.go#L359-L411).
16. <a id="source-16"></a> [Worker refusal on effect recheck](../../cmd/yoloctl/controller_internal.go#L683-L707).
17. <a id="source-17"></a> [Section order and end time](../../internal/activityui/view.go#L85-L125) — `running`, `recordedEndTime`, `sortOps`.
18. <a id="source-18"></a> [Section rendering](../../internal/activityui/view.go#L578-L676) — `tableStamp`, `table`; ordering and selection regressions in internal/activityui/view_test.go.
19. <a id="source-19"></a> [Automatic listener outcome](../../cmd/yoloctl/trigger_listener.go#L64-L79) — fixed recipe outcomes for admission and invocation failures.
