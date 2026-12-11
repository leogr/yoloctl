# ▶ Run chips for ```yoloctl command cards

Verification: `2397923e8102cba98d46a633cf7cf83bff01fdac` and accompanying changes; re-read cited symbols when changing behavior. Chat command-card feedback re-read at `01e0ad3e5c7020b0a153eaf1948795ce19925441` and accompanying changes.

[FACT] A command card offers **▶ Run** only for a line of a fixed list:
`box list` (flags `--space`, `--json`, `--running`, `--runtime`, `--state`,
and `--workdir` with a clean absolute path) and `box exec BOX -- PROG ARGS…`
(flag `--space`), plus `box start`, `box stop`, `box restart` and the named
reads (the box lifecycle and read chips digest). All are
commands a box operator of the space could run. `box destroy`, `box recreate`
and `box cache clear`, and exec in a privileged box or the chat server, ask
first ([⚠ Confirm](tui-command-confirm.md)); every other command keeps Copy.
The line
must name the space of the card's pane: the window's for chat of that space
and a host file, the file's own for a VM Follow of another space. The view,
the host TUI and the controller check the same table. [1](#source-1)

[FACT] Run is offered only in a host TUI. The TUI gives its native view
children the disk its window entered (`YOLOCTL_TUI_SPACE_DISK`, never set in a
box's TUI or a standalone view). The card's source disk is, for chat, the
disk of the room on screen; for a VM Follow file, the disk of the host record
its displayed read's grants came from (kept after a failed refresh); for a
host file, the window's. For the window's own space it must be the window's
disk; for a pane of another space the TUI compares it with that space's host
record when the click arrives. [2](#source-2) [3](#source-3)
[4](#source-4)

[FACT] Each view (never the TUI) asks the controller with `box.run-target`, a
host-only read. Zero names give the answering disk (enough for `box list`). For each named box the read also gives its
declaration ID and a verdict from the evidence exec admission reads:
- running;
- a positively confined runtime (`agentbox.ClassifyRuntime` on the inspected
  container, so a declaration edited to ordinary over a running privileged
  container is still privileged);
- not the managed chat server (its room reservation, role label or protected
  mounts);
- a nonempty ID.

Drawing a card asks for nothing. The view reports the keys of the cards on
screen (in
chat also the footer's Run actions; none while Your call, a too-small window
or Follow's browser confirmation covers them). Only those boxes are read: at
once for a card that comes on screen, every 10 s while any is shown, never
when none is. Reads go one at a time, 64 names each, within a one-minute allowance; a
changed answer redraws the cards. With no answer,
only those chips say the space could not be read. An answer from another
disk leaves every chip Copy. The chip then reads
`▶ Run · dev/review · 4f2a91c0`, or the card says in its own words why it
has none (still checking, a stopped space or box, no ID, the chat server, an
unverified runtime, too long). [2](#source-2) [5](#source-5)

[FACT] A click sends one `present` request with the line, the shown disk and
box ID, and a rising count. Chat leaves feedback for a written Run or Confirm
to the host. A local write failure still appears in chat. A press and release must be on the same chip,
unchanged in between; Enter on a focused chip runs it once, and a held key
does nothing. Chat keeps the selected footer action by its ID: a Run that
appears takes no other action's place, and a selected Run whose target
changed is deselected. The TUI accepts it only from a live chat or Follow session, in
a host TUI, as that session's next count, for its pane's space and disk.
It parses the line again with the fence parser's refusals and opens a new
tab running it with `YOLOCTL_PRESENT` set for that one child. A Run tab
asks for nothing, offers no Reopen and is never kept by a saved layout.
[6](#source-6) [7](#source-7) [8](#source-8)

[FACT] `YOLOCTL_PRESENT` only adds refusals. The CLI reads it once at start
and removes it, refuses any command off the list, and sends it beside the
argv as `Request.Present`. The controller then:
- admits that request with the box operator's rules, whoever sends it;
- checks the list and the disk before the operation runs;
- for `box exec`, takes the native lock as an operator's exec does, and
  checks the declaration ID, the chat server and the runtime under it,
  before the endpoint is chosen.

A typed palette command and a genuine operator request are unchanged. A
chip's exec may wait behind another operation ("Waiting for another
operation…"); the same line typed in the palette takes no lock. Each refusal names its cause
and says nothing was run. [9](#source-9) [10](#source-10)

## Sources

1. <a id="source-1"></a> [The list](../../cmd/yoloctl/presenter_run.go#L124) — `runLines`, `checkRunLine`, `parseRunLine`; tests in presenter_run_test.go (with its `runArgv`).
2. <a id="source-2"></a> [The card](../../cmd/yoloctl/presenter_observe.go#L238) — `presenterRun.card`, `presenterRun.shown`, `newPresenterRun`; `DisplayLine.Card` in internal/markdownview/body.go, `CommandsShown` in both views; tests in presenter_observe_test.go.
3. <a id="source-3"></a> [Window disk](../../internal/tui/space_switch.go#L50) — `childEnv`, `termio.WindowDiskEnv`; tests in internal/tui/present_test.go.
4. <a id="source-4"></a> [Snapshot disk](../../internal/followview/model.go#L123) — `commandsFor`, `Snapshot.Disk`, `VMAccess.Disk`; `followVMReader` in cmd/yoloctl/follow.go; tests in run_test.go.
5. <a id="source-5"></a> [The verdict](../../cmd/yoloctl/presenter_run.go#L774) — `verdictRunTarget`, `observeRunTargets`, `runControllerRunTarget`; `runObservation` in presenter_observe.go.
6. <a id="source-6"></a> [Request](../../internal/termio/tabrequest.go#L129) — `ValidatePresent`, `PresentRequestFits`.
7. <a id="source-7"></a> [TUI](../../internal/tui/present.go#L51) — `handlePresentRequest`, `startPaneWith`; `viewActionForPane` in reattach.go; tests in present_test.go.
8. <a id="source-8"></a> [Views](../../internal/chatui/model.go#L1915) — `runChipIn`, the run action; Follow's `activateChipAt` and release check; tests in internal/chatui/run_test.go and internal/followview/run_test.go.
9. <a id="source-9"></a> [CLI](../../cmd/yoloctl/presenter_run.go#L69) — `claimPresent`, `checkPresentedCommand`, `presentRequest`, `admitPresentedRequest`; `Request.Present`, `Authorize` in internal/controller/protocol.go.
10. <a id="source-10"></a> [Exec under the lock](../../cmd/yoloctl/space_operation.go#L310) — `validatePresentedBox`, `presentedExecRefusal`; tests in presenter_run_test.go.
