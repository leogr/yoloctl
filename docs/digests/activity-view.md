# Activity view

Verification: `5a96980ff100e3d001aba01e8025dd80e06e58cf` and accompanying changes.

[FACT] `yoloctl activity [SPACE] [--operation ID]` is a live, read-only view
of the operations the space's controller records. On the host, SPACE defaults
to the space in use and needs its running controller: the target check never
boots a VM. A box operator watches only its own space; another SPACE is
refused with the operator's usual "limited to its current space". The view
needs an interactive terminal; without one the user error names
`yoloctl space operation SPACE`, which prints the same records as JSON on the
host. `--operation` takes a valid request ID. [1](#source-1)

[FACT] The view sends one request, `control.receipts.watch`, which reads no
client input. The controller writes one JSON line per frame:
`operations` (the records `control.receipts` lists), `history_complete`
(false when the durable list or the orphan inventory could not be read) and,
for the host only, `note` (the list's own summary). Each host record also
carries `explanation`, the controller's fixed sentence for it, as
`control.status` gives the host. The frame and the change signal are taken
under one lock and written outside it, so a change made during a write wakes
the next frame. Changes during a write are coalesced; a frame equal to the
last one written is not repeated. The watch has no timer. It ends when its
client leaves or the controller stops; a drain never waits for it.
[2](#source-2) [3](#source-3)

[FACT] The change signal is the one reservation gates wait on. It is raised by
every ordinary receipt update, whether stored or kept in memory (admission
included), by each image-job save, by a recovered historical close, when
native storage fails or is verified again, and when maintenance begins or
ends. [4](#source-4) [5](#source-5)

[FACT] The handshake has already checked an operator box's live grant, and the
request must name the controller's space. The host and that box both receive
every record of the space, other principals included. `control.receipts`
stays host-only. In-flight commands are not periodically re-authorized (see
[operator](operator.md)), and the watch follows that rule.
[2](#source-2) [6](#source-6)

[FACT] Admission records `target` for `box start`, `stop`, `restart`,
`recreate` and `destroy` when the request has exactly one argument, and for
`box exec` from its first argument. Only a valid box name is kept; never a
command, flag or payload. Other methods record none. [7](#source-7)
Receipts decode strictly: an unknown field makes `Receipts.Read` fail, and one
failed read fails `Receipts.List`. [8](#source-8)

[FACT] When the stream ends, the view shows "the controller is not answering;
trying again". It waits two seconds and selects the space's controller again,
so a restarted controller's generation is used, then reopens the watch with a
new request ID. Each try stands alone until the view closes. [1](#source-1)

[FACT] Rows show WHEN, WHAT, ON, BY and STATE, running first, then by end
time. ON is the recorded scope, else the target, else `—`. STATE comes only
from typed facts: `preparing` (pending, permission not yet granted), `running`,
`done`, `failed (exit N)` (a recorded completion's status when there is one),
`recovered` for a result taken from a completion record, `nothing was changed`
for not-applied, `account declaration` or `revocation on disk` for applied, and
`outcome unknown` for an interrupted close without a completion. Set-up,
acknowledged, abandoned-image and not-recorded records have their own labels.
The steps name the asker, and for a failure before permission "the controller
never allowed it to change anything". The host's steps end with the controller's
sentence and the `space operation` command. [9](#source-9)

[FACT] Enter toggles the steps, `/` filters on WHAT, ON, BY and the shown
STATE, and Esc clears a filter or closes the view, as `q` does. Selection
follows the operation's ID when rows reorder. `--operation ID` selects that
record when it arrives. An absent ID is explained by the history state:
"not in the controller's list (running ones and up to 256 finished are kept)"
or "not among the known records; the durable history is unavailable now".
WHAT, ON and BY fit their content and give way, ON and BY first, so STATE keeps
29 columns where it can. [9](#source-9)

[FACT] The TUI opens `activity` in a tab unless help is requested. A typed
`activity` line brings the open tab with the same arguments forward, and an
ended tab with an explicit space offers a reopen. Completion offers running
spaces. [10](#source-10)

## Sources

1. <a id="source-1"></a> [Command and stream loop](../../cmd/yoloctl/activity.go#L27-L166) — `selectActivityTarget`, `newActivityCmd`, `streamActivity`, `activityLines`; `operatorTarget` (L74), `hostTarget` (L93) in cmd/yoloctl/controller_client.go. Tests in cmd/yoloctl/activity_test.go.
2. <a id="source-2"></a> [Watch frames](../../internal/controller/receipt_watch.go#L15-L105) — `ReceiptWatchFrame`, `receiptList`, `watchFrame`, `watchReceipts`; dispatch in internal/controller/server.go `ServeConn` (L459).
3. <a id="source-3"></a> [Watch tests](../../internal/controller/receipt_watch_test.go#L161) — blocked write, idle client and drain, operator access, history availability.
4. <a id="source-4"></a> [Change signal](../../internal/controller/live_receipts.go#L79) — `persistExecution`, `saveImageJob` (L222), `publishHistorical` (L249), `noteNativeStorageFailure` (L388); `receiptsChanged`, `notifyReceipts` in internal/controller/holds.go.
5. <a id="source-5"></a> [Storage and maintenance signals](../../internal/controller/recovery_scheduler.go#L234) — `repairStorage`; `Drain` (L145) and `reopenLocked` (L234) in internal/controller/server.go.
6. <a id="source-6"></a> [Handshake check](../../internal/controller/server.go#L301) — `Server.check` and the request space check in `ServeConn` (L374).
7. <a id="source-7"></a> [Recorded target](../../internal/controller/receipt_target.go#L7-L27) — `boxTargetMethods`, `RequestTarget`; `beginExecution` in internal/controller/live_receipts.go (L42).
8. <a id="source-8"></a> [Strict receipt decoding](../../internal/controller/receipts.go#L22) — `Receipt`, `Receipts.Read` (L62), `Receipts.List` (L310).
9. <a id="source-9"></a> [View](../../internal/activityui/view.go#L297) — `state`, `steps` (L348), `on` (L245), `visible` (L106), `selectedIndex`, `layout` (L465), `View` (L519). Goldens in internal/activityui/testdata; `TestRowsFromRealControllerFrames` reads frames written by internal/controller `TestActivityFramesFromRealReceipts`.
10. <a id="source-10"></a> [TUI routing](../../internal/tui/tui.go#L552) — `opensLiveSurface`; `parseReopenView` in internal/tui/reopen_args.go; `reusableView` in internal/tui/palette_reuse.go; the completion table in cmd/yoloctl/completion.go.
