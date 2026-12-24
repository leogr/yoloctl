# Chat participant model and effort

Verification: `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; kept values across failed or missed reads at `7347d60dd0dc7af0eef615736c72e73ef3df6db8` and accompanying changes; card-only panel re-read at `eddfb42a14f31c9f8d85069f2a861931367da86d`; 10 s reads, Version row and reporter hint `f28bf6f93e5c002fd127e67c6c671c7aadc5bad2` and accompanying changes; state row `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; re-read cited sources when changing behavior. Shared-source anchors checked at `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; the telemetry sentence re-read at `f57e5f5bfc8200dfc4e7ca47de8cd9916abcdb60` and accompanying changes. Catalog scheduling re-read at `a986a244c797978a7029ea019dda11f184bf0b5d` and accompanying changes. Member report display and action proof re-read at `2d4f3f548` and accompanying changes.

[FACT] A roomy Participants panel's card detail line is exactly
`Model (effort) · away reason`, such as `Opus 5.5 (max) · reviewing C`, below
the name row. Each part is left out when uncertain, so the line may be empty. It never shows the agent type, `none`,
an `unverified` label, a staleness marker, the context window or an effort
without its model. A trusted human's line instead reads
`human`, then any away reason. The model comes first, so a
narrow panel truncates the away reason. The model reads as the
name its report or the agent's own list gives it; without one, four known Claude IDs get
friendly names and others stay raw. Each is sanitized to one line of at most 64 cells. Nothing is inferred from an agent name, a provider default
or launch arguments. [1](#source-1) [2](#source-2) [6](#source-6)

[FACT] The line shows a model only while it is an agent observation and the
values are current: they were read within the last two minutes. A failed read,
or a transient report miss (`Unread`) for the same directly observed holder,
keeps the last good values on the line and in the card, whose Evidence row
names the miss. The panel omits values older than two minutes; the card marks
their read stale. A
replacement, missing holder identity or absent report clears the prior values on a successful inventory. An explicit other-build answer preserves the legacy marker token, or the new marker association when the container run still matches, retaining the reported state and wait tag across a controller update. [19](#source-19) A stopped holder shows the dated last-launch sample when available. [12](#source-12) Every participant is a two-row card, also when the
panel scrolls. The details card keeps
its Identity (`agent` or `human`, omitted when unconfirmed) and Agent rows, shows
each observed raw value with its report (status line, hook, or a read of the
agent's own server for Codex), a Context row
(`84k of 200k, 42%`, or `40k used` without a size) when available, a State row and wait tag ([agent state](agent-state.md)), Plan and Session rows ([shared plan readings](plan-sharing.md)), then an Evidence row (read time, or `stale:` with the
failure or last read time) and why a value is missing. Without observed values it has none of these rows; a disconnected
participant's card omits the channel role. Help says unknown or
stale values are left out. [1](#source-1) [2](#source-2) [6](#source-6)

[FACT] Hovering a participant whose card detail line is clipped scrolls only
that line, one grapheme per step: a 600 ms hold, 120 ms steps until its end
shows, a 1 s pause, then back to the clipped start while still hovered. An
ellipsis marks text cut on either side; each frame keeps the line's width and
splits no grapheme. Fitting or empty lines, hidden panels and lines with under six cells to move never start a tick.
One chain carries a generation bound to the channel, participant, text and
width: any update that changes them (another hover, a press, resize, modal,
channel switch or new label) resets it, and an older tick does nothing; moving
between a card's two rows keeps it. Terminals report no pointer leave, so a line
keeps scrolling while the last reported pointer stays on it. With NoMotion, or a
line too narrow to scroll, nothing moves and the footer hover hint names the
full line (an empty one adds nothing); a notice keeps priority. [9](#source-9) [10](#source-10)

[FACT] One worker reads values with one finite `box.inventory` request (5 s
bound) at connect and reconnect, after a membership change and every 10 s
(`agentsRefresh`); the [trusted catalog](chat-channel-view.md) keeps its one-minute
fallback. A newer managed room inventory can prompt a read sooner. A Claude
or agy change therefore shows within about 10 s. A Codex in-app change
without a hook still waits for the controller's minute-throttled daemon
refresh ([Codex refresh read](codex-refresh-read.md)), which these reads only
wake. The times are nominal: admission or failed reads can delay them. Requests coalesce; a read made while the trusted catalog
moved to another room, disk, account or generation is discarded and repeated,
and the view also drops a read tagged with another session (one that a
reconnect or an accepted catalog overtook). A reply whose engine could not list the boxes (their
runtime unavailable) is a failed read.
A failed read keeps earlier values; a successful one replaces them all except a
box it marked `Unread` with the same directly observed holder and box identity,
which keeps its earlier values and their read time. Values are keyed by the trusted catalog's immutable box ID of
non-revoked members, so a same-name box with a new ID gets none.
[3](#source-3) [4](#source-4) [5](#source-5)

[FACT] The controller includes the box's model, effort, version, context,
state, session totals and report read result in the inventory reply. The
member display consumes those reports for a running box and session with
`Live=current` and `ok` health. After a [gap](agent-reports.md) it shows only
model with effort, context and session totals, each when a status line of this
read brought it; the state stays out. Historical groups carry their own report times.
The stopped roster dates the selection itself. A compact fallback gives
the latest report time across groups. [20](#source-20) Stopped activity never provides a live wait. Assignment and action proof remain independent of model evidence. [16](#source-16) [17](#source-17) [18](#source-18) An unreadable read
is unavailable. The time of a model report does not age it; the read
time does. Model and effort come from one complete selection read. Launch
arguments yield no observations. Model, effort, context, version and plan
never come from the space telemetry stream, which chat reads only for
[box activity](chat-presence.md). Pi’s bound holder snapshot supplies its
failure state. A read that confirms no failure clears the label even if the
ordered reports are unreadable. When neither source can be read, Chat keeps
the label only for the same directly observed holder within the freshness
window. [3](#source-3) [5](#source-5) [7](#source-7) [12](#source-12)
[13](#source-13) [14](#source-14)

[FACT] Terminal waits in Your call require separate recorded-launch and
report-generation proof, including the holder match in the existing action
checks. A transient display retention can retain a previous wait for action
only when that recorded-launch identity still matches the new read. See
[exact session attachment](exact-session-attach.md). [3](#source-3)
[12](#source-12) [15](#source-15)

[FACT] The card has a Version row, the agent CLI's version with the report
that carried it (a status line, or a query of the agent's own server), under
the same report-read rule and stale Evidence as model and
effort. The panel line never shows it. A readable running box with health
`no-report`, whose profile declares an account status line reporter (agy),
gets a tentative hint as its card Note, shown whole even when the card has no
other row. The hint says the reporter may be off for the account and gives the
explicit step: stop every box using that account, then `yoloctl account observe
ACCOUNT AGENT --enable --space SPACE`. Nothing is enabled. Other empty cards stay
empty. [1](#source-1) [3](#source-3) [11](#source-11)

[FACT] Claude boxes report through the reporter their profile requires; a box
created before it reports after its next recreate, a print-mode session never.
Codex boxes report through their hook reporter ([Codex reporter](codex-observation.md)). [1](#source-1) [8](#source-8)

[FACT] The same view reasons `model_differs` and `model_drift` render a warning `!` and a neutral `≠`, including together with a real wait. The two-row card budgets the marks before the name and moves wait words to row two when needed. Failed, stale or unreadable reads withhold comparison marks, including retained display copies. [16](#source-16) [17](#source-17) [18](#source-18)

## Sources

1. <a id="source-1"></a> [Runtime display](../../internal/chatui/runtime.go#L18-L499) — `AgentRuntime`, `RuntimeValue`, `SourceHook`/`SourceStatusLine`/`SourceQuery`, `RuntimeContext`, `modelNames`, `agents`, `runtimeStale`, `runtimeSummary`, `reportedBy`, `tokens`, `RuntimeContext.text`, `runtimeRows`; card rows in overlay.go `cardRows` L913; Help row in overlay.go L155.
2. <a id="source-2"></a> [Participant detail line](../../internal/chatui/roster.go#L386-L477) — `memberCard`; the line from `roleLine` in marquee.go L67; `agentBox` in runtime.go; model-first truncation and scrolled cards in presence_panel_test.go `TestParticipantAwayDetails` L160.
3. <a id="source-3"></a> [Participant runtime](../../cmd/yoloctl/chat_participant_runtime.go#L15-L213) — `chatParticipantRuntime`, `participantRuntime`, `reportIdentity`, `observedRuntime`.
4. <a id="source-4"></a> [Serial reads](../../cmd/yoloctl/chat_view.go#L655-L837) — `refreshAgents`, `agentsLoop`, `loadAgents`, `adoptCatalogFor`.
5. <a id="source-5"></a> [Host regressions](../../cmd/yoloctl/chat_participant_runtime_test.go#L150-L274) — box IDs, observed values with sources and context, launch arguments ignored, superseded and failed reads, and the `Unread` marker in `TestObservedRuntimeUsesBoxReports`.
6. <a id="source-6"></a> [UI regressions](../../internal/chatui/ui_package_test.go#L506-L703) — `cardRole`, `TestParticipantsShowObservedModelAndEffortOnly`: every line case, banned panel words (context included), stale and failed reads (kept within two minutes), sources and the Context row, effort-only, no-report, unverified and disconnected cards; `TestRuntimeContextText`.
7. <a id="source-7"></a> [Observation regressions](../../cmd/yoloctl/chat_participant_runtime_test.go#L23-L216) — `currentObservation`, `values`, `TestObservedRuntimeUsesBoxReports`.
8. <a id="source-8"></a> [Claude reporter](claude-reporter.md) — the required status line and hook reporter.
9. <a id="source-9"></a> [Hover scrolling](../../internal/chatui/marquee.go#L13-L237) — `marqueeHold`/`marqueeStep`/`marqueeEnd`/`marqueeMin`, `hoveredLabel`, `marqueeSteps`, `marqueeWindow`, `roleText`, `settleMarquee`, `marqueeAdvance`; `cardWidth` set in roster.go `participantRows` L280, the footer fallback in hover.go `hoverHint` L277-L280, the update hook in model.go L906-L908 and L1007-L1008.
10. <a id="source-10"></a> [Hover regressions](../../internal/chatui/marquee_test.go#L88-L319) — injected ticks: fitting, clipped and empty rows, delays, width, true suffix, invalidation and stale ticks, compact/NoMotion/narrow, CJK, combining and ZWJ graphemes.
11. <a id="source-11"></a> [Version and hint regressions](../../internal/chatui/participant_version_test.go#L1) — card Version row, stale card, hint-only empty card; chat_participant_runtime_test.go `TestParticipantRuntimeCarriesTheReportedVersion`, `TestReporterHintOnlyForAnAccountStatusLineAgentWithoutReports`, `TestAgentsLoopReadsEveryIntervalAndStopsOnClose`; `reporterHint` in chat_participant_runtime.go.
12. <a id="source-12"></a> [Kept values](../../internal/chatui/runtime.go#L240-L300) — `agents`, `mergeRuntime`, `runtimeStale`, `AgentRuntime.Unread`; cmd/yoloctl/chat_participant_runtime.go `reportsUnreadNote`; `TestRefreshKeepsLastGoodValues` and `TestReportRetentionDoesNotRetainLaunchProof` in runtime_keep_test.go.
13. <a id="source-13"></a> [Pi participant regression](../../cmd/yoloctl/chat_participant_runtime_test.go#L51) — `TestChatPiFailureUsesCurrentHolder`.
14. <a id="source-14"></a> [Inventory report projection](../../cmd/yoloctl/controller_views.go#L30-L73) — `boxReportView`, `boxReportedValues`, supplied by `boxInventoryView` in plan_share.go L59–80.
15. <a id="source-15"></a> [Exact action waits](../../internal/chatui/yourcall.go#L345-L381) — `terminalRows` consumes the separate wait state and launch proof.

16. <a id="source-16"></a> [Participant projection](../../cmd/yoloctl/chat_participant_runtime.go#L86-L216) — `participantRuntime`, `historicalReport`. Re-read on `b2a4c8191` and accompanying changes.
17. <a id="source-17"></a> [Runtime](../../internal/chatui/runtime.go#L273-L479) — `comparisonReasons`, `runtimeRows`, `mergeRuntime`. Re-read on `b2a4c8191` and accompanying changes.
18. <a id="source-18"></a> [Roster](../../internal/chatui/roster.go#L398-L482) — `memberCardContent`. Re-read on `b2a4c8191` and accompanying changes.

19. <a id="source-19"></a> [Holder association](../../internal/boxstate/boxstate.go#L736-L765) — `acceptHolderStats` preserves a proven other-build association. `TestHolderAfterControllerUpdateKeepsProvenAssociation` in internal/boxstate/boxstate_test.go and `TestChatWaitingReportSurvivesControllerUpdate` in cmd/yoloctl/chat_participant_runtime_test.go. Checked on tree `010bab544c0e` and accompanying changes.
20. <a id="source-20"></a> [Dated roster](../../internal/chatui/runtime.go#L315-L352) — `runtimeSummary` and `historicalSummary`, with the width choice in roster.go L478–482. Verified with the changes on tree `175ecfa98aec`.
