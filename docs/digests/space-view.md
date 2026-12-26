# Live space view

Verification: `6e7df48d9682ee224e6a013066f45a710eae6f4b` and accompanying changes; scrollbar layout re-read at `85f67be08d8bceefb03db745cad123ea5bbade49` and accompanying changes; canvas.go anchors re-read at `3c7c5f354342cbee98ca04e980dc7d17a05cac06` and accompanying changes; re-read affected cited symbols when changing behavior. Attach-request feedback re-read at `01e0ad3e5c7020b0a153eaf1948795ce19925441` and accompanying changes.
Managed room detail re-read at `04094255ebefbfa3afebfb256521c6e89337e6ff` and accompanying changes; the old room's error at `017926b0a` and accompanying changes.
Updated worker and controller anchors checked at `eb2f9469` and accompanying changes.

[FACT] `space view [SPACE]` is a host-only command added beside export and
import; its positional completes running spaces. It refuses box operators and
non-terminal output. It reads with `--interval` (250ms to 10s, default 1s).
[1](#source-1) [2](#source-2) [3](#source-3) [26](#source-26)

[FACT] Data arrives on one long-lived internal read, `space.telemetry`: a
registered non-mutating, host-only operation handled before Cobra. Each
connection first runs the ordinary bundle/running-VM check, so the view never
boots a VM. Reads are not counted as active work, so the stream neither takes
the native lock nor delays drain. When the stream fails, the view reconnects
with 1–15s backoff and shows the error. A confirmed adapter stop displays
`STOPPED` with the exact `yoloctl space start SPACE` command. Retained cards
are marked last seen. A fresh inventory clears the stop, and sample metrics
stay last seen until a fresh sample. The view keeps checking during recovery.
[4](#source-4) [5](#source-5) [6](#source-6) [7](#source-7) [8](#source-8)

[FACT] The worker writes one JSON frame per line, each at most 4 MiB, and the
host decoder rejects any other version or shape. An inventory frame is sent
immediately and then every 5s: grants, defaults, the box resolver at
`RuntimeSummary` depth (each inventory with its own live-read allowance), each running box's observed container ID, effective
features and capabilities, the declared `privileged` setting, observed chat rooms, and the plan reading each box and each account's agents share, which every box card shows in a plan row ([shared plan readings](plan-sharing.md)). Account state leaves are refreshed every 30s. Unavailable boxes or
accounts carry an error and are never shown as empty. Sample frames carry raw
cumulative counters, and the host derives rates from consecutive samples; a
box's sample error drops its rates until two good samples follow.
Recurring inventory gives each holder build lookup a 500 ms attempt under
its caller. The separate PTY sample budget stays independent. [10](#source-10)
[9](#source-9) [10](#source-10) [11](#source-11)

[FACT] One `nerdctl inspect` returns each running box's ID, init PID, bridge IP,
start time and launch details, which `ClassifyRuntime` turns into
`runtime_mode`, its reason and `runtime_privileged` (any privileged signal). A
failed lookup or undecodable entry leaves the mode empty, never confined.
[12](#source-12) [33](#source-33) Counters are bounded no-follow reads of `/proc` and cgroupfs.
The sampled cgroup must be the workload pool's direct child whose name contains
the container ID; an unrelated cgroup becomes a per-box error.
[12](#source-12) [13](#source-13)

[FACT] Memory readings, their scales and labels, and when they count as current
are in [space view memory](space-view-memory.md). [32](#source-32)

[FACT] The CHAT row comes from the managed room's verified per-account
connection counts on its VM service. A room still on its old server box shows
the `space upgrade` remedy as its error instead.
Box features and network listeners never create a room.
See [chat presence](chat-presence.md).
[10](#source-10)
Clicking the managed room shows the VM service label (the old server box for
a room that still has to move), Unix sockets, connected enrolled boxes, and
human and other connection counts, or the room's error. [36](#source-36)

[FACT] The layout is a pure function from data and UI state to a cell canvas
with click targets. It uses four to one card columns from 160/120/80 columns,
and a compact list below 48. It never exceeds the terminal dimensions; below
20×7 it shows a resize hint. The dashboard scrolls only vertically. Overflowing content reserves the
rightmost column for the scrollbar, keeping the VM frame intact. The title
and footer keep the full width. [35](#source-35) Cards show `yolo.*` items as raised pills, with the operator
capability in a warning color. A feature that grants its same-named capability
shows once, as the capability. Members of a chat room share a colored corner
marker; hovering the room highlights its members. A declared or evidenced
privileged box gets a first warning pill, `▲ privileged`, suffixed
`· running confined` or `· runtime ?` when a running container's mode differs
or is unknown, and `▲ privileged runtime · declared confined` for an undeclared
box with any privileged signal; other boxes stay unmarked. Narrow cards and the
compact list drop the suffix. Hovering it explains it; a click opens
`box inspect`. [14](#source-14) [15](#source-15) [16](#source-16) [34](#source-34)

[FACT] When they fit, the space's counts and VM uptime join the title row,
in words and then as bare counts; otherwise they open the body. The title
row, or the resize hint, is the first row: explicit RGB black across the full
width in every theme, in the dark palette's colors. There the operator
warning and the privileged-box count are bold warning-colored text, not red
pills, in words from 90 columns when the row has room and otherwise as bare
counts, never cut off. [31](#source-31) The VM frame
is labelled `<space> · <backend> VM`, right-aligned, shortening the name
before pipe arrows; only the space name is bold. The box legend precedes
the CPU graph and aligns its markers with the graph fill. Chat counters,
room markers and help share the `◈` icon with native chat. Agent icons take a
two-column slot, as in the tab strip. RUNNING dots show
[observed activity](box-activity.md). [14](#source-14) [27](#source-27) [28](#source-28) [29](#source-29) [30](#source-30)

[FACT] Popup overlays erase whole wide graphemes at their edges, preserving the
canvas's cell count when a host path contains wide text. [16](#source-16)
[24](#source-24)

[FACT] Clicking a box attaches. A stopped box, a container without a live
session, or an undeclared container first asks for confirmation, because
`box attach` would start it. A lost or invalid box opens inspect instead. In a
plain terminal, the view hands the terminal to `box attach` and resumes after
detach. [17](#source-17)

[FACT] Inside the TUI, `space view` and native `chat` alone may request new
attach tabs through the private channel; space view sends plain requests.
Eligible lifecycle panes use that framing only for retained resume-target
metadata, which cannot open a tab.
The view sends `{op, space, box}` lines on it. The TUI accepts only `attach`
with valid names. It focuses an existing attach, fills an empty pane in the
requesting tab or opens a new tab. Space view reports a request write failure.
The host owns the response to a written request. A request written just before
the view ends still arrives; the view's end never waits for the UI to take it.
Children of the view never inherit that channel or the session channel.
[18](#source-18) [19](#source-19) [20](#source-20) [2](#source-2)

[FACT] Other items open popups that run the same binary with the matching
command's `--json` output: `account show`, `box inspect`, `agent show`,
`feature show`, `capability show` and `port list`. The VM, data disk, workdirs, grants and rooms
render live from the stream. The system and data disk band, its warnings and
`space storage` are in [VM disks](space-view-disks.md). While a popup is open, only it reacts: the
dashboard behind ignores hover and keys, and a click outside only closes it.
A published TCP port can be opened on the host unless `seams.browser` is off.
[21](#source-21) [17](#source-17) [2](#source-2)

[FACT] The agent popup shows profile literals under Default env and launch
requirements under Required env. [37](#source-37)

[FACT] Tests cover parsers and confinement, frame bounds, stream ordering and
room derivation. They also cover layout at every width, clicks, confirmation,
popups, privilege pills and the tab channel through a PTY child. The inspect
fixture follows the source launch contract, not a live capture. These automated tests use fixtures
and local PTYs; they do not establish live-VM or proxy-confined chat coverage.
[22](#source-22) [23](#source-23) [24](#source-24) [25](#source-25)

## Sources

1. <a id="source-1"></a> [space_view.go](../../cmd/yoloctl/space_view.go#L31-L153) — `newSpaceViewCmd`, `runSpaceView`.
2. <a id="source-2"></a> [space_view.go](../../cmd/yoloctl/space_view.go#L157-L258) — `streamSpaceView`, `runViewCommand`, `viewChildEnv`.
3. <a id="source-3"></a> [controller_lifecycle.go](../../cmd/yoloctl/controller_lifecycle.go#L31) — host-only registration.
4. <a id="source-4"></a> [controller_internal.go](../../cmd/yoloctl/controller_internal.go#L146-L147) — `space.inventory` and `space.telemetry` registry entries.
5. <a id="source-5"></a> [controller_views.go](../../cmd/yoloctl/controller_views.go#L352) — typed internal views.
6. <a id="source-6"></a> [controller_deploy.go](../../cmd/yoloctl/controller_deploy.go#L131-L150) — `checkControllerSpace`.
7. <a id="source-7"></a> [server.go](../../internal/controller/server.go#L268-L294) — reads are admitted without active-work accounting.
8. <a id="source-8"></a> [run.go](../../internal/tui/spaceview/run.go#L21-L79) — `Run`, `keepConnected`.
9. <a id="source-9"></a> [telemetry.go](../../internal/spacetelemetry/telemetry.go#L27-L267) — frame types, limits and decoder.
10. <a id="source-10"></a> [space_telemetry.go](../../cmd/yoloctl/space_telemetry.go#L29-L84) — cadences, telemetry inventory and the holder stats attempt (managed room at L216, launch evidence at L209–L212, shared plans at L185–L199) and `streamTelemetry` (L277-L307); `telemetryBoxes` in plan_share.go starts each inventory's live-read allowance.
11. <a id="source-11"></a> [data.go](../../internal/tui/spaceview/data.go#L1) — host rates, history and transitions.
12. <a id="source-12"></a> [runtime_state.go](../../internal/container/runtime_state.go#L31) — `RuntimeStates`; shared `inspectEntry` decoding in `container.go` at L862-L899.
13. <a id="source-13"></a> [collect.go](../../internal/spacetelemetry/collect.go#L14-L193) — bounded reads, `Sample`, `BoxCgroup`.
14. <a id="source-14"></a> [layout.go](../../internal/tui/spaceview/layout.go#L108-L173) — breakpoints and `render`.
15. <a id="source-15"></a> [layout.go](../../internal/tui/spaceview/layout.go#L1346) — `yoloRow`; `chatRows` at L1020.
16. <a id="source-16"></a> [canvas.go](../../internal/tui/spaceview/canvas.go#L1) — cell canvas and fitting.
17. <a id="source-17"></a> [model.go](../../internal/tui/spaceview/model.go#L612-L721) — `mouse`, `activateBox`, `attach`.
18. <a id="source-18"></a> [tab_requests.go](../../internal/tui/tab_requests.go#L31-L110) — request handler and validation.
19. <a id="source-19"></a> [session.go](../../internal/tui/term/session.go#L289-L442) — request channel for a tab child: its reader in `Start`, its end in `pump`.
20. <a id="source-20"></a> [tabrequest.go](../../internal/termio/tabrequest.go#L19-L281) — request wire format.
21. <a id="source-21"></a> [popup.go](../../internal/tui/spaceview/popup.go#L69) — popup loading and JSON decoders.
22. <a id="source-22"></a> [telemetry_test.go](../../internal/spacetelemetry/telemetry_test.go#L1) — parser, room and collector tests.
23. <a id="source-23"></a> [space_telemetry_test.go](../../cmd/yoloctl/space_telemetry_test.go#L1) — stream tests.
24. <a id="source-24"></a> [view_test.go](../../internal/tui/spaceview/view_test.go#L1) — layout and interaction tests.
25. <a id="source-25"></a> [tabrequest_test.go](../../internal/tui/term/tabrequest_test.go#L1) — PTY child request test.
26. <a id="source-26"></a> [completion.go](../../cmd/yoloctl/completion.go#L91) — running-space completion.
27. <a id="source-27"></a> [layout.go](../../internal/tui/spaceview/layout.go#L182) — `titleBar`, warnings and row fitting; `summaryChips` L640, `frameTop` L848, `vmLabel` L881, legend in `gauges`.
28. <a id="source-28"></a> [model.go](../../internal/tui/spaceview/model.go#L247-L256) — `agentIcon` two-column slot.

29. <a id="source-29"></a> [Shared visual helpers](../../internal/tui/spaceview/visual.go#L9) — `ChatIcon`.
30. <a id="source-30"></a> [Layout regressions](../../internal/tui/spaceview/view_test.go#L599) — `TestVMFrameNamesTheSpaceRightAligned`, `TestLegendPrecedesTheCPUGraph`.
31. <a id="source-31"></a> [First row](../../internal/tui/spaceview/theme.go#L94-L108) — `FirstRowBG`, `FirstRow`; `putFirstRow` in canvas.go L228; first_row_test.go `TestFirstRowIsBlackInEveryState`, `TestFirstRowOperatorWarningStaysDistinct`.
32. <a id="source-32"></a> [Space view memory readings](space-view-memory.md) — VM, pool and box memory presentation.
33. <a id="source-33"></a> [privileged.go](../../internal/agentbox/privileged.go#L76-L143) — `ClassifyRuntime`; `TestParseRuntimeStatesCarriesLaunchEvidence` in `runtime_state_test.go` at L62, `TestTelemetryInventoryCarriesPrivilege` in `space_telemetry_test.go` at L319.
34. <a id="source-34"></a> [layout.go](../../internal/tui/spaceview/layout.go#L1410-L1435) — `privilegeMark`, `privilegedPill`; hover in `hint`, compact chip in `compactBody`, click in `popup.go` at L187; `privileged_test.go` and its `privilegedFixtureModel` in `fixture_test.go`.

35. <a id="source-35"></a> [Scrollbar layout](../../internal/tui/spaceview/layout.go#L124) — `Model.render`, `builder.scrollbar`; `TestScrollbarHasOwnColumnBesideVMFrame` in view_test.go.
36. <a id="source-36"></a> [Managed room detail](../../internal/tui/spaceview/popup.go#L942-L966) — `roomLines`; `TestManagedChatRoomPopupShowsBackendAndConnections` in chat_room_test.go.
37. <a id="source-37"></a> [Agent popup](../../internal/tui/spaceview/popup.go#L243-L291) — `openAgent`, `agentLines` and the rendered rows, exercised by `TestClickAgentNameShowsAgent`.
