# Recipe runs: screen steps

Verification: `22e67f2836b5e31c807bbbcb8676d50afa8a777a` and accompanying changes; an unmet look before a
repeat's `until` verified on `f57e5f5bfc8200dfc4e7ca47de8cd9916abcdb60` and accompanying changes.
Claude weekly-only panels and attachment deadlines verified on `467dcc9ed312e890e479753feb6a4430952f3105`
and accompanying changes. Clipped Codex status replies verified on `db7ddbed`
and accompanying changes. Compact and Pi attachment verified on `6c8d77b2`
and accompanying changes.
Tracked launch and first-prompt attachment verified on `129dbf7a0104b60457e517f6a36b4a32376b0ba4` and accompanying changes.
[new-session](recipe-new-session.md) first attaches through
this path. Its box restart branch then replaces the runtime before attaching to
the new exact holder.
Commands and box metadata are in the recipe runs digest; the format and
check in [recipes](recipes.md).
Updated worker and controller anchors checked at `eb2f9469` and accompanying changes.

[FACT] A run whose path for the box's agent can reach a screen step (`wait`,
`key`, `type`, `submit`, a screen `read` or a screen test; an `if` on
`box.agent` follows only that agent's branch, and nothing after a stop on
every path counts; a repeat's `else` counts only when a round can finish and
an `until` decides) needs the box's running
session before its first step. Ordinary tracked recipes use the inventory's
generation and matching running holder, including on an ID-less declaration.
Pi's untracked attachment requires its declaration ID and holder.
Built-in `new-session` checks the declaration ID before attaching.
For those two missing-ID refusals, the output points to host `box attach`
and the manual action in the agent. A confirmed stopped session
(`none`, `exited`, `lost`) is `no_running_session` with `box attach` as
its remedy. Untracked or unreadable sessions are `unconfirmed`. An
agentless box with no session is `unsupported`. An exec-only recipe
runs without a terminal attachment. [1](#source-1) [2](#source-2)

[FACT] The run attaches through the ordinary `box.attach` operation with box
use, naming that launch's generation and holder and no chat identity. The
attach guard takes one rule: all three chat identities, as the chat's
[exact attachment](exact-session-attach.md); none of them, the generation and
holder together and no start consent, the exact session only. Untracked Pi uses its
declaration ID and holder with no chat identities or start consent. The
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
`submit` sends Enter once, only
then; the prompt still showing exactly that text is the run's own until a frame no longer shows it. A `new_block` read waits on fresh frames, under the
caller's deadline for a new reply below its command echo. An optional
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

[FACT] Tests cover the guard rule table, the marked refusal through a real
controller server and client, the session precheck, the stream client's
replies, and each rule above on a scripted Claude and Codex prompt, also
in recipes without guards; the scripted terminal sends rows as box use does.
The built-in `quota` reads Claude's `/usage` with a session or all-model
weekly section. Missing fields are `unavailable`. It leaves an already-open
usage panel in place and presses Escape once for a panel it opened. It waits
for Codex's `/status` through its `Weekly limit:` row, including a clipped
card with the Model, Directory, Permissions and Agents.md rows in order.
Tests replay full and clipped Codex cards and Claude panels with or without
the session section. [8](#source-8) [9](#source-9) [11](#source-11) [12](#source-12)

[FACT] `compact` waits for an empty prompt and captures the foreground
conversation before submitting bare `/compact` once. The native-read branches
refresh that identity again before Enter. Codex opens the read-only
`/status` panel on either side of `/compact`, moves Left to its Session tab,
reads the full ID within the panel, and closes with Escape even if no valid
ID appears on one line. The two IDs must match. Compact recognizes Codex's
bordered composer when it moves during typing. Enter still requires the
exact draft and unchanged peer input. The panel matcher accepts
the stock long and compact legends when they show Left and Escape, including
the tab strip that hides an off-screen tab. If it recognizes the panel
without those controls, it directs the operator to close it and widen the
view if the legend is clipped.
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

## Sources

1. <a id="source-1"></a> [Precheck](../../cmd/yoloctl/recipe_run.go#L211) — `recipeSessionPrecheck`, `recipeAttachResult`, `recipeBoxLaunch` at L369 and `verifiedRecipeLaunch` at L356. The ID remedies are in stop_remedy.go.
2. <a id="source-2"></a> [Reach](../../internal/recipe/terminal.go#L695) — `NeedsScreen`.
3. <a id="source-3"></a> [Guard](../../cmd/yoloctl/chat_attach.go#L143) — `validateChatAttachCommand`, `existingPiRecipeLaunch`.
4. <a id="source-4"></a> [Worker outcome](../../cmd/yoloctl/controller_internal.go#L723) — `finishMissingBoxWorker`; agentbox.go maps a gone holder.
5. <a id="source-5"></a> [Stream client](../../cmd/yoloctl/recipe_terminal.go#L90) — `startBoxUseTerminal`, `boxUseTerminal`, `refusalRecords`; `boxUseLogSink` in box_use.go; `IsSessionChanged` in internal/session/view.go.
6. <a id="source-6"></a> [Screen steps](../../internal/recipe/terminal.go#L124) — `look`, `observe`, `screenCond`, `wait`, `checkUnmetWait`, `key`, `readScreen`.
7. <a id="source-7"></a> [Typing](../../internal/recipe/terminal.go#L443) — `typeText`, `submit`, `ownDraft`, `cellPrefix`.
8. <a id="source-8"></a> [Engine tests](../../internal/recipe/terminal_test.go#L150) — the scripted prompt cases.
9. <a id="source-9"></a> [Command tests](../../cmd/yoloctl/recipe_attach_test.go#L103) — guard table, refusal, precheck; recipe_terminal_test.go.
10. <a id="source-10"></a> [Quota focus regression](../../internal/session/holder_quota_test.go#L19) — the holder, structured stream and recipe process saved Codex frames with focus and peer input.
11. <a id="source-11"></a> [Claude screen definitions](../../internal/recipe/builtin/screens/claude.yaml#L3-L9) — read and close steps in `internal/recipe/builtin/quota.yaml`; recorded panel test `TestQuotaOnClaudeWeeklyOnlyPanel`.
12. <a id="source-12"></a> [Reply matching](../../internal/recipe/screen.go#L382) — `NewReply`, `standaloneReply`, `clippedReply`.
13. <a id="source-13"></a> [Compact](../../internal/recipe/builtin/compact.yaml#L41) — per-agent evidence, inputs and outcomes.
14. <a id="source-14"></a> [Conversation reads](../../internal/recipe/conversation.go#L43) — `readConversation`.
15. <a id="source-15"></a> [Holder-scoped evidence](../../cmd/yoloctl/recipe_run.go#L378) — `readRecipeConversation`.
