# Box lifecycle and read chips for ```yoloctl command cards

Verification: `aeea636b71a6d8b46a832f401110621367f5b523` and accompanying changes; re-read cited symbols when changing behavior. The `activity` run line re-read at `dd108cb94f3e1b02c179cc1cde1d66cddd6395ab` and accompanying changes. The reserved server name's wording re-read at `017926b0a` and accompanying changes.

[FACT] Beside `box list` and `box exec` (the [Run chips](tui-command-run.md)
digest), a card offers a chip for `box start BOX`, `box stop BOX` and
`box restart BOX` (flag `--space` only) and for the named reads: `box logs
BOX` (`--follow`), `box show BOX`, `box inspect BOX` and `box session BOX`
(`--json`), and `box diff BOX`, each with `--space`. A named read resolves
its box by name. Start, stop and restart also use the name for a declaration
without an ID. A lifecycle card that shows an ID binds that declaration.
Any other flag keeps Copy. [1](#source-1)

[FACT] The class comes from the box's verdict in `box.run-target`. **▶ Run**:
- every named read, on a stopped or privileged box and on the box at the chat
  room's reserved server name too;
- start, stop and restart of an ordinary box, stopped or running;
- stop of a privileged box and of the box at the reserved server name;
- restart of a running privileged box that is a verified privileged launch on
  the current endpoint protocol (`Continuable`), as an operator may.

**⚠ Confirm** ([Confirm chips](tui-command-confirm.md)) for a start or restart
that launches a privileged box any other way (`privileged-start`), and for
the start or restart of the box at the chat room's reserved server name,
which the tab may then attach to (`chat-server-lifecycle`). A stopped container is classified as it was
created, so one built privileged still asks first after its declaration
became ordinary. A start or restart of a runtime the classifier cannot name
stays Copy; a stop does not. [1](#source-1) [2](#source-2) [3](#source-3)

[FACT] In the worker, start, stop and restart are checked at the same
under-lock hook as destroy. The hook matches a declaration ID shown on the
chip, or resolves an ID-less lifecycle card by name. A one-click line that
would now launch a privileged box or reach the chat
server is refused ("now needs your confirmation first"). A one-click line is
also held to the operator's own launch rules whoever sends it: a restart
continues only the exact running privileged launch it observed, and any other
privileged launch is refused ("a one-click chip cannot start privileged
box…"). A confirmed line keeps the host's authority. [4](#source-4)
[5](#source-5)

[FACT] A stop beside a busy space takes no lock, as any stop. The check runs
first and reads the box twice: a declaration paired with a container that
replaced it between the reads stops nothing. The stop's selection must then
find the container that check read,
so a same-name replacement made in between is never stopped ("Nothing was
stopped"). The stop's final observation reports what the box shows then. A
chip's tab never offers a recreate (the offer a start or restart makes at a
terminal): that replacement is its own decision. [4](#source-4)
[6](#source-6)

[FACT] A chip's named read runs exactly as the typed command: it resolves the
box by name when it runs, with no check of its own beyond the disk and the
class at admission. A box replaced by name since the card was drawn was
replaced on purpose (the person's decision, 2026-12-02), and the typed line
would read the same one. [7](#source-7)

[FACT] The live views are one click too. `box attach BOX` (also the root
`attach BOX`, flag `--space` only) is ▶ Run on a running ordinary box with a
declaration ID; a stopped, privileged, chat-server or unverified box keeps
Copy, so the chip is offered only for a running box. `space view` (`--interval`,
`--no-motion`) gets its space written in as its argument, as `space stop`
does, and is ▶ Run on a running space. `activity SPACE --operation ID`, with
one valid ID and nothing else, is ▶ Run for the displayed space
([Activity lines](chat-activity-lines.md)). A line naming another space asks
first. The TUI opens either through the palette's own decision: into the
current tab's empty pane first, else an existing view of the line comes
forward (its "already open" status fades as typed), else a new tab. The
view is reopenable and kept by a saved layout like a typed one; only the
process the chip starts carries its binding. [8](#source-8) [9](#source-9)

[FACT] In the worker the attach is checked at the under-lock hook or, when
it joins a live holder without the lock, by the same double read as the busy
stop: it must still be the shown, running, ordinary box. After that check a
chip's attach behaves like the typed command, including starting a box that
stopped meanwhile (the coordinator's ruling under the person's decision of
2026-12-02). `space view` and `activity` refuse another space or disk before they open. Like every chip tab, the attach never
offers a recreate. [8](#source-8)

## Sources

1. <a id="source-1"></a> [The lines](../../cmd/yoloctl/presenter_run.go#L237) — `readLines`, `lifecycleLines`, `canPresentBoxByName`, `runLines`, `confirmTokens`, `presentWarning`; `presenterRun.card` in presenter_observe.go; tests in presenter_lifecycle_test.go and presenter_read_test.go.
2. <a id="source-2"></a> [The verdict](../../cmd/yoloctl/presenter_run.go#L778) — `verdictRunTarget` (`Continuable`, a stopped container classified); `currentPrivilegedLaunch` in privileged_operator.go.
3. <a id="source-3"></a> [Popup words](../../internal/tui/present.go#L187) — `presentLosses` for `privileged-start` and `chat-server-lifecycle`.
4. <a id="source-4"></a> [Worker checks](../../cmd/yoloctl/presenter_run.go#L1016) — `presentedRunRefusal`, `presentedBoxIdentityRefusal`, `checkPresentedBox`, `presentedBesideSteps`; the hook and the busy stop path in space_operation.go; review fixtures in presenter_review_stop_test.go.
5. <a id="source-5"></a> [Launch authority](../../cmd/yoloctl/privileged_operator.go#L186) — `hostLaunchAuthority`, `presentedOneClick`, `guardPrivilegedLaunch`, `authorizePrivilegedRestart`.
6. <a id="source-6"></a> [No recreate offer](../../cmd/yoloctl/recreate_offer.go#L36) — `recreateOfferInteractive`; PTY fixtures in presenter_review_recreate_test.go and presenter_review_lifecycle_test.go.
7. <a id="source-7"></a> [Reads](../../cmd/yoloctl/presenter_run.go#L158) — the named reads in `runLines` and `readLines`; no presented-read wrapper in space_operation.go; tests in presenter_read_test.go.
8. <a id="source-8"></a> [Live lines](../../cmd/yoloctl/presenter_run.go#L207) — `liveLines`, `checkPresentedFastAttach`, `presentedAttachRefusal`, `checkPresentedBox`; the pin in presenter_commands.go; the fast path in space_operation.go; the check in space_view.go; tests in presenter_live_test.go.
9. <a id="source-9"></a> [Opening](../../internal/tui/present.go#L144) — `runPresented`; `openTypedLive` (shared with `dispatch`), `nextPaneEnv` in tui.go; tests in present_live_test.go and present_review_live_test.go.
