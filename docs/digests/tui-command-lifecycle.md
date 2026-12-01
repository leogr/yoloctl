# Box lifecycle and read chips for ```yoloctl command cards

Verification: `aeea636b71a6d8b46a832f401110621367f5b523` and accompanying changes; re-read cited symbols when changing behavior.

[FACT] Beside `box list` and `box exec` (the [Run chips](tui-command-run.md)
digest), a card offers a chip for `box start BOX`, `box stop BOX` and
`box restart BOX` (flag `--space` only) and for the read `box logs BOX`
(`--space`, `--follow`). The box needs a declaration ID; any other flag
keeps Copy. `box show`, `box inspect` and `box session` (each answers from
several lookups by name) and `box diff` (which takes the box lock) stay Copy.
[1](#source-1)

[FACT] The class comes from the box's verdict in `box.run-target`. **▶ Run**:
- `box logs`, on a stopped, privileged or chat-server box too;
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

[FACT] `box logs` takes no lock. A chip's logs first checks the box twice to
the same declaration and container, then streams that container by its ID
for the stream's lifetime, never a same-name replacement; a box without a
container refuses. [7](#source-7)

## Sources

1. <a id="source-1"></a> [The lines](../../cmd/yoloctl/presenter_run.go#L220) — `readLines`, `lifecycleLines`, `runLines`, `confirmTokens`, `presentWarning`; `presenterRun.card` in presenter_observe.go; tests in presenter_lifecycle_test.go and presenter_read_test.go.
2. <a id="source-2"></a> [The verdict](../../cmd/yoloctl/presenter_run.go#L760) — `verdictRunTarget` (`Continuable`, a stopped container classified); `currentPrivilegedLaunch` in privileged_operator.go.
3. <a id="source-3"></a> [Popup words](../../internal/tui/present.go#L163) — `presentLosses` for `privileged-start` and `chat-server-lifecycle`.
4. <a id="source-4"></a> [Worker checks](../../cmd/yoloctl/presenter_run.go#L976) — `presentedRunRefusal`, `checkPresentedBox`, `presentedBesideSteps`; the hook and the busy stop path in space_operation.go; review fixtures in presenter_review_stop_test.go.
5. <a id="source-5"></a> [Launch authority](../../cmd/yoloctl/privileged_operator.go#L186) — `hostLaunchAuthority`, `presentedOneClick`, `guardPrivilegedLaunch`, `authorizePrivilegedRestart`.
6. <a id="source-6"></a> [No recreate offer](../../cmd/yoloctl/recreate_offer.go#L37) — `recreateOfferInteractive`; PTY fixtures in presenter_review_recreate_test.go and presenter_review_lifecycle_test.go.
7. <a id="source-7"></a> [Logs](../../cmd/yoloctl/presenter_run.go#L878) — `runPresentedRead`, `checkPresentedSettled`, `presentedContainer`; `runBoxLogs` in box_missing.go; tests in presenter_read_test.go.
