# Chat SYSTEM records

Verification: `dd108cb94f3e1b02c179cc1cde1d66cddd6395ab` and accompanying changes. Launcher re-read at `4e694ee3` and accompanying changes. Preserving `system_local` during refresh checked at `d8e881d3ea922bd54b940db5654ea34319823582` and accompanying changes. Updated source anchors checked at `eb2f9469` and accompanying changes.
Channel routing and the local sender checked at `ed763248` and accompanying changes against AIRC `656bab58`. The Activity callback integration was checked at `06bf98fe` and accompanying changes. The current pin was checked at yoloctl `821761474` and accompanying changes against AIRC `6382886d29d110fcdb96e27811d96ce5a5854c2c`.
Activity selector and feature warnings checked on rc.6 stack tree `fe7f05e7ab32294b66d073f86b2c4d99146f34a4` and accompanying changes against AIRC `6382886d29d110fcdb96e27811d96ce5a5854c2c`.

[FACT] The human stream reads AIRC's typed SYSTEM records only when the
confined client's feature probe lists `system-messages`: then the fixed
launcher gets a fifth argument, `system-messages`, and execs the client with
`--system-messages` after `--jsonl 2`. Without the feature the arguments stay
as before, because an older client refuses the flag. The launcher refuses any
other fifth argument. [1](#source-1) [2](#source-2)

[FACT] For the VM chat service, on Firecracker and on Lima, the opt-in is the
stream request's `system_messages` field, omitted when false. The guest adds
`--system-messages` only when the request sets it, so an older controller's
request, which never does, gets the stream its reader needs. The controller
keeps the field only for a guest that accepts it: on Firecracker it asks
the image's init the read-only `chat-client-capability` query, which an older
init refuses before any effect (then the field is dropped; another answer or
failure is an error); on Lima the client is the controller's own binary. The guest's client is the build's pinned
AIRC: the image's, or the Lima profile's, which a launch requires to match
the pin. [3](#source-3) [4](#source-4) [11](#source-11)

[FACT] The stream header gains `system_local`, true only when the probe lists
both `system-messages` and `system-local`; it is set where `attachments` is.
Catalog reads omit this capability, and refresh keeps the live probe result.
[12](#source-12)
The drivers accept a typed `system` event only after a ready frame that says
`system_messages`; before it, such an event is the unsupported-event frame
error it always was. [1](#source-1) [5](#source-5)

[FACT] A record is checked against AIRC's envelope before it reaches a view:
version 1; a kind of dot-separated lowercase segments that start with a letter,
at most 64 bytes; severity `info`, `warning` or `error`; one nonblank line of
at most 300 bytes without controls or Unicode line separators; a managed
channel name; a message ID; an RFC 3339 time; a canonical publisher name; and
data, when present, a JSON object of at most 1,024 compact bytes and eight
nested containers. With `system_local`, `origin` is required and is `local` or
`account`; without it the record has no origin, so none is the room server's
own. Anything else ends the stream as a frame error. [5](#source-5)
[6](#source-6)

[FACT] The same opt-in negotiates routing when supported by the client and
server. With `ready.system_channels` true, the entire ordered, nonempty
`channels` array is checked before any row is emitted. Each name is canonical,
the names strictly increase and the first equals `channel`. Replay requires
a singleton in the page's channel and counts toward its bound. Without
routing, the reader accepts the scalar channel with an absent array or
matching singleton. [5](#source-5) [6](#source-6) [16](#source-16)

[FACT] A live event advances the wire cursor once and yields one row per
known destination. Local membership can be unknown after an event gap.
AIRC verifies joined destinations and the reader skips unknown channel names
independently. The single-channel reader takes its name anywhere in the
route. The view deduplicates replay by message ID within each tab.
[6](#source-6) [16](#source-16) [17](#source-17) [19](#source-19)

[FACT] The chat view's trust check makes a record an Activity line only when
its origin is `local`, its publisher `yoloctl`, its kind `yoloctl.activity`,
and its data decodes strictly: only `operation`, `method`, `target`, `outcome`
and `exit`, none `null`; an operation ID of the controller's request-ID shape;
a dot-separated method; a target, when present, of 1 to 64 visible bytes; an
outcome of `done`, `failed`, `running` or `interrupted`; an integer exit. The
line's sentence is the record's text. Any other record, including one a
granted account posts under the same name and kind, is a plain event row with
its severity. [7](#source-7)

[FACT] Chat export still writes the room's messages only: it drops SYSTEM
records after paging, so a page that holds only records does not end the read
early. [8](#source-8)

[FACT] AIRC v0.4.0-rc.6 advertises `system-messages`, `system-local` and
`system-single-delivery`. The server uses one live event per eligible
connection and one shared ID across destination channels. A legacy client
gets the first visible channel live and can fetch history in any affected
channel it can read. Real AIRC fixtures cover granted
account records, local posts, live routing, and cold pages. [9](#source-9)
[10](#source-10) [16](#source-16) [18](#source-18)

[FACT] The controller callback sends one version-1 `system_publish` as
`yoloctl` through the private control socket and accepts exactly one selector.
`to.all` selects all active channels. The rc.5 and rc.6 daemons resolve the
general `to.accounts` selector from configured membership, including offline
accounts. A success names committed channel records. The pinned daemon returns
their shared ID and the callback accepts distinct IDs from older daemons. A
coded refusal or uncertain acknowledgment ends the attempt without resend.
[13](#source-13) [14](#source-14) [15](#source-15) [20](#source-20)

[FACT] The rc.6 daemon advertises `system-local-channels` for `to.channels`
and `system-local-joined-account` for `to.joined_account`. The latter selects
readable active channels joined by the named account. For `to.channels`, the local
socket resolves names against the active catalog and refuses the entire post
if any are unavailable.
[10](#source-10) [14](#source-14)

[FACT] The [Activity producer](chat-activity-posts.md) selects `to.all` for space
failures and `to.joined_account` for box failures. The sender requires
`system-local` for either selector and `system-local-joined-account` for box
posts. It logs the missing feature once per daemon incarnation when skipping
an unsupported post. The rc.6 actor resolves the live readable joins at
publication. A confirmed `NO_JOINED_CHANNELS` for that selector is a quiet skip.
[13](#source-13) [20](#source-20) [21](#source-21) [22](#source-22)

## Sources

1. <a id="source-1"></a> [Controller stream](../../cmd/yoloctl/chat_stream.go#L62-L63) — `system` from the probe, which `managedChatConnection.clientArgv` passes to `chatstream.ClientArgv` (connection.go L37–L47), and `header.SystemLocal` at L80 (`managedChatFeature` L124); `SystemLocal` in protocol.go `Header`.
2. <a id="source-2"></a> [Launcher](../../helpers/chat-client-launch/src/main.rs#L212-L258) — `main`: the optional `system-messages` argument, and `exec_client`; `TestClientLauncherAddsTheSystemOptInOnlyWhenAsked` in system_test.go L314, against the `chat-client-launch` build; `TestChatStreamOptsInToSystemRecordsByTheClientProbe` in cmd/yoloctl/chat_stream_test.go.
3. <a id="source-3"></a> [Guest arguments](../../internal/vmguest/chat_client_linux.go#L183-L189) — `chatStreamArgv`, used by `chatClientArgv` L164; the field in vmwire/chat_client.go L37–L41 and `Validate` L73; `TestChatClientStreamOptsInOnlyWhenAsked` in chat_client_linux_amd64_test.go L189; the Lima launch check `verifyLimaChatProfile(true)` and `checkLimaChatPin` in chat_lima_profile_linux.go L74 and L129–L134.
4. <a id="source-4"></a> [Service translation](../../cmd/yoloctl/chat_service_connection.go#L95-L144) — `chatServiceClientOperation` maps the sixth argument to the field; `runChatServiceClient` keeps it only on the guest's answer; `TestChatServiceStreamOptInFollowsTheGuest` and `TestChatServiceTranslatesBothStreamForms` in chat_activity_test.go L99 and L147.
5. <a id="source-5"></a> [Drivers](../../internal/chatstream/client.go#L805-L807) — `driver.record`; ready flags (L117–L120, L234–L235); channel_events.go `record` L192; channels_client.go L129–L130 and `addChannel` L209.
6. <a id="source-6"></a> [Record checks and routing](../../internal/chatstream/system.go#L57) — `systemMessage`, `decodeSystemRecord`, `emitSystemMessage` and both `systemRecord` methods.
7. <a id="source-7"></a> [Trust check](../../cmd/yoloctl/chat_activity.go#L12-L91) — `chatActivity`, `chatActivityMethod`, `chatSystemSeverity`; chat_view.go `chatViewMessage` L1363–L1367; `ActivitySource`/`ActivityKind` in system.go L32–L37; tests in chat_activity_test.go L35 and L76.
8. <a id="source-8"></a> [Export filter](../../cmd/yoloctl/chat_export.go#L308-L311) — `chatExportMessages`, used by `writeChatExport` and `writeChatExportZIP` in chat_export_zip.go. `TestChatExportLeavesSystemRecordsOut` in chat_activity_test.go L171 and `TestChatExportZIPVerifiesChannelAndFetchesOnlySelectedFiles` in chat_export_zip_test.go.
9. <a id="source-9"></a> [Real AIRC fixtures](../../internal/chatstream/airc_system_integration_test.go#L82-L530) — `TestRealAIRCSystemRecordsLiveAndOnAColdPage`, `TestRealAIRCLocalSystemRecordsCarryTheirOrigin`, `TestRealAIRCRoutedSystemFollowsConfirmedMembership`.
10. <a id="source-10"></a> [AIRC features](https://github.com/leogr/airc/blob/6382886d29d110fcdb96e27811d96ce5a5854c2c/src/lib.rs#L17-L56) — `FEATURES` at the pinned source (internal/aircrelease/manifest.json); v0.3.0 has no `system-local` (`79e72428`), and `TestChatStreamOptsInToSystemRecordsByTheClientProbe` covers each probe.
11. <a id="source-11"></a> [Capability query](../../internal/vmservice/chat.go#L118-L157) — `ChatClientSystemMessages`; an older init's refusals in service.go `unitRequestError` L227–L247; the init's answer in vmguest/units_linux.go L495–L505; `TestChatClientSystemMessagesAsksOnlyTheImagesInit` in chat_client_capability_test.go; on Lima `RunChatClient` runs vmwire `GuestBinary` (chat.go L177), the file the controller service runs (internal/controller/service.go L12).
12. <a id="source-12"></a> [Catalog refresh](../../internal/chatstream/channel_catalog.go#L135-L139) — restores live connection capabilities before replacing the catalog and wire header.
13. <a id="source-13"></a> [SYSTEM wire exchange](../../internal/chatpublish/publish.go#L21-L167) — `SystemPost`, `SystemPublish` and reply classification.
14. <a id="source-14"></a> [AIRC publish contract](https://github.com/leogr/airc/blob/6382886d29d110fcdb96e27811d96ce5a5854c2c/docs/operations.md#L171-L230) — audiences, records and acknowledgment.
15. <a id="source-15"></a> [Controller callback](../../cmd/yoloctl/controller_internal.go#L439-L449) — `serveController` wires `PostChatSystem` for background producers.
16. <a id="source-16"></a> [AIRC JSONL routing](https://github.com/leogr/airc/blob/6382886d29d110fcdb96e27811d96ce5a5854c2c/docs/agent-api.md#L833-L846).
17. <a id="source-17"></a> [Page cursor and gap](../../internal/chatstream/channels_client.go#L253-L289) — `readOne`.
18. <a id="source-18"></a> [Legacy live delivery](https://github.com/leogr/airc/blob/6382886d29d110fcdb96e27811d96ce5a5854c2c/src/server/core/system.rs#L314-L374).
19. <a id="source-19"></a> [Per-tab row deduplication](../../internal/chatui/model.go#L2424-L2454) — `incoming`.
20. <a id="source-20"></a> [rc.6 audience selection](https://github.com/leogr/airc/blob/6382886d29d110fcdb96e27811d96ce5a5854c2c/src/server/core/system.rs#L215-L276) — `LocalTarget::All`, `LocalTarget::Accounts` and `LocalTarget::JoinedAccount`.
21. <a id="source-21"></a> [Controller sender](../../cmd/yoloctl/chat_system_post.go#L21-L60) — `chatSystemPoster.post`.
22. <a id="source-22"></a> [Joined-account fixture](../../internal/chatstream/airc_system_integration_test.go#L311-L404) — `TestRealAIRCActivityTargetsLiveJoinedAccount`.
