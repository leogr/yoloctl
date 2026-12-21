# Native chat channels and live identities

Verification: `37fa8447df51ccbea03fea6ce802418e42e3f30e` and accompanying changes. Catalog read lifetime re-verified at `76bcf960c0d8d07faae06258f1fb1088bef24bdd` and accompanying changes. Chat wait lifetimes re-read at `df8bb23207bf44b3c42ac46aa4d023f59049f207` and accompanying changes. Expired refresh reads re-read at `cf438cae7e03d2ab30246241b487dfb4dfba0a23` and accompanying changes. Channel switch, catalog and limit notices re-read at `01e0ad3e5c7020b0a153eaf1948795ce19925441` and accompanying changes. Navigation and inventory hints re-read at `a986a244c797978a7029ea019dda11f184bf0b5d` and accompanying changes.
Equal-generation coalescing checked at `d8e881d3ea922bd54b940db5654ea34319823582` and accompanying changes.
Join restoration checked with the P2 change based on `8041c3aa`.

[FACT] A current human client registers with an empty startup channel list.
After JSONL v2 ready, the personal view reads its [saved choices](chat-drafts.md),
resolves them against the trusted channel IDs and joins one at a time through
the normal control slot. A correlated server or relay denial reports its
reason and advances the same stream. Confirmed manual joins, parts and kicks
queue preference edits on the host. A same-view reconnect applies pending and
failed edits before restoring, including a part of the last channel. The first
confirmed default JOIN seeds an absent preference. Export uses temporary
joins on its own stream.
[31](#source-31) [32](#source-32) [33](#source-33) [34](#source-34)

[FACT] Fresh open and Reopen hold sends and channel actions while the
stream restores saved channels and settles JOIN and WHO setup. The view
keeps the draft and requires a new send action after setup. Per-channel
membership still needs the current stream's own confirmation.
[35](#source-35) [36](#source-36)

[FACT] The chat view keeps one view per channel, embedded as the visible one:
draft/reply, messages/caches, reading position, selection,
history cursor, roster, notices, topic, unread/mention counts,
membership and its [message filter](chat-filter.md). Events for another channel update that view without changing what
is shown; its notices stay hidden unless they report an error. Internal switching never sends or reconnects. Deliberate human selection in
the panel's rail (a click or Ctrl+G then Enter), Alt+number or previous/next navigation switches locally when
already joined; otherwise it requests the existing typed JOIN and shows
“Joining…” until the stream reports membership. The old draft/reply/history
stay intact, and duplicate selection does not queue another join. This includes
selecting the current unjoined view. [1](#source-1) [23](#source-23)

[FACT] One send or channel action is outstanding at a time across channels. A
send carries its channel, and a confirmation clears only that channel's
unchanged draft. A channel whose membership is joining, left, kicked, deleted or
unknown refuses sending and keeps the draft. Catalogs, kicks, renders and other
background events never rejoin; a deliberate later selection or `/join` can
request membership again, through the existing fresh catalog/server ACL checks.
A deleted view stays read-only until chat closes
([deletion](chat-channel-deletion.md)). The legacy single channel counts as
joined when no membership was reported.
[1](#source-1) [2](#source-2)

[FACT] `/channels`, `/join NAME`, `/part [NAME]`, `/topic`, `/topic set TEXT`
and `/topic clear` are recognized only as a whole single-line draft and become
typed actions (`join`, `part`, `topic-read`, `topic-set`, `topic-clear`) with
a random ID. `set` keeps the bytes after one separator; `set clear` sets the
literal word. Only `topic-set` carries text; `topic-clear` carries none, and the
stream driver encodes the clear. `/topic` shows a known topic locally and
queries only an unknown one. A refused action reports its reason; an uncertain one blocks
further actions until reconnect. Older-history requests carry their channel and
ID; a page for another ID is ignored. [1](#source-1) [3](#source-3)
[9](#source-9)

[FACT] `/join` neither switches nor sets membership itself: it reports
"Joining…" and only the stream's reports change membership. The view shows the
channel once the join is confirmed and its self JOIN reported, in either order,
unless the user moved elsewhere. A refusal keeps the stream's state (a
lingering `joining` becomes `unknown`) and removes an empty view the attempt
created; a refused join is not shown as a departure. `ControlMsg.Code`
`unknown-channel` explains `yoloctl chat channel create`, `acl-denied` names
missing access. An uncertain join marks the channel `unknown`. [1](#source-1)
[10](#source-10)

[FACT] There is no channel menu: Ctrl+G, `/channels` or a click on the top
bar's channel moves the keyboard to the side panel (↑↓, PgUp/PgDn, Enter opens
the row, Esc or typing returns), opening it beside the messages from 80
columns and over them below (closed again on Esc or a choice); the panel
keeps that row in view with many channels. When a catalog or membership update
changes the rows, focus follows the same surviving channel or named view.
Catalog order comes first, beginning with the default channel. Alt+1…9 switch
by position in the offered list. Alt+←/→ move to the previous or next channel,
unread first. From 100 columns a channel rail heads the side panel with unread
and mention badges, including for archived channels. `#name` suggests offered
channel names as text. In rendered Chat, a whole `#name` in prose is clickable
when an active catalog entry matches an offered view with the same identity
and known membership. Click rechecks eligibility and selects or joins through
the same channel route. Source, escaped hashes, code and other link targets
stay inert as channel links. [1](#source-1) [4](#source-4) [5](#source-5) [37](#source-37)

[FACT] Ordinary channel switches clear the previous status. A switch to a
channel with a membership restriction states the channel and reason.
Navigation offers up to 16 channels. At 16 offered channels, a new join is
refused and points to `/channels` for switching. A deleted view stops spending
a slot when left and remains readable through a loaded reference. The view
fills a freed slot from the accepted catalog without requesting a read or a
join. Past 1024 messages, 8 MiB or 65536 logical lines in total, hidden channels
lose their oldest messages first, then the visible one. An unresolved send and
every draft are kept, and a trimmed channel marks where its history stops.
A connection gap marks every channel.
[1](#source-1)

[FACT] Trust comes only from the controller's catalog. The host reads it
through `chat.channel.catalog` by default (`--catalog-read=single`) when the
stream starts, every minute while open, on manual refresh, when the view meets
an unknown authenticated account (at most every 15 s), and before explicit JOIN.
Each read has a two-minute view fail-safe and ends when its connection closes.
The mode is fixed for the view. `--catalog-read=observed` instead selects the
existing list observation/retry route for all those reads; failures never
fall back. Invalid modes refuse before RPC. Opening/reconnecting still uses its
existing readiness proof, independently of refresh mode. [15](#source-15)
[17](#source-17) [18](#source-18) The driver checks room identity and generation
first; the view
also ignores a lower generation. A catalog replaces the view's identity map
and the host's attach member map, so new members become trusted without
reopening and revoked ones stop being trusted or attachable. [1](#source-1)
[6](#source-6)

[FACT] Managed room inventory includes the desired room ID and generation
when the declaration is readable, even while presence is unavailable. A newer
generation for the connected room can prompt that link's usual catalog read.
The hint uses the existing inventory, ordinarily every five seconds, and needs
the updated controller and matching host build.
Only an admitted read consumes the generation hint. A busy read leaves the
hint eligible on the next inventory. Once admitted, the same or older hint
cannot trigger another read on that link. Manual and minute reads remain
available, including after a failure. The driver still validates the catalog
before it updates the view. [24](#source-24) [25](#source-25) [26](#source-26)

[FACT] Catalog reads use the current link's context. Closing the view or
ending the link cancels its reads. Overlapping refresh triggers on one link
share its in-flight refresh. Each explicit JOIN makes its own catalog read
for the captured link. The controller still applies its observation budgets.
[6](#source-6) [15](#source-15) [17](#source-17)

[FACT] Interactive reads (including JOIN preparation) capture a private 2 KiB
stderr tail, sanitize failure reasons and log diagnostics privately on success
and failure; finite CLI stderr stays unchanged. See
[host diagnostics](host-diagnostics.md) for the log path and Lima capture. [11](#source-11) [12](#source-12)
Read failures and driver refusals each appear once per failure run. A background
read whose own wait runs out while its link is live shows the warning
“Channel and identity details may be out of date. Will retry.” and records
its cause in the private host log on each expiry; a later real failure in the
run replaces the warning, which never replaces an error or refusal. Only driver acceptance,
after the view's generation check, recovers that refresh's notice; enqueueing
alone does not. Local read/link identities order equal-generation outcomes and
survive coalescing without entering serialized data. Recovery preserves drafts,
reply/images, focus/scroll, unrelated notices and JOIN refusals.
[6](#source-6) [13](#source-13) [14](#source-14)
Desired-only catalogs explicitly show “Server application not checked; use
chat status” in the side panel, under the channels. That discriminator survives host coalescing,
driver events and equal-generation updates; the initial identity header is also
unobserved until a selected read returns. [22](#source-22) It cannot retain old applied proof
or claim that the server has not loaded the catalog. The
[desired read and observed retry](chat-channels.md) need a controller update
(`space start --update-controller`) plus the matching host binary, with no
VM-image replacement. Catalogs are observations: action-time relay ACL checks
and AIRC's loaded ACL remain authoritative. [15](#source-15) [16](#source-16)
[19](#source-19) [20](#source-20) [21](#source-21)

[FACT] `chatstream.RunChannels` uses one-slot queues: send/history/action refuse
overflow. Catalogs of the same room, disk and self retain the higher generation
or the later offer at an equal generation before driver validation. The view
quietly ignores older generations.
Driver catalog, membership, control, topic, history-page and gap events keep
their channel and action ID in the view messages. [6](#source-6)

[FACT] Regressions cover drafts/unread, sends confirmed per
channel, refused sending when not joined, typed commands and blocking
uncertainty, catalog generations and kicks, gaps, aggregate trimming, history
IDs, hidden-channel notices, identity refresh and revocation, and host event
mapping. They use fake callbacks and drivers, not a real AIRC server or VM.
A host fixture sends `/topic` through `RunChannels` and `FilterChannels`
to a scripted JSONL peer on legacy/schema-2 rooms, checking wire fields and
view confirmation. Inventory fixtures cover missing presence, scope, busy
reads, retry and both catalog modes for a Firecracker-service declaration.
[2](#source-2) [7](#source-7) [8](#source-8) [27](#source-27) [28](#source-28)
[29](#source-29) [30](#source-30)

## Sources

1. <a id="source-1"></a> [Channel views](../../internal/chatui/channels.go#L42) — `channelView`, `offeredChannels`, `openCatalogChannels`, `within`, `switchTo`, `selectChannel`, `cycle`, `refreshForUnknown`, `catalog`, `membershipChanged`, `showJoined`, `control`, `controlDone`, `unjoined`, `channelCommand`, `trimAggregate`.
2. <a id="source-2"></a> [Channel regressions](../../internal/chatui/channels_test.go#L26-L275) — drafts, sends, membership, commands, catalog, trimming, identities.
3. <a id="source-3"></a> [Submit and routing](../../internal/chatui/model.go#L802-L2346) — `Update`, `submit`, `slashCommand`.
4. <a id="source-4"></a> [Channel rail](../../internal/chatui/roster.go#L178) — `channelRail`.
5. <a id="source-5"></a> [Panel navigation](../../internal/chatui/panel_focus.go#L1) — `panelItems`, `keepPanelCursor`, `focusPanel`, `panelKey`, `panelFollow`, `openPanelItem`; `channelRail` in roster.go; `TestRestyleCtrlGMovesToThePanel`.
6. <a id="source-6"></a> [Host channel view](../../cmd/yoloctl/chat_view.go#L348-L1003) — link lifetime, `adoptCatalogFor`, `refreshCatalogRead`, `refreshLoop` and `control`.
7. <a id="source-7"></a> [Host regressions](../../cmd/yoloctl/chat_view_test.go#L133-L196) — catalog identities/members and channel events.
8. <a id="source-8"></a> [Topic wire regression](../../cmd/yoloctl/chat_topic_wire_test.go#L27) — `TestChatTopicCommandsReachWireThroughHostAndRelay`.
9. <a id="source-9"></a> [Driver actions](../../internal/chatstream/channel_events.go#L40) — `action` refuses a topic field outside `topic-set` and encodes `topic-clear` as empty text.
10. <a id="source-10"></a> [Join regressions](../../internal/chatui/checkpoint_ui_test.go#L330) — `TestJoinWaitsForTheServerAndRecoversFromRefusal`.

11. <a id="source-11"></a> [Capture](../../cmd/yoloctl/chat_channels.go#L338) — `readChatChannelCatalogTarget`; `chat.go:106–138` keeps finite calls separate.
12. <a id="source-12"></a> [Diagnostic tests](../../cmd/yoloctl/chat_catalog_diagnostics_test.go#L39) — real controller frames, isolated terminal sinks/concurrent tails.
13. <a id="source-13"></a> [Recovery](../../internal/chatui/refresh.go#L1) — `refreshResult`, `refreshAccepted`.
14. <a id="source-14"></a> [Recovery tests](../../internal/chatui/refresh_test.go#L19) — ownership, draft retention, ordering, links and hidden channels.

15. <a id="source-15"></a> [Mode and DTO](../../cmd/yoloctl/chat_catalog.go#L73) — fixed desired/observed mode, desired DTO and captured diagnostics.
16. <a id="source-16"></a> [Rendering](../../internal/chatui/roster.go#L73) — `panelTop`: unobserved output and separate observed-pending wording under the channels.
17. <a id="source-17"></a> [View wiring](../../cmd/yoloctl/chat_view.go#L35) — default/single/observed refresh and pre-JOIN route, local correlation and errors.
18. <a id="source-18"></a> [Desired-read tests](../../cmd/yoloctl/chat_catalog_test.go#L44) — mode routing, coalescing, finite framing and stale-action refusal.
19. <a id="source-19"></a> [UI discriminator](../../internal/chatui/channels.go#L388) — `CatalogMsg`, `catalog`, clearing stale applied proof.
20. <a id="source-20"></a> [UI regressions](../../internal/chatui/catalog_unobserved_test.go#L8) — unobserved transitions and refresh ownership.
21. <a id="source-21"></a> [Driver regression](../../internal/chatstream/catalog_unobserved_test.go#L5) — removal of applied/pending claims while preserving local read identity.

22. <a id="source-22"></a> [Startup header projection](../../internal/chatstream/channels_client.go#L148) — initial catalog is unobserved, with no applied/pending claim.

23. <a id="source-23"></a> [Human selection regressions](../../internal/chatui/channel_select_test.go#L1) — picker keyboard/mouse, rail, Alt navigation, propagated commands, current unjoined view, drafts, duplicate activation, refusal/uncertainty, explicit part and background exclusion. Agent AIRC paths are unchanged; these are fake-callback UI checks, not live server qualification.

24. <a id="source-24"></a> [Inventory production](../../cmd/yoloctl/space_telemetry_chat.go#L208) — `chatPresence.room`.
25. <a id="source-25"></a> [Model hint](../../internal/chatui/telemetry.go#L74) — `catalogHint`.
26. <a id="source-26"></a> [Host admission](../../cmd/yoloctl/chat_view.go#L839) — `refreshCatalogRead`.
27. <a id="source-27"></a> [Missing presence regression](../../cmd/yoloctl/space_telemetry_chat_test.go#L442) — `TestInventoryAdvertisesDesiredRoomEvenWhenPresenceIsUnavailable`: desired generation even when presence is unavailable.
28. <a id="source-28"></a> [Model hint regression](../../internal/chatui/catalog_hint_test.go#L10) — matching room, newer generation and live link.
29. <a id="source-29"></a> [Admission regression](../../cmd/yoloctl/chat_refresh_order_test.go#L203) — busy read, failure, ordinary recovery and link replacement.
30. <a id="source-30"></a> [Catalog modes regression](../../cmd/yoloctl/chat_catalog_test.go#L501) — desired and observed refresh for a Firecracker-service room.
31. <a id="source-31"></a> [Published human config](../../internal/managedchat/render.go#L212-L305) — `HumanStartsEmpty` checks the leaf and `buildRender` writes an empty list for the human. The box launcher `derive` (main.rs L124–L158) and service launcher `privateChatStreamConfig` (chat_client_linux.go L134–L164) preserve the array.
32. <a id="source-32"></a> [Restore scheduler](../../internal/chatstream/channel_restore.go#L10-L48) — reads one preference, selects the default for first use and launches typed joins. `membershipEvent` (channel_events.go L318–L342) and `finishControlCode` (L22–L38) report outcomes.
33. <a id="source-33"></a> [Restore fixtures](../../internal/chatstream/airc_views_integration_test.go#L14) — private-channel link, known empty, first use and server refusal with the real launcher; `TestChatRelayRefusesOnlyRevokedJoin` (cmd/yoloctl/chat_stream_test.go L156) covers the controller denial.
34. <a id="source-34"></a> [Host preference queue](../../cmd/yoloctl/chat_joined.go#L37-L107) — queues confirmed changes, retains failed writes and overlays the remaining edits on reconnect.

35. <a id="source-35"></a> [Restore completion](../../internal/chatstream/channels_client.go#L157-L172) — the channel driver reports completion after the restore queue and pending setup settle. Real AIRC restart in airc_views_integration_test.go.
36. <a id="source-36"></a> [Send guard](../../internal/chatui/model.go#L2275) — `draftSendBlock` retains drafts until setup. The retained-view regression is in reopen_test.go.

37. <a id="source-37"></a> [Channel links](../../internal/chatui/channel_links.go#L28) — `channelLinkSet`, `syncChannelLinks`, `activateChannel`, `decorateChannels`; channel_links_test.go checks token boundaries, join, revoked catalog, changed identity and source. Verified at `955262d06` and accompanying changes.
