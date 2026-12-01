# Box lifecycle and read chips for ```yoloctl command cards

Verification: `aeea636b71a6d8b46a832f401110621367f5b523` and accompanying changes; re-read cited symbols when changing behavior.

[FACT] Beside `box list` and `box exec` (the [Run chips](tui-command-run.md)
digest), a card offers a chip for `box start BOX`, `box stop BOX` and
`box restart BOX` (flag `--space` only) and for the named reads: `box logs
BOX` (`--follow`), `box show BOX`, `box inspect BOX` and `box session BOX`
(`--json`), and `box diff BOX`, each with `--space`. Start, stop and restart
need the box's declaration ID; a named read runs by name, also for a
declared box that has none yet (it never joined chat). Any other flag keeps
Copy. [1](#source-1)

[FACT] The class comes from the box's verdict in `box.run-target`. **▶ Run**:
- every named read, on a stopped, privileged or chat-server box too;
- start, stop and restart of an ordinary box, stopped or running;
- stop of a privileged box and of the chat server;
- restart of a running privileged box that is a verified privileged launch on
  the current endpoint protocol (`Continuable`), as an operator may.

**⚠ Confirm** ([Confirm chips](tui-command-confirm.md)) for a start or restart
that launches a privileged box any other way (`privileged-start`), and for
the chat server's start or restart, which the tab may then attach to
(`chat-server-lifecycle`). A stopped container is classified as it was
created, so one built privileged still asks first after its declaration
became ordinary. A start or restart of a runtime the classifier cannot name
stays Copy; a stop does not. [1](#source-1) [2](#source-2) [3](#source-3)

[FACT] In the worker, start, stop and restart are checked at the same
under-lock hook as destroy. The declaration ID must be the chip's, and a
one-click line that would now launch a privileged box or reach the chat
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

## Sources

1. <a id="source-1"></a> [The lines](../../cmd/yoloctl/presenter_run.go#L224) — `readLines`, `lifecycleLines`, `runLines`, `confirmTokens`, `presentWarning`; `presenterRun.card` in presenter_observe.go; tests in presenter_lifecycle_test.go and presenter_read_test.go.
2. <a id="source-2"></a> [The verdict](../../cmd/yoloctl/presenter_run.go#L767) — `verdictRunTarget` (`Continuable`, a stopped container classified); `currentPrivilegedLaunch` in privileged_operator.go.
3. <a id="source-3"></a> [Popup words](../../internal/tui/present.go#L176) — `presentLosses` for `privileged-start` and `chat-server-lifecycle`.
4. <a id="source-4"></a> [Worker checks](../../cmd/yoloctl/presenter_run.go#L958) — `presentedRunRefusal`, `checkPresentedBox`, `presentedBesideSteps`; the hook and the busy stop path in space_operation.go; review fixtures in presenter_review_stop_test.go.
5. <a id="source-5"></a> [Launch authority](../../cmd/yoloctl/privileged_operator.go#L186) — `hostLaunchAuthority`, `presentedOneClick`, `guardPrivilegedLaunch`, `authorizePrivilegedRestart`.
6. <a id="source-6"></a> [No recreate offer](../../cmd/yoloctl/recreate_offer.go#L37) — `recreateOfferInteractive`; PTY fixtures in presenter_review_recreate_test.go and presenter_review_lifecycle_test.go.
7. <a id="source-7"></a> [Reads](../../cmd/yoloctl/presenter_run.go#L157) — the named reads in `runLines` and `readLines`; no presented-read wrapper in space_operation.go; tests in presenter_read_test.go.
