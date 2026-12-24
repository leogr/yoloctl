# Managed channel catalog and stream

Verification: `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes. Pre-JOIN read lifetime re-verified at `76bcf960c0d8d07faae06258f1fb1088bef24bdd` and accompanying changes. Chat wait lifetimes re-read at `df8bb23207bf44b3c42ac46aa4d023f59049f207` and accompanying changes. The separate choice operator read was checked at `e1a17226ff4f92ed9f763d15d89321e6ee78cc3d` and accompanying changes.
Caller and request deadlines re-read at `c6eca54e3cbaaba438bc3cd130a6d19e115ff5c5` and accompanying changes.
Same-generation refresh, JOIN fallback and connection capabilities checked at `d8e881d3ea922bd54b940db5654ea34319823582` and accompanying changes.
Room upload limit preservation checked at `06bf98fe667d7231b83c17952a2d963d184b6fc9` and accompanying changes.

[FACT] `chat channel list/create/add/remove` use finite typed controller requests,
ordinary admission/receipts and the existing verified host or operator principal.
Mutations take native space locks and acknowledge the durable effect gate;
list uses at most two lock-free observations, retrying only unequal native
snapshots. They share one minute for optional runtime evidence under the caller's
context. Expiry preserves verified facts and reports pending runtime evidence. Exact room/disk/human
IDs remain bound to the first snapshot; identity change, generation regression,
strict-store/authority failures and cancellation never retry. Each attempt repeats
authority/store/runtime checks; rejected evidence is discarded. `chat.status` stays
single-attempt. This controller behavior requires `space start --update-controller`.
[26](#source-26) [27](#source-27) CLI add/remove resolve a box name once to immutable
room/channel/member/box IDs and a desired generation. A race or lost mutation
reply is an error, never an automatic retry. List is observational and reports
desired catalog, authenticated identity map, `runtime_applied` and pending
reasons. Incomplete inventory cannot authorize a mutation. [1](#source-1)
[2](#source-2) [3](#source-3)

[FACT] `chat.channel.catalog` instead reads exactly one verified atomic room
manifest, with no runtime scan, private render/credential read, mutation lock,
repair or retry. Its empty typed request rejects all fields. Host/operator access
matches list; current operator grant/incarnation checks remain independent of
the captured room. The desired-only response includes room/disk/generation,
channels/deletion IDs, trusted identities and `runtime_unobserved: true`, with
no `runtime_applied` or pending claims. Missing rooms require explicit ensure;
strict storage/identity and cancellation errors remain failures. CLI
`chat channel list --catalog-only` explicitly selects this response; ordinary
list, status, mutation preflight and completions retain observation.
[28](#source-28) [29](#source-29) [30](#source-30) [32](#source-32)

[FACT] Native schema 2 stores at most 16 immutable channel IDs/names and sorted
member-ID ACLs. Names are canonical lowercase ASCII `#[a-z0-9_-]+`, 2–48 bytes;
the CLI accepts an optional `#` and folds ASCII case. `#space` remains first and
all channels include the human. Schema-1 reads project a deterministic default
channel ID without writing. Only an effective explicit channel mutation upgrades
the schema; checked no-ops retain bytes/generation. Rename and changing the
human ACL are unavailable; [deletion](chat-channel-deletion.md) is a separate
explicit operation. [4](#source-4) [5](#source-5)

[FACT] Creation selects a roster of current enrollment and declaration ID pairs.
An empty selection admits only the human. Later enrollment adds only
`#space`. Add/remove edit an existing member's channel permission independently
of room enrollment. [Channel lifecycle](chat-channel-lifecycle.md) describes the
exact roster and the retained-history states. Grants require the matching current declaration; removal
can reduce an active enrolled member's ACL after deletion or name replacement,
while retaining exact room/channel/member/box IDs and generation checks.
Room revocation removes that immutable ID from every ACL;
reuse of a box name cannot inherit it. Rendering intersects each ACL with active
accounts and controller-derived operators. Tokens and `client.toml` remain
stable, including startup `#space`; private identity metadata changes. Import
remaps channel/member IDs together on the new disk, preserves names/relationships
and synthetic server data, and generates fresh credentials. [4](#source-4)
[5](#source-5) [6](#source-6) [7](#source-7)

[FACT] Mutations require a verified active holder/container and applied old
configuration before publishing. Server `channel-add-reload` is required. Private
client metadata publishes before server configuration; publication errors retain
desired state. Exactly one reload is followed by status. Its partial
acknowledgment and full status must match the captured incarnation and wanted
generation/digest. Peer/bind verification remains in the shared runtime path.
A lost reply is uncertain even if later status proves application. No restart,
TCP fallback or silent client JOIN accompanies a catalog mutation. [2](#source-2)
[6](#source-6) [8](#source-8) [9](#source-9)

[FACT] The human relay probes `client-topic` and permits bounded single-channel
join/part/topic alongside read/send/history/members/who/typing/quit. Topic text
absent queries, empty clears, and nonempty sets; null, CR/LF/NUL, more than 200
UTF-8 bytes, foreign channels and extra fields fail closed. Each channel request
rechecks the same room/disk/human and desired ACL through a bounded, read-only
atomic native manifest snapshot. This narrow lock-free path retains no-follow,
owner/mode/link, size and strict decoding checks; it neither reads credentials
nor publishes state. Mutations retain native locks; stream setup pins one verified
SSH peer without that lock. AIRC separately
enforces loaded ACLs; desired state is not applied authority. Read/quit take no
controller lock. [10](#source-10) [11](#source-11) [18](#source-18)

[FACT] The driver owns one JSONL v2 stream/cursor, one pending send/control
slot and serialized history, preserving caller IDs/channels. Command-owned
requests follow their command context. The open view gives startup membership
and controls a two-minute fail-safe. A missing JOIN bootstrap, WHO or history
completion gives a gap after one minute and live events continue. A reference
lookup uses the same serialized history path with a one-record AROUND request
and a separate completion outside transcript paging. Authentic self
JOIN confirms membership then queues history. Topic queries require matching
server/recipient/channel 366 while bootstrap is pending. Late setup cannot clear
quarantine or overwrite newer TOPIC. Set/clear requires exact self-prefix,
channel and text. KICK never autojoins; a KICK during an action pending in that
channel finishes it once as uncertain without ending the stream. Gaps
invalidate membership/topic/roster.
No reconnect/replay occurs. Trusted catalog refresh rejects an older generation
and accepts an equal or newer one after room, disk, account and channel
identity checks. It replaces identities without joining. Host
`chatSession.readCatalog` supplies default desired-only refreshes or explicitly
selected observations; UI scheduling is separate. The driver preserves the
unobserved discriminator and clears any applied/pending proof for those reads.
The startup stream header also carries no application proof and starts
unobserved until a catalog read supplies its result. [31](#source-31)
[33](#source-33) Saved
nicknames remain desired preferences: refresh retains the nick the stream
connected with until reconnect for echo/TOPIC/numeric correlation;
the stream's own catalog and generation comparison use the saved preference.
Attachment support and SYSTEM origin support (`system_local`) come from
the relay's connection probe. Catalog refresh preserves both live values.
Refresh also carries forward the opening stream header's room upload limit,
including an omitted limit. [31](#source-31) [19](#source-19)
A later image send still passes the shared exchange and relay filter.
[19](#source-19) [24](#source-24) [25](#source-25) [31](#source-31)
[12](#source-12) [13](#source-13) [14](#source-14) [16](#source-16)

[FACT] Explicit host JOIN reads its own trusted catalog under the captured
link's context and carries it in the same action envelope. The driver checks
the snapshot before admission and uses its last accepted catalog if the
snapshot is refused. The relay and AIRC still check access. Unknown names get create-first guidance
and no wire JOIN. Join refusal codes are `unknown-channel` and `acl-denied`
(403, or 473 without an invitation). Authentic `422 No MOTD` is benign after server/recipient checks, never
a history gap or unrelated control refusal.
[13](#source-13) [20](#source-20) [21](#source-21) [23](#source-23)

[FACT] Private-tree, stubbed-control and JSONL regressions cover identities,
ACL/import, snapshots, interruption, locks, history and open-stream refresh.
UI/host/relay fixtures join a channel created after opening and confirm a send
on legacy/schema-2 rooms. They do not prove VM confinement, live cgroup/bind
authority or host terminal behavior. [5](#source-5) [22](#source-22)
Separate opt-in tests against real AIRC binaries are summarized in
[upstream contracts](airc-upstream.md).
[7](#source-7) [9](#source-9) [15](#source-15) [17](#source-17)
[19](#source-19)

[FACT] Channels the person has not joined use a dim name in the chat
navigation. Selection, badges and channel actions still use their own
styles and controls. [34](#source-34)

[FACT] The host view asks for verified choice operator history after a
validated startup or accepted refresh catalog. This optional
`chat.choice-operators` read follows the link with a one-minute limit.
It reads private history for current disk, room and active channel IDs,
without credentials or a runtime probe. The latest accepted refresh wins,
including at equal generation, with one request in flight per link.
A failed read keeps verified history for the same scope. The catalog
operation itself still reads one manifest. [35](#source-35)
[36](#source-36) [37](#source-37)

## Sources

1. <a id="source-1"></a> [CLI](../../cmd/yoloctl/chat_channels.go#L60) — command construction, immutable resolution, catalog refresh.
2. <a id="source-2"></a> [Controller](../../cmd/yoloctl/chat_channels_runtime.go#L21) — strict requests, authority, apply transaction.
3. <a id="source-3"></a> [Registry](../../cmd/yoloctl/controller_internal.go#L46) — `controllerOperations`, channel dispatcher.
4. <a id="source-4"></a> [Catalog](../../internal/managedchat/channels.go#L85-L143) — validation, mutation (L300), enrollment (L283) and remapping (L265).
5. <a id="source-5"></a> [Native regressions](../../internal/managedchat/channels_test.go#L21) — legacy, ACL, interruption and publication.
6. <a id="source-6"></a> [Rendering](../../internal/managedchat/render.go#L296) — `buildRender`, `renderChannels`.
7. <a id="source-7"></a> [Archive regression](../../internal/spacearchive/chat_channels_test.go#L16) — independent credentials/ACLs and recovery.
8. <a id="source-8"></a> [Reload proof](../../internal/managedchat/channel_control.go#L9) — partial acknowledgment and incarnation checks.
9. <a id="source-9"></a> [Controller regressions](../../cmd/yoloctl/chat_channels_test.go#L22-L56) — requests, selectors (L145) and one-reload proof (L175).
10. <a id="source-10"></a> [Relay](../../cmd/yoloctl/chat_stream.go#L93) — feature probe and per-operation authorization.
11. <a id="source-11"></a> [Protocol](../../internal/chatstream/protocol.go#L113) — request decoding, `FilterChannels`.
12. <a id="source-12"></a> [Driver](../../internal/chatstream/channels_client.go#L70) — `RunChannels`, `RunViewChannels`, pending requests, deadlines and gaps. `run` keeps the saved nickname in its catalog.
13. <a id="source-13"></a> [Controls](../../internal/chatstream/channel_events.go#L40) — actions, membership and topic evidence.
14. <a id="source-14"></a> [Refresh](../../internal/chatstream/channel_catalog.go#L125) — `receiveCatalog`, `refreshCatalog`.
15. <a id="source-15"></a> [Stream regressions](../../internal/chatstream/channels_test.go#L46) — topic/control/history/ACL.
16. <a id="source-16"></a> [History](../../internal/chatstream/channel_history.go#L35) — page and reference lookup queue/correlation.
17. <a id="source-17"></a> [Open-stream regression](../../internal/chatstream/channels_loop_test.go#L139) — identity refresh.
18. <a id="source-18"></a> [Native snapshot](../../internal/managedchat/store.go#L72) — `ReadManifestSnapshot`, shared private manifest reader; mutation callers retain locks.
19. <a id="source-19"></a> [Host shape regression](../../cmd/yoloctl/chat_catalog_refresh_test.go#L23) — actual builders, JSON and `RunChannels` for legacy/schema-2 catalog generations, a saved nickname preference and 8 MiB paste after observed and desired refreshes.
20. <a id="source-20"></a> [Admission regressions](../../internal/chatstream/channel_admission_test.go#L10) — No MOTD, catalog ordering and fallback, create-first and real refusal correlation.
21. <a id="source-21"></a> [Host admission](../../cmd/yoloctl/chat_view.go#L988-L1025) — `control` reads and queues JOIN on the captured link.
22. <a id="source-22"></a> [Wire fixture](../../cmd/yoloctl/chat_topic_wire_test.go#L27) — JOIN after opening and confirmed send.
23. <a id="source-23"></a> [Admission tests](../../cmd/yoloctl/chat_join_admission_test.go#L14) — refresh, link deadline and codes.
24. <a id="source-24"></a> [Connection capability](../../cmd/yoloctl/chat_stream.go#L74-L75) — the confined-client feature probe sets attachment support independently of room metadata.
25. <a id="source-25"></a> [Refresh send regression](../../internal/chatstream/catalog_attachment_send_test.go#L15) — image send, filter and echo through the real exchange after a newer catalog.

26. <a id="source-26"></a> [Read attempts](../../cmd/yoloctl/chat_observation.go#L30-L161) — `observeManagedChatRead`, `observeManagedChatCatalog`, binding and strict attempt.
27. <a id="source-27"></a> [Retry tests](../../cmd/yoloctl/chat_catalog_retry_test.go#L24) — churn, revocation, runtime-only change, budgets, identity and authority.

28. <a id="source-28"></a> [Desired catalog](../../cmd/yoloctl/chat_catalog.go#L30) — `readDesiredChatCatalog`, pure DTO projection, mode validation and captured diagnostics.
29. <a id="source-29"></a> [Desired-read regressions](../../cmd/yoloctl/chat_catalog_test.go#L44) — one native read, concurrent replacement, strict errors, routing/coalescing and legacy list output.
30. <a id="source-30"></a> [Operator regression](../../cmd/yoloctl/chat_catalog_operator_test.go#L24) — live grant/incarnation validation and one manifest read through controller framing.

31. <a id="source-31"></a> [Driver catalog](../../internal/chatstream/channel_catalog.go#L130) — `refreshCatalog`, runtime-unobserved normalization.
32. <a id="source-32"></a> [Operator authority](../../cmd/yoloctl/controller_operator.go#L31) — `operatorRuntime`, `checkOperatorPrincipal`.

33. <a id="source-33"></a> [Startup catalog](../../internal/chatstream/channels_client.go#L148-L150) — header projection explicitly carries no runtime observation.

34. <a id="source-34"></a> [Channel navigation](../../internal/chatui/channel_strip.go#L123) — `channelNameStyle` and `channelNameColor` also serve the rail, compact list and header. Verified at `8041c3aa` and accompanying changes.

35. <a id="source-35"></a> [Private host read](../../cmd/yoloctl/chat_choice_operators.go#L44-L130) — registry dispatch and link-bound optional read.
36. <a id="source-36"></a> [Native projection](../../cmd/yoloctl/chat_choice_operator_store.go#L181-L228) — verified manifest scope and authenticated accounts from the ledger.
37. <a id="source-37"></a> [Catalog adoption](../../internal/chatui/choice_operators.go#L36-L117) — coalescing, latest scope, and retention.
