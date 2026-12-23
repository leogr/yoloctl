# Recipe runs: screen steps

Verification: `22e67f2836b5e31c807bbbcb8676d50afa8a777a` and accompanying changes; an unmet look before a
repeat's `until` verified on `f57e5f5bfc8200dfc4e7ca47de8cd9916abcdb60` and accompanying changes.
Claude weekly-only panels and attachment deadlines verified on `467dcc9ed312e890e479753feb6a4430952f3105`
and accompanying changes. Clipped Codex status replies verified on `db7ddbed`
and accompanying changes. Compact and Pi attachment verified on `6c8d77b2`
and accompanying changes. Profile adapters verified at `df91933d7` and accompanying changes.
Tracked launch and first-prompt attachment verified on `129dbf7a0104b60457e517f6a36b4a32376b0ba4` and accompanying changes.
Listener status admission verified on `12fbbfb1a1c00b7a924d75ca628ddcb809c9eb64` and accompanying changes.
Post-submit bordered echoes verified on `dbe3cb27ecc8ff07220e1380205b743f57061416` and accompanying changes.
One-input Codex quota verified on `ce84dbee72fc9441110b929d9a986eb0799dfb05` and accompanying changes.
Standalone arming and holder-scoped source references verified at `821761474` and accompanying changes.
New-session attachment verified at `b2a4c8191` and accompanying changes.
Pi overrides verified on tree `96889a684e8d` and accompanying changes.
[new-session](recipe-new-session.md) first attaches through
this path. Its box restart then replaces the runtime before attaching to
the new exact holder.
Commands and box metadata are in the recipe runs digest; the format and
check in [recipes](recipes.md).
Updated worker and controller anchors checked at `eb2f9469`. Built-in panel closes and working prompts verified at `0d06ccf4` and accompanying changes.
Cursor hints verified on `ae8cc5a25cbb4c6aad6f2b65d8fe262377f48326` and accompanying changes.

[FACT] A run that can reach a screen step needs the box's running session
before its first step. These steps include `wait`, `key`, `type`, `submit`,
screen reads, screen tests and the built-in session restart. The precheck
matches `box.agent` to the profile name and `box.adapter` to the adapter.
The same rule applies to `if` and `repeat.until`. A match on entry skips
the body and `else`. If the test cannot match, only a round that finishes
can reach `else`, and without `else` exhaustion stops the run. Steps after
a stop on every path need no screen.
Ordinary tracked recipes use the inventory's
generation and matching running holder, including on an ID-less declaration.
Pi's untracked attachment requires its declaration ID and holder. Inventory
and attach use the verified holder's unmanaged mode even when the box saves
`keep` or `new`. Only holders without a reported mode use the older
conversation check. [3](#source-3) [28](#source-28)
Built-in `new-session` checks the declaration ID before attaching. It can
also use a verified unmanaged launch on Claude, Codex, agy or Pi.
Missing proof leaves the session untouched and points to session inspection
or the more specific remedy. For ordinary screen recipes a stopped session
(`none`, `exited`, `lost`) is `no_running_session` with `box attach` as
its remedy. Untracked or unreadable sessions are `unconfirmed`. An
agentless box with no session is `unsupported`. An exec-only recipe
runs without a terminal attachment. [1](#source-1) [2](#source-2)

[FACT] The run attaches through the ordinary `box.attach` operation with box
use, naming that launch's generation and holder and no chat identity. The
attach guard takes one rule: all three chat identities, as the chat's
[exact attachment](exact-session-attach.md); none of them, the generation and
holder together and no start consent, the exact session only. Untracked Pi uses its
declaration ID and holder with no chat identities or start consent.
An unmanaged `new-session` source additionally supplies a launch selector,
checked again against the resolved holder at attachment and before stop. The
native lock, operator re-check, effect checkpoint and the holder's own
check still apply. A session that changed is
refused in plain words, and the worker marks that outcome record with
`exact_session_refusal=session_changed`; the holder's own refusal is the typed
`session.IsSessionChanged`. Only those two make `no_running_session`; any
other attach failure keeps its own reason, and nothing is retried. A run from
an operator box drives another box's session through that same admitted
operation. [3](#source-3) [4](#source-4) [5](#source-5)

[FACT] Every screen step takes a fresh full frame, waiting while the session
holds its output. The frame's screen is the first match in order (`${screen}`),
and each guard is tested on it: those without `while` always, `while: key`
before a key, `while: wait` during waits; the first that holds ends the run
with its stop. `peer_input` is yes once the session's peer revision moves
from the run's first frame. A redraw, the run's own input and a peer packet
containing only complete focus reports leave that revision unchanged.
A `wait` loops on box use waits (each at most 30
s) until a named screen shows. `within` includes its first look and any
held frame. The caller's deadline or cancellation also governs attachment,
request writes, replies and detach. Unattended screen waits without a deadline
get a two-minute fail-safe per wait. An unmet look ends the run `unconfirmed`
unless an `if` or `until` follows; an unmet `gone` always does. Late replies to
an expired step are skipped by request ID. A partly written request ends the
attachment. [5](#source-5) [6](#source-6) [10](#source-10)

[FACT] A screen set's `cursor_hint` applies to live frames and saved full frames
from `box use`. A held or truncated view, a hidden cursor, absent or mixed style,
and a suffix that fills the row or wraps keep the original `cursor_row` match.
For a qualified hint, the predicate sees the text strictly before the cursor,
including any editable text. The visible row remains available to other
predicates and to exact echo and Enter checks. [18](#source-18) [19](#source-19) [20](#source-20) [21](#source-21)

[FACT] `key` and `type` need their `on` screen (else `unexpected_screen`);
Enter on a prompt or free screen is only `submit`. `type` needs a `free`
screen, takes no line breaks, and sends nothing if the text would wrap past
the row; it then waits, under the caller's deadline, until the cursor row
shows the row before the cursor plus the text, compared without trailing
spaces (box use sends rows without them) and with the cursor exactly after
the text (whole graphemes, so a final space, accent or joined emoji
counts), on a row that may not be cut and a frame the session does not
hold; otherwise `partial` (`text=queued enter=not_sent`),
also as soon as someone else's input arrives. The proof keeps the peer
revision from before typing: while the prompt shows exactly that text and
no one else has typed since, a `person` prompt screen counts as `own_draft`,
also for its echo while it is being typed. A bordered composer can move during
typing if both adjacent rows match and the viewport dimensions stay the same.
`submit` sends Enter once after a fresh look confirms the draft on its saved
row. After Enter, an exact echo in the bordered composer can move under the
same border, viewport, cursor column and peer checks. An unbordered echo
requires its original row. Held frames do not count, and the first fresh
mismatch retires the echo for this submission. A pending echo counts as the
run’s draft for prompt guards. Enter still needs the unsubmitted proof.
A `new_block` read waits on fresh frames, under the caller's deadline, for a
new reply below its command echo. An optional
`clipped_prefix` describes ordered body rows when the title has scrolled
off. That path requires the exact submitted command's draft to clear, a
new frame with unchanged dimensions and peer input, and one matching body.
`standalone` uses the same cleared draft and unchanged complete viewport.
It requires one additional occurrence of a matching result line compared with
both before typing and before Enter. Moving an existing line does not count.
Both paths reject reply text already seen, including a matching cut block,
before typing or before Enter. An unseen reply is
`unconfirmed`. A lost input reply is `delivery_unknown` and is never
resent. A zero-byte request or explicit refusal means no input was sent
(text: `unsupported`, Enter: `partial` with the text still queued). Text
with a control character is refused before typing. `sent` lists what went
and marks uncertain entries. [6](#source-6) [7](#source-7)

[FACT] The built-in `quota` on Codex sends its literal `/status` `type` and
the plain `submit` after it as one input, after the same look, guards,
empty-prompt and fit checks as `type`; a draft on entry, even `/status`, gets
none. Its attachment uses box use's private recipe input, where each request
is one holder packet. A refusal sends neither part; a lost reply is
`delivery_unknown` for `/status and Enter` and is never resent. `sent` lists
`text` and `enter` together. The reply wait needs no echo. Until the first
whole echo, the unchanged free prompt or a beginning of the echo with the
same peer revision is the run's own. That first whole echo joins the frames
whose reply text is old. A free prompt after a partial echo, or any other
screen, ends it, and a clipped reply never counts beside a partial echo. A
copy of the recipe keeps the separate typed-echo checks. [25](#source-25) [26](#source-26)

[FACT] Tests cover the guard rule table, the marked refusal through a real
controller server and client, the session precheck, the stream client's
replies, and each rule above on a scripted Claude and Codex prompt, also
in recipes without guards; the scripted terminal sends rows as box use does.
The built-in `quota` reads Claude's Usage panel before closing it once
with Escape, including when it was open on entry or only weekly usage was
shown. Missing fields are `unavailable`. It waits for a new Codex `/status`
output block through its `Weekly limit:` row, including a qualified clipped
block. A Session status panel alone does not establish a quota reply.
[8](#source-8) [9](#source-9) [11](#source-11) [12](#source-12)

[FACT] The built-ins close a recognized informational panel that obstructs
the pending step with one Escape and wait for it to disappear. A requested
read uses its panel first. Peer input and decision guards take precedence,
and a lost key receipt stops further input. An uncertain close during
typing remains in the input record before the withheld Enter. Claude's Settings strip and
Codex's Session status views have close matchers. A startup interrupt
hint or an unrecognized screen cannot authorize a close.
[17](#source-17)

[FACT] `compact` waits for idle before its one `/compact`, even when work
begins after typing. It refreshes native foreground evidence where used
and rechecks the exact draft before Enter, including when Pi's working
border replaces the idle border. Codex can send each read-only
`/status` on an empty working composer, including the bare bordered
form. It waits for Session status,
moves Left to Session, reads the full ID and closes the panel. The IDs
before and after compaction must agree. A recognized layout with clipped
controls can be closed without guessing the tab key. The stop result reports recovery for the status phase. [16](#source-16) [17](#source-17)
`read: {conversation: compacted}` waits for native completion dated after
the read before Enter, even if an earlier report arrives late. When both
`conversation: compacted` and `new_block` are present, the read can also
capture a verified terminal failure while waiting for the native event.
Other branches read a fresh native completion line. The final
`read: {conversation: unchanged}` checks the same holder and foreground
again after the idle prompt. agy also uses its reported activity state.
An ambiguous result is `unconfirmed`. Qualified native no-op, cancellation
or error replies produce `no_change`, `cancelled` or `command_failed`.
[13](#source-13) [14](#source-14) [15](#source-15)

[FACT] Built-in `arm-chat-listener` keeps an existing holder. Before
typing and at Enter it checks the named client, unchanged foreground and
owned composer. A registration that disappears before verification leaves
the listener unconfirmed and blocks another kickoff in the same run. agy's
established foreground must also report idle. A status read counts only with
one identity header and exactly one well-formed delivery, waiter and consumer
row. AIRC's failed reply for a client with no saved state counts as stopped.
A valid pending ID does not stop a `space` subscriber. A native wait or
named client still stops on it.
Codex opens and closes its own status panel to confirm the thread, and
leaves a panel that was already open with its owner. After one listener
submission the evidence wait rechecks the registration even without a
redraw. [22](#source-22) [23](#source-23) [24](#source-24) [27](#source-27)

## Sources

1. <a id="source-1"></a> [Precheck](../../cmd/yoloctl/recipe_run.go#L269) — `recipeSessionPrecheck`, `recipeAttachResult`, `recipeBoxLaunch` and `verifiedRecipeLaunch`. The ID remedies are in stop_remedy.go.
2. <a id="source-2"></a> [Reach](../../internal/recipe/terminal.go#L911-L969) — `NeedsScreen` and `stepsNeedScreen`. The caller passes both names in cmd/yoloctl/recipe_run.go (L177). Verified on tree `9c63706a5a21` and accompanying changes.
3. <a id="source-3"></a> [Guard](../../cmd/yoloctl/chat_attach.go#L143-L308) — `validateChatAttachCommand`, `validateRecipeExistingAttach`, `existingPiRecipeLaunch`. Inventory uses `recipeBoxLaunch` in recipe_run.go L493–499. Restart uses `checkNewSessionRestartTarget` in recipe_new_session_restart.go L53.
4. <a id="source-4"></a> [Worker outcome](../../cmd/yoloctl/controller_internal.go#L756-L779) — `finishMissingBoxWorker`; agentbox.go maps a gone holder.
5. <a id="source-5"></a> [Stream client](../../cmd/yoloctl/recipe_terminal.go#L93) — `startBoxUseTerminal`, `boxUseTerminal` (`SubmitStatus`), `refusalRecords`; `boxUseLogSink` and `boxUseRecipeInputKey` in box_use.go; `IsSessionChanged` in internal/session/view.go.
6. <a id="source-6"></a> [Screen steps](../../internal/recipe/terminal.go#L133) — `look`, `observe`, `screenCond`, `wait`, `checkUnmetWait`, `key`, `readScreen`.
7. <a id="source-7"></a> [Draft and echo classification](../../internal/recipe/terminal.go#L245-L346) — `ownDraft`, `shownOn`, `echoOn`, `freshDraft`, `typeText`, `submit` and `cellPrefix`.
8. <a id="source-8"></a> [Engine tests](../../internal/recipe/terminal_test.go#L166) — the scripted prompt cases.
9. <a id="source-9"></a> [Command tests](../../cmd/yoloctl/recipe_attach_test.go#L104) — guard table, refusal, precheck; recipe_terminal_test.go.
10. <a id="source-10"></a> [Quota focus regression](../../internal/session/holder_quota_test.go#L110) — the holder, private recipe view and relay, with the view stream split into bytes, process saved Codex frames with focus and peer input; `TestQuotaCutFrameQueuesNothing`.
11. <a id="source-11"></a> [Claude screen definitions](../../internal/recipe/builtin/screens/claude.yaml#L3-L9) — read and close steps in `internal/recipe/builtin/quota.yaml`; recorded panel test `TestQuotaOnClaudeWeeklyOnlyPanel`.
12. <a id="source-12"></a> [Reply matching](../../internal/recipe/screen.go#L402) — `NewReply`, `standaloneReply`, `clippedReply`.
13. <a id="source-13"></a> [Compact](../../internal/recipe/builtin/compact.yaml#L41) — per-agent evidence, inputs and outcomes.
14. <a id="source-14"></a> [Conversation reads](../../internal/recipe/conversation.go#L100) — `readConversation`.
15. <a id="source-15"></a> [Holder-scoped evidence](../../cmd/yoloctl/recipe_run.go#L502-L515) — `readRecipeConversation`.
16. <a id="source-16"></a> [Status recovery](../../internal/recipe/stop_remedy.go#L51) — `setStatusWaitRemedy`, `setBusyStatusDraftRemedy` and `statusReadPhase`.

17. <a id="source-17"></a> [Built-in inputs and panels](../../internal/recipe/builtin_terminal.go#L77) — `noteUnsent`, `prepareScreen`, `closePanel`, `waitReached`, `awaitInput`.
18. <a id="source-18"></a> [Cursor hint](../../internal/recipe/cursor_hint.go#L41-L81) — live qualification and fallback.
19. <a id="source-19"></a> [Screen matching](../../internal/recipe/screen.go#L143-L217) — raw lines and `cursor_row` predicate.
20. <a id="source-20"></a> [Observation frames](../../internal/recipe/frames.go#L15-L55) — live and saved full frames.
21. <a id="source-21"></a> [Startup replay and prompt tests](../../internal/recipe/cursor_hint_test.go#L14) — raw reads, qualified suggestions and echo proof.
22. <a id="source-22"></a> [Listener guards](../../internal/recipe/arm_chat_listener.go#L180-L305) — `armListenerEvidence` and `checkArmInput`: status and native activity at capture and both input boundaries.
23. <a id="source-23"></a> [Panels](../../internal/recipe/builtin_terminal.go#L86-L109) — an existing panel stays with its owner.
24. <a id="source-24"></a> [Listener evidence rechecks](../../internal/recipe/new_session.go#L340-L362) — `waitListenerEvidence`.
25. <a id="source-25"></a> [One-input status](../../internal/recipe/terminal.go#L647-L730) — `submitStatus`, `prepareTyping`; `partialOn` and `followPending` at L279-L319; `OneInputStatus`, `StatusSubmitter` and `oneInputStatusPair` in builtin_terminal.go#L17-L42; dispatch in run.go#L284.
26. <a id="source-26"></a> [One-input tests](../../internal/recipe/quota_one_input_test.go#L48) — redraw orders, clipped reply, stops, cancellation, a panel alone and a copy; `TestRecipeAttachmentSubmitsStatusOnItsView` in cmd/yoloctl/recipe_terminal_test.go.
27. <a id="source-27"></a> [Status parser](../../cmd/yoloctl/recipe_new_session.go#L350-L483) — `parseNewSessionStatus`, `parseAIRCStatusHeader`, `aircIdentityHeader`, `parseAIRCDelivery` and `parseNewSessionConsumer`. `readNamedRecipeStatus` (L298–310) reads the failed reply.
28. <a id="source-28"></a> [Pi override](../../cmd/yoloctl/session_override_integration_test.go#L17-L90) — `TestPiRecipesUseUnmanagedLaunchOverride` checks the inventory response and worker guard.
