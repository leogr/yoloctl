# Collaborative structured terminal frontend

Verification: `65dd264399a08fe8ba5971a9223ca3d8cc27177e` and accompanying changes.
Focus-only input verified on `aeea636b71a6d8b46a832f401110621367f5b523` and accompanying changes.

Cursor suffix rendition verified on `ae8cc5a25cbb4c6aad6f2b65d8fe262377f48326` and accompanying changes.
Private recipe input verified on `ce84dbee72fc9441110b929d9a986eb0799dfb05` and accompanying changes.

[FACT] `box attach --box-use` (also root `attach --box-use`) selects a frontend
mutually exclusive with `--passthrough`. It reuses controller-authorized attach,
ensure semantics and private managed views; command stdout/stderr stay
diagnostics. It requests no PTY, resize, measured colors, browser or clipboard. [1](#source-1)
[2](#source-2) [9](#source-9)

[FACT] `box use BOX ACTION` delegates to that public attach path and defaults
to `--no-autoupdate`. It validates finite local requests before attach,
preserves ready/session/client and response metadata, waits for each result,
stops on rejection and drains detach/receipt without replay. Batches allow 32
requests/256 KiB, unique IDs, no blank lines and an optional final detach.
Text/key validation reuses the frontend's checks. Regular stdin files, such as
larger Bash heredocs, cannot join epoll and are read directly; pipes and
terminals keep cancellable reads. A descriptor that `os.SameFile` matches
with the `os.DevNull` character device is read directly as EOF, whatever its
name; other devices stay cancellable. Finite empty input keeps its local error.
[2](#source-2) [14](#source-14) [15](#source-15) [18](#source-18) [19](#source-19)
Actions/keys/modifiers and box names complete through Cobra. Explicit stdin
forms open a palette tab. [14](#source-14) [17](#source-17)

[FACT] Finite waits without `since` use the last observation from this attachment
or emit a baseline screen first. Explicit batch `since` retains wire semantics;
revisions cannot be reused across attachments. Timeouts still return the current
screen. The overall deadline defaults to two minutes (1s–10m), including startup
but excluding the receipt drain after the frontend exits. That drain is detached
from the frontend's cancellation and has one two-minute fail-safe; its expiry is
an explicit unknown outcome that preserves per-action results, and the batch waits
for it without a bound of its own. [2](#source-2) [14](#source-14) [15](#source-15) [16](#source-16) [19](#source-19)

[FACT] The interface is JSON Lines over persistent stdin/stdout pipes. An initial
`ready` record identifies interface version 1, the session incarnation and this
attachment. Requests require `id` and `op`. IDs correlate replies; they do not
deduplicate actions. Unknown, duplicate, null and operation-inapplicable fields
are rejected. Request lines are bounded below 64 KiB. Operations run in input
order, including waits; EOF detaches after queued requests. [3](#source-3)

| Operation | Request fields and result |
|---|---|
| `screen` | Optional `since`; screen text, cursor, geometry, title, alternate-screen/hold state, revision and input activity. |
| `wait` | Optional `since`, `timeout_ms` (0–60000, default 30000) and `settle_ms` (0–1000, default 100). The screen is included on timeout, with `timed_out: true`. |
| `text` | `text`: 1–16384 UTF-8 bytes; inserts without appending Enter. |
| `key` | Native key name such as `enter`, `arrow_up`, `key_c`; optional `modifiers` array containing `shift`, `ctrl`, `alt`, `super`. |
| `history` | Optional `offset` back from the newest retained line (default 0) and `limit` 1–200 (default 100). Returns total/start/lines and truncation. |
| `detach` | Ends this attachment, preserving the session. |

[FACT] With the hidden exact-session chat guard flags, `box attach --box-use`
joins only the named running holder and never starts one (see
[exact-session attachment](exact-session-attach.md)).

[FACT] Screens contain at most the last 200 grid rows and 32 KiB of text,
with explicit truncation. History shares those bounds; the replica caps visible
history at 10000 lines without changing canonical retention.
Coordinates are zero-based; `start_row` is the first included row.
A matching `since` and last observation baseline return changed rows; stale
baselines, screen switches, resizes or truncation return a full bounded window.
Unchanged text, cursor and metadata keep the revision. Synchronized output
preserves the previous text until release and clears cursor suffix evidence.
A timeout or quiet screen does not establish semantic completion.
[3](#source-3) [4](#source-4)

[FACT] A screen may include `cursor_suffix_style` for uniform, unlinked cells
from the visible cursor through the last glyph on its row. The field includes
absolute row, start and exclusive end columns, pending wrap and exact style.
For example, `{"row":20,"start":2,"end":28,"pending_wrap":false,"style":{"faint":true}}`.
Styles omit default attributes and use `index:245` or `#808182` for explicit
colors. A style-only change advances the revision and wakes a wait. Each delta
replaces this field, and absence clears it. Final screens can carry it as well.
Transformation uses the same replica and visible grid as the plain screen.
[4](#source-4) [21](#source-21) [27](#source-27)

[FACT] Text rejects control characters except line breaks and tabs, which require
bracketed paste mode. Keys encode press/release using restored native modes.
All input follows the existing ordered command-stdin route. `sent` waits until
activity reports this attachment's cumulative queued bytes equal to its writes;
peer counts, sequences and partial progress cannot satisfy it, so detach follows
holder acceptance. That is not reading, execution or durability across holder
death. If delivery fails after submission begins, the frontend attempts to
report `input_uncertain` and exits without replay. Reads and later input are
not atomic against other participants. [3](#source-3) [4](#source-4) [7](#source-7)

[FACT] One exception: a recipe run's private attachment (`RunRecipe`) leaves
command stdin empty and writes every request on the managed view's own input,
one synchronous pipe write that the view frames whole. The relay and holder
read whole frames, so each request is one queued input. Only this attachment
accepts `submit_status`, which encodes the fixed `/status` text and then
native Enter press/release, after any paste terminator, from the same state;
public box use refuses it. [2](#source-2) [3](#source-3) [4](#source-4) [28](#source-28)

[FACT] Private session protocol 6 carries ephemeral attachment IDs and ordered
accepted-input activity: a packet sequence plus the source's cumulative queued
bytes, without key contents. Every attachment remains
interactive. Managed observers receive activity from managed and passthrough
participants; compatibility viewers receive only their terminal stream. The
frontend reports the latest sequence, the last non-focus sequence for all
attachments and the most recent peer revision and source,
without ownership locks, priorities or inferred intent.
A packet made entirely of complete terminal focus reports advances the
sequence only. An initial snapshot after one of these packets also carries
the latest non-focus input, if any, so the first screen can report its source
and revision alongside the latest sequence. The holder remembers each
view's last focus report, also one beside typing. A packet of focus reports alone
that ends in lost focus is counted but not passed on while another view has focus;
all other input reaches the session unchanged and in order. The holder's own terminal query replies generate no
activity. Exact bundle/core/protocol checks require replacing holders from
other builds. [5](#source-5) [6](#source-6)
[10](#source-10) [11](#source-11) [25](#source-25) [26](#source-26)

[FACT] Deliberate detach signals only the controller worker, drains private
output to obtain its final receipt and leaves the holder alive. `exit` includes a
full final screen and status, even zero. `disconnected` includes a full final
screen and an error. A missing worker receipt can fail a finite run after it
prints `detached`, while earlier action results remain valid. [3](#source-3) [15](#source-15) [19](#source-19)
If the view closes before receiving any bytes of the first holder frame,
an ordinary controller call error supplies the reason. When the worker
recorded a session that exited before the attach connected, its status
(0 included) is the result. [23](#source-23)
[24](#source-24)

[FACT] The published v1 schemas describe individual requests and responses.
The response schema tolerates additional fields on known types. Tests validate
both CLI paths with stricter producer field checks using the same schema.
[7](#source-7) [19](#source-19) [20](#source-20) [21](#source-21) [22](#source-22)

[FACT] Killing the client or closing its output during setup never pauses the space;
see [owned attach setup](attach-setup.md). Local tests cover validation, rejection, cancellation, provenance,
ordered input, holder acceptance, peer activity, redraws, bounds, keys, exit and
detach. The attach smoke includes a
passthrough PTY and two box-use clients; its existence proves neither live-VM
success nor graphical parity. [2](#source-2) [7](#source-7)
[8](#source-8) [12](#source-12) [13](#source-13)

## Sources

1. <a id="source-1"></a> [agentbox.go](../../cmd/yoloctl/agentbox.go#L124) — `newAgentboxAttachCmd`, help and mutual exclusion.
2. <a id="source-2"></a> [box_use.go](../../cmd/yoloctl/box_use.go#L68) — `boxUseInput`, `isNullDevice`, `callControllerBoxUse`, private channel and receipt cleanup.
3. <a id="source-3"></a> [frontend.go](../../internal/boxuse/frontend.go#L45) — request/response types, `parseRequest`, `Run` input acceptance, history.
4. <a id="source-4"></a> [state.go](../../internal/boxuse/state.go#L19) — bounds, `apply`, `observe`, `wait`, `awaitInput`, `encode`.
5. <a id="source-5"></a> [view.go](../../internal/session/view.go#L59-L67) — `InputActivity` attachment counters and focus-only marker.
6. <a id="source-6"></a> [holder_view_test.go](../../internal/session/holder_view_test.go#L109) — peer activity and per-source bytes.
7. <a id="source-7"></a> [box_use_test.go](../../cmd/yoloctl/box_use_test.go#L105) — routing, input, detach, exit, uncertain setup and holder acceptance.
8. <a id="source-8"></a> [box-use.py](../../scripts/smoke/box-use.py#L87) — disposable-space `run`.
9. <a id="source-9"></a> [controller_client.go](../../cmd/yoloctl/controller_client.go#L455-L460) — frontend routing.
10. <a id="source-10"></a> [holder.go](../../internal/session/holder.go#L671) — `clientReadLoop` admission, per-attachment bytes, focus and activity.
11. <a id="source-11"></a> [protocol.go](../../internal/session/protocol.go#L40) — protocol version 6.
12. <a id="source-12"></a> [state_test.go](../../internal/boxuse/state_test.go#L49) — observations, redraws, holds, waits, acceptance, input and bounds.
13. <a id="source-13"></a> [test_box_use.py](../../scripts/test_box_use.py#L18) — local driver framing and failure checks.
14. <a id="source-14"></a> [box_use_cli.go](../../cmd/yoloctl/box_use_cli.go#L21) — CLI, validation, delegation and completion.
15. <a id="source-15"></a> [batch.go](../../internal/boxuse/batch.go#L30) — `ReadBatch`, `Batch.Run`, `exchange`.
16. <a id="source-16"></a> [batch_test.go](../../internal/boxuse/batch_test.go#L16) — bounds, failures, cleanup and local revisions.
17. <a id="source-17"></a> [tui.go](../../internal/tui/tui.go#L673) — `boxUseReadsStdin`.
18. <a id="source-18"></a> [input.go](../../internal/boxuse/input.go#L21) — `validateInput`.
19. <a id="source-19"></a> [box_use_cli_test.go](../../cmd/yoloctl/box_use_cli_test.go#L112) — finite batch frontend, regular-file/pipe and null-device stdin.
20. <a id="source-20"></a> [request.schema.json](../api/box-use/v1/request.schema.json#L1-L12) — request shape.
21. <a id="source-21"></a> [response.schema.json](../api/box-use/v1/response.schema.json#L1-L20) — response shape and additive fields.
22. <a id="source-22"></a> [box-use-schema](../../scripts/box-use-schema/main.go#L28-L81) — local schema loading and strict checks in the test tool.
23. <a id="source-23"></a> [Result handling](../../cmd/yoloctl/box_use.go#L180-L216) — controller receipt and empty-handshake error precedence; a recorded startup exit (`StartupExitKey`).
24. <a id="source-24"></a> [Failed dial regression](../../cmd/yoloctl/box_use_cli_test.go#L483) — both public routes preserve the dial error and exit class.
25. <a id="source-25"></a> [Activity projection](../../internal/boxuse/state.go#L138-L161) — the latest input sequence and the source and revision of the latest non-focus input.
26. <a id="source-26"></a> [Snapshot activity](../../internal/session/holder_view.go#L288-L297) — the initial metadata includes the last non-focus packet when a focus packet followed it.
27. <a id="source-27"></a> [Cursor suffix rendition](../../internal/boxuse/cursor_suffix.go#L14) — metadata, exact style and formatter controls.
28. <a id="source-28"></a> [Private recipe input](../../internal/boxuse/frontend.go#L220-L262) — `RunRecipe`, `parseRequestFor`, `encodeStatusSubmit` in state.go#L316; tests `TestStatusSubmitIsTextThenEnterInOnePacket` and the holder regression in internal/session/holder_quota_test.go.
