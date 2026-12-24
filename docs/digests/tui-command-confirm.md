# ⚠ Confirm chips for ```yoloctl command cards

Verification: `699563179cbcd37615f2702b94282abbe4a3a39a` and accompanying changes; re-read cited symbols when changing behavior.

[FACT] Beside ▶ Run (the Run chips digest), a card offers
**⚠ Confirm** for `box destroy BOX` (flags `--space`, `--force`/`-f`,
`--keep-manifest`), `box recreate BOX` (`--space`, `--force`/`-f`,
`--clear-cache`, `--no-attach`), `box cache clear BOX` (`--space`), and
`box exec` on a running privileged box or the space's chat server, a `box
start` or `box restart` (`--space`) that launches a stopped privileged box,
and `box start` or `box restart` of the chat server, which the tab may then
attach to. The flags
are kept as written. A stopped or unverified exec target stays Copy: liveness
first, then the classifier's own mode, whatever privileged or server signals. The line names the card's pane's space, or another
space (asked first: the host commands and other spaces digest, with `space
list`, `box list --all-spaces`, `space stop` and `box cp`). Named reads and
lifecycle lines can use a box name when the declaration has no ID.
Other box lines need a declaration ID. [1](#source-1)

[FACT] The chip reads `⚠ Confirm · dev/review · 4f2a91c0`. It carries the
losses the popup names, made from the box's facts in `box.run-target`:
- destroy: the container and its runtime, always the separate cache and the
  persistent data folders, the declaration and chat membership unless
  `--keep-manifest`, and a VM-local /workdir with `--force`;
- recreate: the files outside the binds and the running sessions, the cache
  with `--clear-cache`, and the launch of a box declared privileged, unless it
  continues a running verified launch on the current endpoint protocol;
- cache clear: the cache;
- exec: privileged (access to root in the space VM) and the chat server, each
  kept apart;
- start, restart: a privileged box is launched with the host's authority: a
  stopped one (classified as its container was created, whatever its
  declaration says now) or a running one that is not a verified launch on the
  current endpoint protocol. Restarting a verified current launch is one click.
  Start and restart of the chat server name it and that the tab may attach
  to it; its stop is one click.

[1](#source-1) [2](#source-2)

[FACT] A click asks the host TUI, which decides the line and class again and
opens a popup under the clicked cell, or above it when only that side has room
for all of it. Without a click (keyboard) or room on either side it opens at
its pane's top left; when that pane is too small or off screen, centered over
the tab area. The pane keeps its focus. The popup shows the command, the box
and each loss, wrapped at spaces. Cancel is selected. A click on a painted
button does what Enter on it does; no other press does anything or reaches the
pane below. For half a second after opening a button takes no click, because a
double click on the chip could land on it. A tab that opens meanwhile opens
behind the popup and gets the focus when it closes. Link and download prompts
do the same, at the top of the window; only one prompt is open at a time.
Esc, the header ✕, Enter on Cancel and a held key run nothing. ↑/↓, PgUp/PgDn
and the wheel scroll a clipped body, which ends in "↓ more". The buttons stay
whole, on one row or two. Where the body or a whole button cannot show, the
popup says to make the window larger and Run as me cannot be chosen. **Run as
me** opens the tab once with the person's host authority, if the view that
asked is still open. An unforced recreate still asks its question.
The popup closes, so the person decides again:
- when the view session ends;
- on a withdrawal from that session for that click's count.

The view numbers a click when it accepts it and keeps every Confirm click
until it withdraws it. It binds the withdrawal to that click, and one writer
sends them in claim order. When two clicks reach the host before its first
popup, the host keeps the first and refuses the second; the first is still
withdrawn by its own count. Chat withdraws when the clicked card (message,
display line, chip) changes. Follow withdraws on any change to the file's
bytes (its read's hash, line endings included) or to the card's target; a
reflow of the same bytes keeps the popup, and the person clicks again after an
edit.
[3](#source-3) [4](#source-4)

[FACT] The controller caps only a Run to the box operator rules; an operator
stays under them whatever it sends. For a Confirm it refuses another line or
class at admission. Under the native lock, before the first effect, it reads
the box again. It checks any bound declaration ID, and for exec a running,
verified runtime. The losses made again from the command's own flags must
equal the confirmed ones. Otherwise nothing is run or removed, and the
refusal says what changed, for example a /workdir now VM-local.
[5](#source-5) [6](#source-6)

## Sources

1. <a id="source-1"></a> [The table](../../cmd/yoloctl/presenter_run.go#L125) — `runLines`, `presentWarning` (L326), `classFits` (L503); `presenterRun.card` in presenter_observe.go; tests in presenter_confirm_test.go.
2. <a id="source-2"></a> [Facts](../../cmd/yoloctl/presenter_run.go#L744) — `runTarget`, `verdictRunTarget`.
3. <a id="source-3"></a> [Popup](../../internal/tui/present.go#L222) — `openPresentConfirm`, `presentLosses`, `presentKey`, `decidePresent`, `presentClick`, `presentOverlay`, `withdrawPresent`, `wrapWords`; `lastPress` in mouse.go and tui.go; `syncFocus` in frames.go; `ValidateWithdraw` in internal/termio/tabrequest.go; tests in present_confirm_test.go, present_confirm_mouse_test.go, present_confirm_place_test.go and present_confirm_review*_test.go.
4. <a id="source-4"></a> [Withdrawal](../../internal/chatui/model.go#L1942) — chat `runChipIn`, `syncConfirm`; Follow `activateChipAt`, `sameChip`, `syncConfirm` in internal/followview/links.go; cmd/yoloctl presenter_observe.go `presenterRun.claim`, `claimWithdraw`, `writeLoop`; tests in run_confirm_test.go and run_confirm_review*_test.go (both views), presenter_confirm*_test.go.
5. <a id="source-5"></a> [Authority](../../internal/controller/protocol.go#L74) — `Present`, `PresentConfirm`, `Authorize`.
6. <a id="source-6"></a> [Under the lock](../../cmd/yoloctl/presenter_run.go#L910) — `validatePresentedBox`, `presentedConfirmRefusal`, the hook in space_operation.go.
