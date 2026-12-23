# Managed channel lifecycle

Verification: `49b9a7e41361d356639c4e8951657144e41f8054` and accompanying changes. Retention of choice operator history was checked at `e1a17226ff4f92ed9f763d15d89321e6ee78cc3d` and accompanying changes.

[FACT] `chat channel create NAME --member BOX` accepts a repeated member
flag. It records exactly the selected current enrollment and declaration ID
pairs plus the human. An empty roster admits the human alone. The protected
default `#space` refuses an explicit member selection. Create without a
selection leaves the existing default roster and generation unchanged. The
room can have participants outside this channel. Reusing an enrolled box's name gives
its replacement no access. The controller checks identities and desired
generation under the native lock. The optional coordinator must be selected
and qualify for the existing space operator grant. The list includes each
active channel's operator IDs and any verified applied generation.
[1](#source-1) [2](#source-2) [3](#source-3) [4](#source-4) [11](#source-11)

[FACT] Archive reserves a non-default channel's native ID, canonical name,
last roster and its server's separate AIRC ID. Restore makes that same
channel active with the newly selected ACL, the human included. Membership
still requires an explicit join. Purge requires `--yes` and records an
archived ID in the deletion ledger. Reuse after verified purge creates a new
identity. The existing active-channel deletion command keeps its explicit
confirmation. Review callers can bind room, generation and existing channel
identity with `--expect-room`, `--expect-generation` and `--expect-channel`.
When the reviewed catalog has changed, the CLI returns a user refusal
before sending the mutation. A lost mutation reply still leaves the
outcome uncertain. An active channel whose creation was interrupted before its
AIRC ID was saved gets `chat ensure` as the remedy; ensure records the ID.
Shell completion lists active non-default channels for archive, and archived
channels for restore and purge. [1](#source-1) [3](#source-3) [5](#source-5)
[14](#source-14)

[FACT] The controller requires a peer-verified server with
`channel-archive-reload` before recording archive, restore or purge. It
observes the current state via `channel_status` and binds the reload to
the saved generation, digest and native and AIRC identities. The restore
directive carries the exact new ACL in the same configuration. After reload,
the controller verifies the committed target state before settlement.
[2](#source-2) [5](#source-5) [6](#source-6) [7](#source-7)

[FACT] A lost reply leaves a durable pending generation. The full
`chat channel list --json` includes `pending_lifecycle` with the action,
canonical name and native channel ID until settlement. Explicit ensure
inspects the current server and exact incarnation. An already-applied action
settles without reloading. A verified predecessor can receive the saved
configuration once. A different or uncertain identity leaves pending state
for inspection. While pending, other channel changes and space export refuse.
Cold export after settlement carries the native archive and server data
together. Independent import remaps native channel and member IDs, keeps
opaque AIRC IDs scoped to the copied data, and regenerates credentials using
the space restore path. [2](#source-2) [5](#source-5) [6](#source-6)
[4](#source-4) [8](#source-8) [12](#source-12)

[FACT] The human catalog represents an archived ID separately from a
deleted ID. The relay checks active access on each channel request. The
driver refuses new sends, reads and joins for archived channels and keeps
a restored channel in the left state until explicit join. An accepted
self-PART can settle after archive without changing the read-only view or
blocking sends in other channels. A deleted ID continues to require a new
connection before using a later incarnation. [9](#source-9) [10](#source-10)
[13](#source-13)

[FACT] Archiving a channel keeps its private choice operator history.
Restore preserves the channel ID and records any new grants only after
verified settlement. Delete and purge exclude that ID from active lookups.
A new channel under the old name has independent history. An independent
space import copies server data through the archive allowlist and starts
with fresh room and channel identities. [5](#source-5)
[6](#source-6) [8](#source-8) [15](#source-15)

## Sources

1. <a id="source-1"></a> [CLI](../../cmd/yoloctl/chat_channels.go#L60-L249) — commands, exact selection, confirmation and identity checks.
2. <a id="source-2"></a> [Controller](../../cmd/yoloctl/chat_channels_runtime.go#L21-L388) — typed room and roster, operator admission, runtime application and proof.
3. <a id="source-3"></a> [Roster](../../internal/managedchat/channels.go#L45-L84) — exact current enrollment and box identity.
4. <a id="source-4"></a> [Catalog snapshot](../../cmd/yoloctl/chat_channels_runtime.go#L101-L136) — effective operator IDs, applied generation, pending action and archived entries.
5. <a id="source-5"></a> [Native lifecycle](../../internal/managedchat/channel_lifecycle.go#L106-L222) — archive, restore, purge, settlement and import.
6. <a id="source-6"></a> [Reconciliation](../../cmd/yoloctl/chat_channel_recovery.go#L17-L60) — verify current state and settle or finish the pending change.
7. <a id="source-7"></a> [Private control](../../internal/managedchat/control.go#L120-L154) — generation, digest and process pin for channel status.
8. <a id="source-8"></a> [Cold archive](../../internal/spacearchive/chat.go#L22-L71) — pending refusal and durable server data tree.
9. <a id="source-9"></a> [Relay](../../cmd/yoloctl/chat_stream.go#L306-L346) — live desired active ACL.
10. <a id="source-10"></a> [Trusted catalog](../../internal/chatstream/channel_catalog.go#L116-L210) — identity validation, transitions, read-only state and rejoin.
11. <a id="source-11"></a> [Channel creation](../../internal/managedchat/channels.go#L321-L371) — default-channel protection and legacy no-op.
12. <a id="source-12"></a> [List JSON fields](../../cmd/yoloctl/chat_channels.go#L29-L50) — pending lifecycle action, channel name and native ID.
13. <a id="source-13"></a> [Membership events](../../internal/chatstream/channel_events.go#L292-L360) — settle a delayed self-PART without reopening an archived channel.
14. <a id="source-14"></a> [Channel completion](../../cmd/yoloctl/chat_channels.go#L387-L420) — suggestions scoped to the requested lifecycle action.

15. <a id="source-15"></a> [Choice operator scope](../../cmd/yoloctl/chat_choice_operator_store.go#L65-L121) — history writes require a settled scope and use immutable channel IDs.
