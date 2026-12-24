# Managed channel deletion

Verification: `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; re-read cited sources when changing behavior. Shared-source anchors checked at `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes. Navigation re-read at `a986a244c797978a7029ea019dda11f184bf0b5d` and accompanying changes.

[FACT] `chat channel delete NAME --yes` refuses without `--yes` before any
controller call and refuses `#space`. It resolves NAME once to the immutable
channel ID in one catalog read and sends the finite typed `chat.channel.delete`:
room ID, channel ID, desired generation and `confirm: true`, with no other
field. The operation registry and operator method list admit it like the other
channel mutations: box-allowed, mutating and effect-gated.
[1](#source-1) [2](#source-2) [3](#source-3)

[FACT] Before saving, the controller requires the running server's
`channel-add-reload` and, for deletion, `channel-delete-reload`. A missing
feature is "upgrade required". It also requires the applied status to match the
current desired render. A create after a deletion whose reload was not proven
is refused as pending until explicit ensure applies it. Deletion then removes
the non-default channel and appends `{id, name, generation}` to
`deleted_channels`. That ledger is identity only: no content, no access, no
reserved name. It is bounded to 256 entries, a full ledger refuses before any
write, and IDs are unique and disjoint from active ones. Names are canonical and
never `#space`; generations are positive, ordered and not newer than the room.
A recreated name gets a fresh ID. Then one publication, one reload and the
acknowledgment/status proof follow, as for other channel mutations; a lost
reply stays uncertain and nothing is retried.
[4](#source-4) [5](#source-5) [6](#source-6)

[FACT] The server configuration renders `removed_channels`: ledger names absent
from the active catalog, sorted and unique, and omitted when empty, so rooms
without deletions keep their bytes. The human stream header and catalog reads
carry the ledger; participant `identity.json` files do not. Independent import
remaps ledger IDs and rebases their generation to the restored room's first.
[6](#source-6) [7](#source-7) [8](#source-8) [4](#source-4)

[FACT] Each human stream freezes its original generation and channel IDs. The
relay refuses a channel-bearing request whose name was deleted after that
generation, or whose current ID differs from the original, even when a new
channel reuses the name: open a new chat connection. A refused join, send or
pin read ends only that request; a refused send reports that it was not sent.
The driver mirrors this before Write. A catalog may drop a channel only with its matching record, and
the ledger only grows. Names deleted after the connection opened report
membership `deleted`; their sends, controls and history are refused locally,
and queued setup/history is dropped. A pending send keeps its genuine server
outcome. Any self-KICK while an action is pending on that channel (deletion
before or after its catalog, or an ACL change) finishes the action once as
uncertain, never replayed; the stream and other channels continue.
[9](#source-9) [10](#source-10) [11](#source-11) [12](#source-12)

[FACT] The chat view keeps a deleted channel's history, draft and reply
read-only until chat closes. Sending, join/part/topic and older pages are
refused locally. A deleted channel stays in navigation while displayed.
After leaving it, the rail, panel, channel strip, compact list, shortcuts and
name suggestions omit it. The freed slot can show a channel already in the
accepted catalog without another read. The 16-channel limit counts offered
channels, including a retained view reopened by a message reference.
Each view is bound to the channel ID its first catalog named. A later catalog
that records that ID's deletion, or names another ID for the name, makes it
deleted even across a disconnect. The retained view never shows the successor's
messages, roster or topic.
[13](#source-13) [14](#source-14) [18](#source-18) [20](#source-20)

[FACT] Regressions cover the CLI and request strictness, the feature gate with
zero effects, one confirmed reload, a lost acknowledgment without retry, the
create gate, relay refusal across delete/recreate, the ledger, rendering,
import, driver catalog/refusal/pending outcomes and the UI view. The opt-in
real-AIRC test also deletes with a `channel-delete-reload` candidate: KICK,
restart persistence and a clean same-name channel. It keeps only the old
refusal on older servers. None of these proves a VM or live room.
[15](#source-15) [16](#source-16) [17](#source-17) [18](#source-18) [19](#source-19)

## Sources

1. <a id="source-1"></a> [CLI](../../cmd/yoloctl/chat_channels.go#L100-L333) — `delete` command, `channelRequestFromSnapshot`, `runChatChannelMutation`.
2. <a id="source-2"></a> [Typed request](../../cmd/yoloctl/chat_channels_runtime.go#L21-L100) — `decodeChatChannelRequest`.
3. <a id="source-3"></a> [Registry](../../cmd/yoloctl/controller_internal.go#L65) — `chat.channel.delete`; `operatorChatMethod` in chat_operator.go.
4. <a id="source-4"></a> [Ledger](../../internal/managedchat/channels.go#L14-L281) — `DeletedChannel`, `ValidateDeletedChannels`, `RemovedChannelNames`, `reidentifyChannels`.
5. <a id="source-5"></a> [Mutation](../../internal/managedchat/channels.go#L370-L400) — `DeleteChannel`.
6. <a id="source-6"></a> [Apply](../../cmd/yoloctl/chat_channels_runtime.go#L288-L375) — `mutateChatChannels`, `applyChatChannelProof`.
7. <a id="source-7"></a> [Rendering](../../internal/managedchat/render.go#L76-L165) — `removed_channels`, `Bootstrap.DeletedChannels`; filled at L296.
8. <a id="source-8"></a> [Stream header](../../internal/chatstream/protocol.go#L41-L70) — `RoomHeader`; catalog reads in `chatChannelCatalog` (chat_channels.go L372).
9. <a id="source-9"></a> [Relay](../../cmd/yoloctl/chat_stream.go#L282-L346) — `chatStreamOrigin`, `authorizeChatStreamChannel`.
10. <a id="source-10"></a> [Catalog](../../internal/chatstream/channel_catalog.go#L29-L221) — header ledger validation, `refreshCatalog`, `markDeleted`.
11. <a id="source-11"></a> [Driver](../../internal/chatstream/channels_client.go#L19-L267) — `deleted`, `origin`, `send`; history refusal in channel_history.go.
12. <a id="source-12"></a> [Controls](../../internal/chatstream/channel_events.go#L31-L359) — deleted refusals; `membershipEvent` finishes a pending action uncertain on a self-KICK.
13. <a id="source-13"></a> [View](../../internal/chatui/channels.go#L77-L730) — `offeredChannels`, `deleted`, `canSend`, `membershipChanged`, `control`.
14. <a id="source-14"></a> [Composer](../../internal/chatui/model.go#L2198-L2285) — Read-only send; the window pager also checks channel membership in window.go.
15. <a id="source-15"></a> [Controller regressions](../../cmd/yoloctl/chat_channel_delete_test.go#L1-L329) — request/CLI, feature gate, one reload, lost acknowledgment, create gate, relay, view catalog identity.
16. <a id="source-16"></a> [Native regressions](../../internal/managedchat/channel_delete_test.go#L1-L197) — mutation, ledger bounds, rendering and import.
17. <a id="source-17"></a> [Driver regressions](../../internal/chatstream/channel_delete_test.go#L1-L281) — explicit removal, refusals before Write, pending outcomes, header records, KICK before/after the catalog.
18. <a id="source-18"></a> [View regressions](../../internal/chatui/channel_deleted_test.go#L14) — read-only retention, reconnect, offered channel limit, focus, shortcuts and strip overflow.
19. <a id="source-19"></a> [Real AIRC](../../internal/managedchat/airc_channel_integration_test.go#L351-L492) — opt-in deletion, restart and recreation; skipped on older servers.
20. <a id="source-20"></a> [Host catalog](../../cmd/yoloctl/chat_view.go#L1332-L1352) — `chatCatalog` passes channel IDs and ledger IDs; view binding in `bindIdentities` (chatui/channels.go).
