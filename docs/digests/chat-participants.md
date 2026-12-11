# Native chat participants, settings and attachment

Verification: `6e7df48d9682ee224e6a013066f45a710eae6f4b` and accompanying changes; reconnect re-read at `eddfb42a14f31c9f8d85069f2a861931367da86d`; collapsible lists re-read at `e05d46a47654617a90ab791905dafbf7f8a9b000` and accompanying changes; reference clicks re-read at `0398f1f6638de276139c93675958ecade7782073` and accompanying changes; re-read cited sources when changing behavior. Chat wait lifetimes re-read at `df8bb23207bf44b3c42ac46aa4d023f59049f207` and accompanying changes. Panel on the left re-read at `47aa3f5b2f6dfd27f153cd79c1ce7a271824054f` and accompanying changes. Attach lookup chain re-read at `7b49e751b1c4b59b7c8daf4db1736881f0a4b7ce` and accompanying changes.

[FACT] Participants sort operators, voiced, then others, case-folded; observed
`@`/`+` modes, never inferred, precede names. The panel opens from 80 columns
at the left of the transcript (22 wide, 28 from 100, then a `│` divider),
keeping 48 transcript columns; every transcript click, hover and drag column
is counted from after that divider (`transcriptCol`). Narrower, Ctrl+P opens
the same panel, channels then participants, over the left of the transcript
(30 wide, or the whole width below 30), and Esc closes it. The panel owns
left and right clicks across all its painted cells, including blank rows. [20](#source-20)
Over Your call it shows while Ctrl+G has the keyboard on it. The wheel
over the panel scrolls its cards, also beside Your call and Pinned.
[17](#source-17) With multiple channels, the channel rail remains above
participants at both side-panel widths; under it come the server catalog's
notice when there is one, the `⏳ Your call` and `⊡ Pinned` rows and Manage
(`panelTop`, `viewRows`), and the participants heading carries
`N · K away` at 28 cells, or a dim `N online · K away` row under it at 22.
A click on a list's heading
(`▾ CHANNELS`, `▾ PARTICIPANTS`) collapses it to that heading and count (`▸`),
and the next expands it; Settings toggles each too. It lasts for the view.
[19](#source-19) Without a side panel, a single clickable channel strip sits
above the transcript and outside the participant overlay, including wide views
with participants closed. It preserves channel order, slides to keep the current
channel visible, abbreviates names, and shows unread/mention counts. A `+N`
entry covers hidden channels on either side, with their unread/mention
totals, and opens the panel. Only below the minimum chat size does it use vertical channel rows,
keeping the current channel visible and taking priority over the resize hint. Each participant is a two-row card (the glyph in its own color in a two-cell
slot and a space, with no tile behind it, then the mark, the name and the
presence dot; then an identity line under the name with model and effort for
agent boxes) whatever the room size; names line up whether the glyph is one
cell or two (`memberCard`, `memberIndent`). An away member with no reason shows `away`. A failure in the detail row
moves the away cue to the name row. A closing note shows only with room. When the cards do not fit, the panel
scrolls by whole cards below its fixed heading, with dim `▲ N above` / `▼ N more`
rows: the wheel over the panel moves one card, Alt+PgUp/PgDn (or Shift+PgUp/PgDn)
a page (the cards shown while more are below, so pages never skip one), and
nothing scrolls while every card fits; a panel left only its heading shows no card.
[1](#source-1) [16](#source-16) [17](#source-17) [18](#source-18)

[FACT] Roster changes (joins, departures, same-account nicks, operator/voice,
live topic, and /away and /back as "• name is away: reason" and "• name is
back") become display-only notice rows after the latest message and a blank
row; bursts within 10 s fold (never an away, which carries one person's
reason), the first snapshot after connecting is no change, and 200 are kept.
A connection reports the roster after NAMES (no accounts, nobody away) and
again after WHO (accounts and away flags), so away and back are changes only
between two rosters that both know the member's account: connecting writes
none, and a member without an account gets none. The person's own confirmation
precedes the new roster for each joined channel. The view keeps its previous
roster until that update, so the same comparison writes the person's line.
[21](#source-21) Another connection of an account that stays connected (a
second chat view) is neither a join nor a departure; the panel still lists each
connection. Notices follow the prior message only for scroll position: no
selection or mention mark, and clicks select nothing. [2](#source-2)
[8](#source-8)

[FACT] `/help` and `/settings` open Help and Settings; Ctrl+P or `/participants`
toggles Participants (no F1/F2; a host `palette_key: ctrl+p` takes that chord).
Settings shows the saved nickname from the identity map, signed-in account
(read-only), panel, view and
copy-on-select toggles, and read-only `seams.clipboard`/`seams.browser` naming
their config. Nickname saves are refused during an unresolved send or for the saved name; after
`SaveNick` succeeds the view requests one explicit reconnect, keeping draft,
reply and position, resending nothing. Reconnecting, the host ends `chat.stream`
and waits, reads `chat.status` and runs `chat.ensure` only when the server is not
ready (the same inspect-first open as `yoloctl chat`, `inspectOrEnsureChat`),
sends the new nick and identities, then streams again. After reconnect or a catalog refresh, current
author, panel, open card and suggestion labels use the new saved nickname;
the selected suggestion follows its account or command while listed, otherwise
its index is clamped. Retained presence notices keep their event-time text. [15](#source-15)
Bounded serial `box.inventory` reads add agent
glyphs and [model and effort](chat-participant-runtime.md). [4](#source-4)
[3](#source-3) [9](#source-9) [10](#source-10) [5](#source-5)

[FACT] Clicking a participant or author resolves by authenticated account only;
humans, unverified sessions and boxless members get an explanatory card. One
lookup runs at a time and stale answers open nothing; the host bounds
`chat.attach-target` ([lock-free](chat-settings.md), member ID only) to two minutes and
refuses it after a membership change. A running match attaches, a stopped one
asks first, a deleted, replaced or revoked member explains itself. Mentions open
only the card of the account they name ([identities](chat-filter.md)); shared `m:` or `msgid:` references and reply labels go to their message, fetching it when the chat does not hold it
([references](chat-references.md), [jumps](chat-jumps.md)). Attachment carries room, member and box IDs. Native `chat` tabs may send the TUI only complete guarded requests
(32-hex identities, valid names), `space view` tabs only plain ones; tabs are
reused only for the same guarded view (every guard equal; argument order and
spelling aside). A plain terminal runs the same guarded
`box attach`, then resumes. [4](#source-4) [5](#source-5) [6](#source-6)
[7](#source-7) [11](#source-11) [12](#source-12)

[FACT] Only the attach waits for the space lock. The lookup
(`resolveAttach` → `resolveAttachLookup` → `resolveAttachFrom`) takes no lock and uses the view
context with a two-minute fail-safe; the chat-opened `box attach` then waits for the exclusive space lock
like any attach: no deadline, polling every 25 ms, printing `Waiting for
another operation in space …; Ctrl-C cancels.` after 1 s, and cancelling on
its context. Verified live on 2026-10-28 with the opt-in test on a pre-release build:
the lookup answered in 194 ms while a declined `box recreate` prompt held the
lock. [5](#source-5) [13](#source-13) [14](#source-14)

## Sources

1. <a id="source-1"></a> [Participants](../../internal/chatui/roster.go#L17) — `sortedMembers`, `participantRows`, `scrollRoster`, `rosterShown`, `memberCard`; wheel routing `inRoster` in mouse.go, page keys in model.go `key`.
2. <a id="source-2"></a> [Presence notices](../../internal/chatui/presence.go#L53) — `observeMembers`, `addPresence`, `presenceRows`; `TestConnectingWritesNoAwayLine` in restyle_fable_review_test.go.
3. <a id="source-3"></a> [Keys and actions](../../internal/chatui/model.go#L1398) — `key`, `escape`, `runAction`, `append`, `pick`, `jumpToLatest`.
4. <a id="source-4"></a> [Overlays](../../internal/chatui/overlay.go#L443) — `savedNick`, `saveNick`, cards, `requestAttach`, `attachDone`, `attachResolved`; help/settings in the same file.
5. <a id="source-5"></a> [Host chat view](../../cmd/yoloctl/chat_view.go#L578-L1158) — `reconnect`, `loadAgents`, `resolveAttachFrom`, `chatAttacher`.
6. <a id="source-6"></a> [Tab requests](../../internal/termio/tabrequest.go#L40-L270) — chat guard fields, `ValidateChat`, `ChatAttachArgs`.
7. <a id="source-7"></a> [TUI requests](../../internal/tui/tab_requests.go#L1) — `tabRequestHandler`, `handleTabRequest`; `tab_requests_test.go`.
8. <a id="source-8"></a> [Interaction regressions](../../internal/chatui/polish_test.go#L1) — selection, attach, reconnect, presence, scroll.
9. <a id="source-9"></a> [Shortcut regressions](../../internal/chatui/microfix_ui_test.go#L13) — header, `/help`, `/settings`, Ctrl+P, drafts.
10. <a id="source-10"></a> [Host forwarding](../../internal/tui/microfix_ui_test.go#L135) — `TestChatCtrlPForwardsThroughHostInput`.
11. <a id="source-11"></a> [UI regressions](../../internal/chatui/ui_package_test.go#L71) — actions, jump, padding, lookups.
12. <a id="source-12"></a> [Lookup regressions](../../cmd/yoloctl/chat_participant_runtime_test.go#L183) — bound and recheck.
13. <a id="source-13"></a> [Attach lock wait](../../internal/spacelock/lock.go#L30-L61) — `AcquireWithWait`; the notice in cmd/yoloctl/space_operation.go L25-L32; the lookup in `resolveAttach`, `resolveAttachLookup` and `resolveAttachFrom` (chat_view.go L1011, L1040 and L1048), which calls the controller through `chatAttachTargetCall` (L1036).
14. <a id="source-14"></a> [Opt-in live lookup](../../cmd/yoloctl/chat_attach_lock_live_test.go#L54) — `TestLiveChatAttachTargetAnswersWhileSpaceLockIsHeld`; run recipe in scripts/smoke/README.md.
15. <a id="source-15"></a> [Nickname refresh](../../internal/chatui/overlay.go#L83-L90) — `refreshParticipantLabels` and suggest.go `refreshOpenSuggest` (L164–L192), called by `SessionMsg` (model.go L1172–L1216) and `catalog` (channels.go L483–L516); `TestNicknameSaveReconnectRefreshesOpenLabels` and `TestCatalogRenameRefreshesOpenCardAndSuggestions` in nickname_display_test.go; retained names in presence.go `observeMembers` and `addPresence`; the host reconnect in cmd/yoloctl/chat_view.go `reconnect` and chat_open.go `inspectOrEnsureChat`.
16. <a id="source-16"></a> [Scrolling regressions](../../internal/chatui/participants_scroll_test.go#L1) — `TestParticipantsScrollInsteadOfShrinking`, `TestParticipantsFitWithoutScrolling`, `TestParticipantsTinyPanelWithChannelRail`, `TestParticipantsPageKeysNeverSkip`: many participants at small heights, side panel and overlay, rail-squeezed panels, gap-free paging.

17. <a id="source-17"></a> [Channel layout](../../internal/chatui/view.go#L200) — `View`, `participantOverlay`, `compactChannels`; `inTranscript` and `transcriptCol` in mouse.go, Esc in model.go `escape`; `channels_narrow_test.go` — width, clicks, overlay and minimum-height coverage; `restyle_panel_test.go` — the panel on the left at 120, 100, 80 and 60 columns.

18. <a id="source-18"></a> [Compact channel strip](../../internal/chatui/channel_strip.go#L10) — `channelStrip`, stable visible window, unread/mention totals and picker overflow.

19. <a id="source-19"></a> [Collapsible lists](../../internal/chatui/roster.go#L1) — `panelHeading`, `toggleList`, `channelRail`, `panelTop`, `viewRows`, `participantRows`; panel_focus.go (Ctrl+G: `panelItems`, `focusPanel`, `panelKey`, `panelFollow`); view.go `hitPanelHead`; `panel_collapse_test.go`.

20. <a id="source-20"></a> [Right-click routing](../../internal/chatui/mouse.go#L244-L262) — `details`; `TestRightClickNarrowPanelOverAuthor` in restyle_review_test.go.

21. <a id="source-21"></a> [Own availability](../../internal/chatui/availability.go#L42) — `availability` and `TestOwnAwayAndBackRenderOnceInJoinedChannels` in availability_test.go. The stream order is in internal/chatstream/availability.go L61–83, `availabilityNumeric`. Verified at `d8e881d3ea922bd54b940db5654ea34319823582` and accompanying changes.
