# Managed chat presence and box activity

Verification: `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; card-only panel re-read at `eddfb42a14f31c9f8d85069f2a861931367da86d`; re-read cited sources when changing behavior. Shared-source anchors checked at `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes.
Backend selection and snapshot checks re-read at `04094255ebefbfa3afebfb256521c6e89337e6ff` and accompanying changes; the service-only status at `017926b0a` and accompanying changes; the away mark at `95a060d4179873739dd9af959ba996da0f784924` and accompanying changes.

[FACT] The human chat view can explicitly set `/away [reason]` or `/back` on
its own IRC connection. Confirmed away shows `you: away` on the composer's top
line beside For me, even without the participants panel; pending/unknown are
separate, and disconnected availability is unavailable. The reason belongs to its exact account/live nickname, not all
human connections or a box's observed activity. Typing and messages do not clear
it; a new connection starts back without persisting/replaying intent.
[19](#source-19)

[FACT] Managed room membership is one shared, display-only snapshot under
`/run/yoloctl/controller/chat-presence/<room-id>/`, because each controller
request runs in its own worker. Every `space.telemetry` stream reads it while
building inventory; no mutation reads it. Only the stream holding a
non-blocking `flock` lease refreshes it from its own goroutine every 5 s. The
lease file is never removed. A stream's end, or a holder whose own inventory
is over 15 s old, releases it for takeover. The
directory, snapshot and lease belong to the controller's own identity, never
the native sandbox UID. Writes are atomic and no-follow; the lease is refused
unless it is a private regular file; reads are bounded (1 MiB),
owner/mode-checked and strictly decoded as exactly one value. [1](#source-1) [2](#source-2)
[3](#source-3)

[FACT] Each refresh reads verified control `status` with a two-second bound.
It verifies the VM service daemon's peer on Firecracker and Lima and requires
the applied generation and configuration to match. Missing, stopped or
unverifiable servers and unapplied changes report a room error. A room still
on its old server box reports the `space upgrade` remedy as its error, with
no participants. No participant box or listener is
probed. An account counts for a box only while its declaration keeps the
enrolled ID. Revoked, reused-name and unknown accounts are external, and the
human's connections are local. [4](#source-4) [20](#source-20)

[FACT] Readers require the same room, generation and backend. A missing file, future stamp
or age over 15 s on `CLOCK_MONOTONIC` makes the room unavailable. This is the
inventory's only room. The room's manifest identifies the VM service in
inventory, including while its status is unavailable. The stream sends an
early inventory after its first publication. [5](#source-5) [6](#source-6)

[FACT] The chat stream tracks AWAY separately from listener presence. WHO
and AWAY supply the live nickname's explicit availability and reason. A
listener-capable viewer reads the JSONL-v2 `ready.listener` flag and
authenticated `LISTENER on|off` frames. Positive JOIN snapshots can arrive
before NAMES. The driver holds unverified listener reports until WHO supplies
the member's matching account and availability. An already-away listener
appears with both states after bootstrap and produces no new AWAY notice.
A newer report for a verified peer supersedes its buffered report. WHO completion establishes a complete view. PART, QUIT and KICK remove
the affected membership. A replacement JOIN starts fresh evidence for that
nickname. A gap or loss of the stream clears listener evidence. Reports
update the roster without creating transcript notices or waking an agent.
[7](#source-7) [8](#source-8) [21](#source-21) [22](#source-22)

[FACT] The panel and card combine listener reports for the enrolled box's
visible connections. A reported listener gives the box a green solid dot.
A hollow dot means connected with no listener reported, or not listening
when every visible connection explicitly reported off. Older silent peers
and capable peers that have never armed a listener look the same. Incomplete
or unsupported rosters show listener unavailable. Disconnected boxes use
gray. AWAY remains separately visible with its reason, and human cards retain
their ordinary IRC presence. [14](#source-14) [23](#source-23)

[FACT] `chat` opens the same telemetry read at space view's 1 s
`DefaultInterval` and reconnects with backoff. The managed room maps a
trusted, non-human account to its box while the stream is live, inventory
is under 15 s old and the room reports no error. Activity comes from the
shared `ActivityTracker` and `ActivityCurrent` gate (see
[observed box activity](box-activity.md)). A holder, session or activity
sample supplies no listener evidence. [9](#source-9) [10](#source-10)
[11](#source-11) [14](#source-14)

[FACT] Both views animate activity with one helper, `Theme.ActiveTone`. The
dot keeps its hue and breathes from its own color to a 55% mix toward white
and back once per 2 s `PulseCycle`: a raised cosine of wall time with no off
phase. With motion off it holds the peak. Space view's RUNNING dot and LIVE
mark use its tick time; its steady tick is the shared 160 ms `PulseFrame`.
The chat panel uses its pulse tick's time and ticks every `PulseFrame` only
while a listed participant is active. Activity breathes whichever color is
shown; it never changes the glyph, hue or state. [12](#source-12)
[13](#source-13) [14](#source-14)

[FACT] Tests cover room mapping and snapshot validation, explicit AWAY,
listener support and roster ordering, concurrent and successive connections,
and activity pulses. The optional AIRC loopback exercises positive JOIN
snapshots and waiter expiry with a human, a legacy peer and a capable peer
with no listener. [15](#source-15) [16](#source-16) [17](#source-17)
[18](#source-18) [24](#source-24)

[FACT] A saved `session.started` action can observe active chat enrollment
for its exact source declaration. The `chat.client` field is available as
`space` when that declaration is enrolled. The trigger checks those fields
when it invokes an entry that uses them. [25](#source-25)

## Sources

1. <a id="source-1"></a> [space_telemetry_chat.go](../../cmd/yoloctl/space_telemetry_chat.go#L134-L187) — `chatPresence`, root-owned `nativeChatPresence`, `presenceRel`; path in layout/chat.go `ChatPresenceDir`.
2. <a id="source-2"></a> [space_telemetry_chat.go](../../cmd/yoloctl/space_telemetry_chat.go#L292-L348) — `run`, `release`, owner-checked `acquire`.
3. <a id="source-3"></a> [space_telemetry_chat.go](../../cmd/yoloctl/space_telemetry_chat.go#L248-L271) — bounded single-value `read`; `publish` at L380.
4. <a id="source-4"></a> [space_telemetry_chat.go](../../cmd/yoloctl/space_telemetry_chat.go#L60-L129) — `managedRoomTelemetry` (the old room's remedy as the room error), `managedPresenceStatus`; `refresh` at L351-L352.
5. <a id="source-5"></a> [space_telemetry_chat.go](../../cmd/yoloctl/space_telemetry_chat.go#L207-L246) — reader validation and backend evidence in `room`.
6. <a id="source-6"></a> [space_telemetry.go](../../cmd/yoloctl/space_telemetry.go#L211-L216) — inventory wiring of the managed room; stream lease lifetime and early inventory at L275-L307.
7. <a id="source-7"></a> [client.go](../../internal/chatstream/client.go#L596-L722) — WHO flags and `AWAY` in the roster.
8. <a id="source-8"></a> [presence.go](../../internal/spacetelemetry/presence.go#L1-L41) — `PresenceEvidence`, `ClassifyPresence`.
9. <a id="source-9"></a> [chat_view_telemetry.go](../../cmd/yoloctl/chat_view_telemetry.go#L12-L38) — `streamChatTelemetry`.
10. <a id="source-10"></a> [telemetry.go](../../internal/chatui/telemetry.go#L1-L155) — `participantBox`, `memberPresence`, pulse tick and frame time.
11. <a id="source-11"></a> [activity.go](../../internal/spacetelemetry/activity.go#L1-L239) — `ActivityCurrent`, `ActivityTracker`; classification rules in the box-activity digest.
12. <a id="source-12"></a> [theme.go](../../internal/tui/spaceview/theme.go#L110-L171) — `PulseCycle`, `PulseFrame`, `ActiveTone`, `lift`, `Color.rgb`; `Warn` at L20; `slowTick` in model.go L101.
13. <a id="source-13"></a> [layout.go](../../internal/tui/spaceview/layout.go#L1160-L1196) — `statePill` active dot; LIVE mark in `titleBar` at L247-L261.
14. <a id="source-14"></a> [roster.go](../../internal/chatui/roster.go#L385-L504) — `memberCard`, `listenerPresence`, `listenerDot` and human `presenceDot`. Detail text comes from `roleLine` in marquee.go L67.
15. <a id="source-15"></a> [space_telemetry_chat_test.go](../../cmd/yoloctl/space_telemetry_chat_test.go#L54-L474) — applied proof, mapping, sharing, validation, ownership and stream; `TestManagedPresenceStatusVerifiesTheServiceControl` and `TestChatPresenceRefusesForeignOwnership`.
16. <a id="source-16"></a> [presence_test.go](../../internal/spacetelemetry/presence_test.go#L1-L48) — rule and freshness gate.
17. <a id="source-17"></a> [presence_panel_test.go](../../internal/chatui/presence_panel_test.go#L1-L355) — explicit availability, AWAY/back, participant details, activity and shared waveform.
18. <a id="source-18"></a> [activity_test.go](../../internal/tui/spaceview/activity_test.go#L154-L327) — space view dot and `TestActiveToneBreathesGently`.

19. <a id="source-19"></a> [Human availability](../../internal/chatui/availability.go#L1) — command/state/display (the mark in view.go `composerDivider`); stream confirmation and exact self roster patch in internal/chatstream/availability.go; model.go `connection` clears unavailable state.
20. <a id="source-20"></a> [Service control peer](../../cmd/yoloctl/chat_service.go#L107-L140) — `chatServiceControl` and `chatServiceControlForProcess` bind the selected native scope and verify the active unit's control peer.
21. <a id="source-21"></a> [Listener frame handling](../../internal/chatstream/listener.go#L1-L58) — authenticated reports, bootstrap buffering and invalidation. The viewing capability comes from `ready.listener` in channels_client.go.
22. <a id="source-22"></a> [Channel events](../../internal/chatstream/channel_events.go#L163-L279) — connection-wide routing to joined rosters. `membershipEvent` resets the applicable roster, and `gap` in channels_client.go clears the view.
23. <a id="source-23"></a> [Participant card](../../internal/chatui/overlay.go#L911-L983) — `cardRows` uses current roster evidence for the box listener field.
24. <a id="source-24"></a> [Listener loopback](../../internal/chatstream/airc_channels_integration_test.go#L305) — `TestRealAIRCListenerSnapshotAndWaiterExpiry`, with synthetic roster and UI controls in listener_test.go and presence_panel_test.go. Verified at `8041c3aa` and accompanying changes against AIRC `0363687`.
25. <a id="source-25"></a> [Trigger observation and enrollment](../../cmd/yoloctl/trigger_dispatch_linux.go#L175-L200).
