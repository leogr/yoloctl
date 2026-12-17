# Managed chat image publication

Verification: `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; re-read cited symbols when changing behavior. Shared-source anchors checked at `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes. Artifact read boundary on `4c2527aa7013f10159edf27819bb572d1ce11be9` and accompanying changes. Chat wait lifetimes re-read at `df8bb23207bf44b3c42ac46aa4d023f59049f207` and accompanying changes. Paste snapshots checked at `f9691f73a453136416b4f99968d5e430feb96fab` and accompanying changes. Stage-only uploads with typed results verified at `e1b039dc9` and accompanying changes. Typed guest upload request re-read at `017926b0a` and accompanying changes.

[FACT] Host clipboard preparation and publication are separate callbacks.
Clipboard-off, unavailable readers and operator endpoints install neither
callback. Preparation captures the room/channel and current stream before the
desktop read, admits one read at a time, and returns a generated
`paste-<random-token>.png` name. Source paths and path-bearing desktop errors
are discarded; no-image remains distinguishable. Preparation performs no
upload. Each paste copies its PNG into the matching draft. The host keeps up
to 32 send-token metadata records for the current connection, without their
PNG payloads. Drafting time alone leaves the records usable. Reconnection
invalidates them, and an upload attempt consumes its record before dispatch. [1](#source-1)

[FACT] `chat.artifact.upload` is a host-only, effect-gated controller mutation.
Its metadata contains immutable room, disk, human and channel IDs, canonical
channel name, random publication token, byte length and SHA256. Every upload is a stage for
one later message ([staged images](chat-staged-images.md)). It accepts no
file path, URL, caller argv or terminal/session options. Stdin carries one
four-byte big-endian length followed by exactly that many bytes and EOF.
Both host and controller require a nonempty PNG within the room's saved
upload cap, up to 8 MiB. An older chat header without the cap uses 4 MiB.
The PNG validator also bounds decoded pixels and checks the complete image.
The controller checks the current room cap before reading the frame and again
before the confined upload, and verifies the frame's length and hash.
[2](#source-2) [3](#source-3) [4](#source-4) [9](#source-9)

[FACT] Publication uses the shared verified, pinned managed-chat connection,
probes `artifact-cli` and `artifact-metadata`, and rechecks the connection.
A client without `upload-id` or `message-attachments`, or a running server
whose verified applied state lacks `upload-id`, gets the typed result
`needs_upgrade` before any effect. Otherwise it checks the current native
room/channel identity, obtains the durable effect permit and sends one typed
upload request (channel, generated name, stage, byte count and hash). The
guest runs fixed confined argv:
`airc artifact upload --config /run/yoloctl/chat-server/human/client.toml --channel
<canonical-channel> --name <generated-name> --stdin --stage --expect-bytes N
--expect-sha256 HEX --report-failure`.
Bytes flow through a private pipe; there are no staging mounts or extra IRC
client commands. No native space mutation lock is acquired by this path.
The host sets no timer: the call uses the chat session's context, AIRC
bounds its own waits, and cancellation closes the controller's owned input.
Current identity/access is required, while a
newer desired generation alone does not invalidate the prepared image.
[2](#source-2) [3](#source-3) [1](#source-1)

[FACT] The confined reply is limited to 8 KiB. A stage reply must carry a
canonical artifact UUID, no URL or message ID, and the input's size and SHA256.
When the client exits with its own status 1 (exit 101 from the VM guest), the
controller decodes AIRC's failure report from stdout: six keys (`kind`,
`phase`, `upload_id`, `status`, `code`, `msgid`) within 1,024 bytes, each kind
only in its phases, and `channel-replaced` only for a refused lookup with 404.
A `no_answer` result adds the backend `service`.
The host receives only these fields, request ID and publication token, and
validates that correlation again. Results are live stdout; durable receipts
exclude payloads and stdout. Any other failure after launch is
`EffectsUncertain`, and the host shows only that staging returned no verified
reply. There is no automatic replay.
[2](#source-2) [3](#source-3) [5](#source-5)

[FACT] Stream messages expose generic attachment metadata only from a complete,
valid set of reserved `airc-artifact`, `airc-artifact-name`,
`airc-artifact-bytes` and `airc-artifact-sha256` tags on an authenticated
`PRIVMSG`. Message text, URLs and client-only `+` tags confer no attachment
authority. Metadata survives the driver's live/history paths; filenames do
not prove media type. Metadata alone never fetches anything: the host reads
an artifact only through the separate host-only `chat.artifact.read`
operation (see the chat image fetch digest).
[6](#source-6) [10](#source-10)

[FACT] Focused regressions cover malformed/oversized PNGs and frames, immutable
identity changes, clipboard policy and concurrent reads, stale/consumed
drafts, fixed stdin argv, bounded/forged replies, and no replay. The host
composer fixture sends six different clipboard snapshots after eleven minutes
of drafting. A local controller-wire/receipt fixture distinguishes cancellation before the effect
gate from a lost reply after possible publication and checks the recovery
fence. These fixtures do not establish desktop gesture routing, real OpenShell
authority, AIRC HTTP interoperability or provider image consumption.
[7](#source-7) [8](#source-8) [11](#source-11) [12](#source-12) [13](#source-13) [14](#source-14)

## Sources

1. <a id="source-1"></a> [Host callbacks](../../cmd/yoloctl/chat_image_host.go#L33-L215) — `configureChatImages`, `imageLinkLive`, `chatImageIdentity`, lines 33–207.
2. <a id="source-2"></a> [Typed protocol](../../cmd/yoloctl/chat_image_protocol.go#L22-L381) — request validation, framing, identity and reply checks, `validChatImageAction`.
3. <a id="source-3"></a> [Controller publisher](../../cmd/yoloctl/chat_image_runtime.go#L24-L189) — `runControllerChatImage`, `executeChatImageUpload`, `runChatImageCommand`, `chatImageUploadRequest`; the guest argv in `chatUploadArgv` (internal/vmguest/chat_client_linux.go).
4. <a id="source-4"></a> [PNG bounds](../../internal/hostintegration/host.go#L57) — `ValidateImage`.
5. <a id="source-5"></a> [Receipt contents](../../internal/controller/receipts.go#L22) — `Receipt`.
6. <a id="source-6"></a> [Reserved metadata](../../internal/chatstream/artifact.go#L8) — `Artifact`, `artifactFromTags`.
7. <a id="source-7"></a> [Protocol regressions](../../cmd/yoloctl/chat_image_protocol_test.go#L47) — metadata, framing, identity and reply validation.
8. <a id="source-8"></a> [Receipt boundary fixture](../../cmd/yoloctl/chat_image_receipt_test.go#L22) — `TestChatImageReceiptSeparatesPreEffectCancellationFromPossiblePOST`.
9. <a id="source-9"></a> [Operation registration](../../cmd/yoloctl/controller_internal.go#L46) — `controllerOperations`.
10. <a id="source-10"></a> [Stream mapping](../../internal/chatstream/client.go#L849-L856) — authenticated message adaptation.
11. <a id="source-11"></a> [Host regressions](../../cmd/yoloctl/chat_image_host_test.go#L40) — clipboard authority, stale drafts, bounds, outcome correlation and no replay.
12. <a id="source-12"></a> [Upload regressions](../../cmd/yoloctl/chat_image_runtime_test.go#L34) — fixed argv, preflight rejection, bounded outcomes and effect gate.
13. <a id="source-13"></a> [Metadata regressions](../../internal/chatstream/artifact_test.go#L18) — reserved tags and replay.
14. <a id="source-14"></a> [Host composer regression](../../cmd/yoloctl/chat_image_host_test.go#L240) — `TestChatPasteStagesEachClipboardSnapshot`.
