# Managed chat human stream

Verification: `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; re-read cited symbols when changing behavior. Chat wait lifetimes re-read at `df8bb23207bf44b3c42ac46aa4d023f59049f207` and accompanying changes. SYSTEM opt-in re-read at `dd108cb94f3e1b02c179cc1cde1d66cddd6395ab` and accompanying changes.
Caller and request deadlines re-read at `c6eca54e3cbaaba438bc3cd130a6d19e115ff5c5` and accompanying changes. Rust launcher and its refusal verified at `4e694ee3` and accompanying changes; the damaged current set's refusal at `071f99ed` and accompanying changes; damage as the installer observes it at `ec491f18` and accompanying changes.

[FACT] For box-backed rooms, `chat.stream` pins one confined SSH peer, verifies exact container,
declaration (excluding its runtime chat projection), binds and applied
incarnation around probing, then runs the fixed launcher `chat-client-launch`
from the server's bound program set: it copies the published
human client config, setting the nickname and, only in take-over mode,
`regain = true`, into an unlinked, owner-only temporary descriptor and execs
`airc --jsonl 2` on it, adding `--system-messages` only when the client's probe
lists it ([SYSTEM records](chat-system-records.md)). Without filesystem `O_TMPFILE` support, exclusive
creation and unlink precede writing any config.
Each stream registers the saved nickname, and one human session holds it. If
the verified server status counts a live human-account connection, a stream
without the `take-over` flag writes only `{"event":"nick-held"}` and fails
before the effect gate, so the receipt never becomes uncertain. The count is an
observation, not a reservation: a session that just closed can still show the
prompt, and Take over then registers with nothing to close. The host asks
the user on `ErrNickHeld`, or on a raced client `NICK_HELD` failure; Esc
closes the view. Take-over uses AIRC's same-account REGAIN. The replaced view
ends with `ErrTakenOver`, from the ERROR record or the closed event's
`server_error`, and never reconnects by itself. Another account's holder fails
as 433, shown as a hard error, and nothing is retried. The stream requires the
client feature `nick-regain`.
[1](#source-1) [2](#source-2) Setup takes no mutation lock, acknowledges the
durable effect gate and releases admission; cancellation closes stalled SSH.
Stream and image artifact operations share caller-context peer and applied-state
verification. Service rooms use the [Firecracker client](chat-service.md).
The OpenShell root supervisor owns the pinned Unix socket. [3](#source-3) [4](#source-4)
Closing the view closes only its client. The controller canonicalizes an
allowlist of room send/read/history/members/who/typing/quit and single-channel
join/part/topic operations and connection-wide away/back: no argv, artifact paths or raw IRC. The channel path
requires `client-topic`; see [catalog and stream](chat-channels.md) for current
ACL checks, reload prerequisites and typed multi-channel driving. Host frames are bounded; reads use `next`, not
`latest`. A queued send is pending; complete correlated receipts confirm it.
Epoch changes, gaps, partial frames and disconnects remain explicit, with no
reconnect/resend. Clipboard/link callbacks require a user action and existing
host policy. [5](#source-5) [6](#source-6) [7](#source-7) [8](#source-8)

[FACT] One choice builds the launch for the stream and the migration probe. A
service room's arguments name `chat-client-launch` and are only translated. A
box room runs it only when its checked bound set lists it. Any other chat
server box, created before the program, is refused before the nick-held check,
the effect gate and the header: "To open chat, run yoloctl box recreate BOX
--space SPACE. Recreation removes files stored only in that container.",
followed by the cause when the set cannot be used. When the check of the set
this build binds now observed damage (its folder is there and its owner or
mode, a member or its receipt is wrong), or, whatever set the server binds, a
folder of the install path is not a folder or has an untrusted owner or writer,
the installer refuses to replace it and a box recreate would refuse too, so the
line is instead: "This VM's copy of the box programs is damaged. To open chat,
run yoloctl space recreate SPACE. It removes the files stored only in the
space's containers, its images, ephemeral workdirs and sessions, and every box
then needs a start. Cause: …". A new VM has neither, and its next box start
installs the set. An absent folder or install root keeps the box line, because
the installer installs it, and so does a read that failed. A server on an older
set, with no program mount or with an unreadable set gets the space line too
when this VM's current copy is damaged, since the recreate that binds it
cannot work; the image and attachment relay lines do the same. The view shows that line
after the prefix of every failed stream. The program parses the published file
with the pinned `toml` crate 1.2.3 (TOML 1.1; MIT OR Apache-2.0, as are its
other dependencies, except `winnow`, MIT). [16](#source-16)

[FACT] Stream setup and export use the caller's context. The open view gives
pending requests, including header and ready, a two-minute fail-safe.
Reconnect allows two minutes each for status and inspection. Ensure and the
accepted recreate, including any explicit retry, follow the view lifetime.
Closing the view prevents a late status reply from starting ensure or
replacing the stream, and prevents dispatch of any offered retry. [15](#source-15) A stalled
wire exchange honors an earlier control deadline. Missing roster or history
completions produce a gap while the live connection continues. Stream errors
separate EOF, malformed frames, local closure and transport failures. The
last 2 KiB of worker stderr appears as sanitized single-line text. The filter
can close and join its pollable stdin copy on client exit, preserving the
client error while the host keeps stdin open.
A filter refusal is published before the client sees its EOF, so a client
exiting cleanly on that EOF still reports the refusal.
[9](#source-9) [10](#source-10) [11](#source-11)

[FACT] Only the adapter's own encoding or allowlist, before it invokes the
stream writer, creates a typed local refusal. That send is `rejected`, its
pending slot clears and the same stream continues. After Write, established
definite peer refusals, a `not sent:` reply or a correlated rejected receipt,
remain `rejected` on a live stream. Transport, protocol and unproven peer
failures remain `uncertain` and end the stream: zero or partial bytes, lost,
malformed or uncorrelated replies, and peer errors that only repeat the local
check's text. Nothing is retried. Synthetic-peer regressions inject the former
attachment-capability mismatch into the real channel loop. [12](#source-12) [13](#source-13)

[FACT] Human away/back uses the serialized control slot with the view's
request fail-safe. Strict decoding permits only ID/op and the away reason
(1–200 UTF-8 bytes without CR/LF/NUL); it does not acquire a channel grant.
Queue acceptance is not confirmation: only the current server/recipient's 306
or 305 after the pre-submission cursor fence settles its matching action.
Uncertain submission/event loss ends the link without replay. Confirmed own
state patches the exact account plus live nick in roster refreshes/new channels,
never every connection of the account. [14](#source-14)

## Sources

1. <a id="source-1"></a> [Nickname take-over and launcher](../../internal/chatstream/connection.go#L5-L47) — `ErrNickHeld`, `ErrTakenOver`, `NickHeldEvent`, `TakeOverFlag`, `ClientArgv`; helpers/chat-client-launch/src/main.rs (`derive`, `private_copy`, which unlinks before writes, `main`); `runControllerChatStream` refusal at chat_stream.go L62–L73 and `chatStreamTakeOver` L102–L109; `managedChatConnection.Connected` in chat_connection.go L178–L180; driver mapping in channels_client.go `run` L83, channel_events.go `record` L163 and client.go `exchange` L378–L414; host chat_view.go `chatSession.start` L450 and `chatSession.takeOver` L627 and chatui model.go `nickHeld` with the overlay.go kind `overlayTakeOver`.
2. <a id="source-2"></a> [Take-over regressions](../../internal/chatstream/airc_views_integration_test.go#L105) — opt-in real-AIRC `TestRealAIRCHumanViewTakeOver` (NICK_HELD leaves the holder, take-over ends it as `ErrTakenOver` with peer QUIT, another account's 433); takeover_test.go (nick-held frame, ERROR and closed-event mapping); launcher tests in connection_test.go against the `chat-client-launch` build, including `TestClientLauncherEnablesRegainOnlyForTakeOver`, and the program's own unlinked-copy test in main.rs; `TestChatStreamUsesTheSavedNickAndRefusesAHeldOneBeforeEffects` in cmd/yoloctl/chat_stream_test.go; `TestNickHeldAsksToTakeOverOrClose` in internal/chatui/takeover_test.go.
3. <a id="source-3"></a> [Pinned connection](../../cmd/yoloctl/chat_connection.go#L46) — peer verification and cancellation.
4. <a id="source-4"></a> [OpenShell v0.0.72](https://github.com/NVIDIA/OpenShell/blob/v0.0.72/crates/openshell-supervisor-process/src/ssh.rs#L53) — `ssh_server_init`.
5. <a id="source-5"></a> [Controller stream](../../cmd/yoloctl/chat_stream.go#L22-L95) — setup and relay.
6. <a id="source-6"></a> [JSONL adapter](../../internal/chatstream/client.go#L202) — `Run`, receipt/echo correlation.
7. <a id="source-7"></a> [Stream allowlist](../../internal/chatstream/protocol.go#L114) — `DecodeRequest`, `Filter`.
8. <a id="source-8"></a> [Host view](../../cmd/yoloctl/chat_view.go#L35) — `runChatView`.
9. <a id="source-9"></a> [Stream diagnostics](../../cmd/yoloctl/chat_stream_stderr.go#L28) — `callChatStream`, bounded `stderrTail`; real controller transport regression in `chat_stream_stderr_test.go`.
10. <a id="source-10"></a> [Frame failures](../../internal/chatstream/client.go#L349-L383) — `closeFor`, `frameError`; deadline and malformed-input regressions in `stream_diag_test.go`.
11. <a id="source-11"></a> [Relay input cleanup](../../cmd/yoloctl/chat_stream.go#L180) — `relayManagedChatWithExec`, `chatFilterInput`; `TestChatRelayExitDoesNotWaitForStdin` in cmd/yoloctl/chat_stream_test.go keeps inherited blocking stdin open with empty or partial input while the client succeeds or fails; `TestChatRelayPreservesFilterFailure` retains a filter refusal; `TestChatRelayReportsRefusalBeforeClientEOF` covers a client that exits cleanly on the refusal's EOF.
12. <a id="source-12"></a> [Pre-write refusal](../../internal/chatstream/client.go#L368-L456) — `localRejection`, `exchange`, `driver.send`.
13. <a id="source-13"></a> [Refusal regressions](../../internal/chatstream/local_rejection_test.go#L131-L295) — `TestChannelsPreWriteRejectionKeepsTheStream` runs `channelDriver.run` with a synthetic peer; `TestChannelsWrittenSendFailuresStayUncertain`.
14. <a id="source-14"></a> [Availability controls](../../internal/chatstream/availability.go#L1) — `availabilityAction`, `availabilityNumeric`, `patchSelfMembers`; protocol.go `decodeChannelRequest`/`FilterChannels`; `TestRealAIRCHumanAvailability` in airc_availability_integration_test.go exercises the managed filter with pinned binaries.
15. <a id="source-15"></a> [View reconnection](../../cmd/yoloctl/chat_open.go#L61) — `openChatHeader` and `inspectOrEnsureChat`; chat_view.go `reconnect` and `start`.
16. <a id="source-16"></a> [Launch choice](../../cmd/yoloctl/chat_stream.go#L127-L166) — `managedChatConnection.clientArgv` and `missingChatClientLaunch`, used by `runControllerChatStream` (called at L58) and `verifyMigratedChat` (chat_migration.go); `agentbox.ChatClientLaunchAvailable` and `browserbridge.HasChatClientLaunch`, whose `currentSetError` applies the installer's rule `damage` (install_linux.go) when the failed set is `Source()` and whose install-path walk reports a path that is not a folder or untrusted for any set, with `TestChatClientLaunchReportsADamagedCurrentSet` (bound_linux_test.go) and `TestInstallPathDamage` (install_linux_test.go); the program set entry in helpers/browser-bridge/build.py and internal/browserbridge/pair.go; the crate in helpers/chat-client-launch/Cargo.toml (`toml` with features `std`, `parse`, `serde`) and Cargo.lock (`toml` 1.2.3+spec-1.1.0); `TestChatClientLaunchFollowsTheServerProgramSet`, the older-server case of `TestChatStreamUsesTheSavedNickAndRefusesAHeldOneBeforeEffects` (chat_stream_test.go), `TestChatClientLaunchRefusalReachesTheView` (chat_stream_stderr_test.go), `TestClientLauncherParity` (connection_test.go, results fixed from both launchers before the Python one was removed) and the program's own tests in main.rs; make `test-chat-client-launch`. The licences are not in the repository: they are the `license` fields of the locked crates' own manifests, read on 2026-12-08 from the crates fetched for the build: MIT OR Apache-2.0 for every linked crate except `winnow` (MIT); a damaged replacement for a server on another set through `programSetDamageCause` (cmd/yoloctl/program_set_damage.go), also for `missingChatRelay` (chat_artifact_read.go L161-L184); `TestChatLaunchOnAnOlderSetNamesADamagedReplacement` and `TestProgramSetDamageReplacesTheBoxRecreateAdvice` in program_set_damage_test.go, verified at `5f61fa11` and accompanying changes.
