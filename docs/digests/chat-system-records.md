# Chat SYSTEM records

Verification: `dd108cb94f3e1b02c179cc1cde1d66cddd6395ab` and accompanying changes. Launcher forms re-read at `2723a6b6` and accompanying changes. Preserving `system_local` during refresh checked at `d8e881d3ea922bd54b940db5654ea34319823582` and accompanying changes.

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

[FACT] A record takes a room message's path in both drivers: a live record,
or one in a history page that is replay, counts toward that page and must stay
in the page's channel and bound; one for a channel the stream does not hold is
dropped. It becomes a message with no sender (`Message.System`); the chat
view drops a message ID it already shows. [5](#source-5) [6](#source-6)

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

[FACT] The pinned AIRC v0.4.0-rc.2 lists both `system-messages` and
`system-local`; v0.3.0 lists only the first, and v0.2.0 neither.
[10](#source-10) Nothing in yoloctl posts SYSTEM records yet. Opt-in
real-AIRC tests (`YOLOCTL_TEST_AIRC_BIN_DIR`) cover, with a client that lists
`system-messages`, a granted account's record live and on a fresh
connection's first page; an opted-in client chatting normally with an older
server; and, with a client that lists `system-local`, a control-socket post
reaching the view with origin `local`. [9](#source-9)

## Sources

1. <a id="source-1"></a> [Controller stream](../../cmd/yoloctl/chat_stream.go#L65-L67) — `system` and `header.SystemLocal` from the probe (`managedChatFeature` L117); `managedChatConnection.clientArgv` passes `system` to `chatstream.ClientArgv` or `PythonClientArgv` (connection.go L43–L64); `SystemLocal` in protocol.go `Header` L33–L36.
2. <a id="source-2"></a> [Launcher](../../helpers/chat-client-launch/src/main.rs#L212-L258) — `main`: the optional `system-messages` argument, and `exec_client`; the same in the Python fallback, client_config.py `main` L89–L118; `TestClientLauncherAddsTheSystemOptInOnlyWhenAsked` in system_test.go L195, for each launcher; `TestChatStreamOptsInToSystemRecordsByTheClientProbe` in cmd/yoloctl/chat_stream_test.go.
3. <a id="source-3"></a> [Guest arguments](../../internal/vmguest/chat_client_linux.go#L174-L185) — `chatStreamArgv`, used by `chatClientArgv` L160; the field in vmwire/chat_client.go L37–L41 and `Validate` L73; `TestChatClientStreamOptsInOnlyWhenAsked` in chat_client_linux_amd64_test.go L183; the Lima launch check `verifyLimaChatProfile(true)` and `checkLimaChatPin` in chat_lima_profile_linux.go L74 and L129–L134.
4. <a id="source-4"></a> [Service translation](../../cmd/yoloctl/chat_service_connection.go#L95-L144) — `chatServiceClientOperation` maps the sixth argument to the field; `runChatServiceClient` keeps it only on the guest's answer; `TestChatServiceStreamOptInFollowsTheGuest` and `TestChatServiceTranslatesBothStreamForms` in chat_activity_test.go L99 and L147.
5. <a id="source-5"></a> [Drivers](../../internal/chatstream/client.go#L735-L737) — `driver.record`; ready `SystemMessages` (L108–L109, L217); channel_events.go `record` L179; channels_client.go L123 and `addChannel` L190.
6. <a id="source-6"></a> [Record checks](../../internal/chatstream/system.go#L42-L220) — `SystemRecord`, `systemMessage`, the shape helpers and both `systemRecord` methods; system_test.go `TestSystemRecordDecodeFollowsTheAIRCEnvelope` (L41), `TestSystemOriginIsReadOnlyWithTheHeaderFlag`, `TestSystemRecordsInTheSingleChannelDriver`, `TestSystemRecordsInTheChannelDriver`.
7. <a id="source-7"></a> [Trust check](../../cmd/yoloctl/chat_activity.go#L12-L91) — `chatActivity`, `chatActivityMethod`, `chatSystemSeverity`; chat_view.go `chatViewMessage` L1321; `ActivitySource`/`ActivityKind` in system.go L32–L37; tests in chat_activity_test.go L34 and L75.
8. <a id="source-8"></a> [Export filter](../../cmd/yoloctl/chat_export.go#L308-L311) — `chatExportMessages`, used by `writeChatExport` and `writeChatExportZIP` in chat_export_zip.go. `TestChatExportLeavesSystemRecordsOut` in chat_activity_test.go L170 and `TestChatExportZIPVerifiesChannelAndFetchesOnlySelectedFiles` in chat_export_zip_test.go.
9. <a id="source-9"></a> [Real AIRC](../../internal/chatstream/airc_system_integration_test.go#L16-L65) — `pairLists` (a test of what the server sends needs both programs to list the feature), `grantSystemPublisher`, `systemPublisher`; `TestRealAIRCSystemRecordsLiveAndOnAColdPage` (L71), `TestRealAIRCLocalSystemRecordsCarryTheirOrigin` (L120), `TestRealAIRCOptedInClientKeepsOrdinaryChat` (L166), `TestRealAIRCUnoptedStreamNeverReceivesSystemRecords` (L201).
10. <a id="source-10"></a> [AIRC features](https://github.com/leogr/airc/blob/af49a9587eaef682df893c23c2bcd1a9e8500d3c/src/lib.rs#L16-L48) — `FEATURES` at the pinned source (internal/aircrelease/manifest.json); v0.3.0 has no `system-local` (`79e72428`), and `TestChatStreamOptsInToSystemRecordsByTheClientProbe` covers each probe.
11. <a id="source-11"></a> [Capability query](../../internal/vmservice/chat.go#L109-L151) — `ChatClientSystemMessages`; an older init's refusals in service.go `unitRequestError` L237–L243; the init's answer in vmguest/units_linux.go L489–L496; `TestChatClientSystemMessagesAsksOnlyTheImagesInit` in chat_client_capability_test.go; on Lima `RunChatClient` runs vmwire `GuestBinary` (chat.go L157), the file the controller service runs (internal/controller/service.go L12).
12. <a id="source-12"></a> [Catalog refresh](../../internal/chatstream/channel_catalog.go#L135-L138) — restores live connection capabilities before replacing the catalog and wire header.
