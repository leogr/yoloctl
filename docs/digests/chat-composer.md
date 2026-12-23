# Native chat composer

Verification: `6e7df48d9682ee224e6a013066f45a710eae6f4b` and accompanying changes; re-read affected cited symbols when changing behavior. The away mark re-read at `95a060d4179873739dd9af959ba996da0f784924` and accompanying changes.

[FACT] Enter submits once; Alt+Enter, Shift+Enter or Ctrl+J insert newlines.
An Enter that the terminal reports as a key repeat does nothing in the chat
view, so one held in a dialog, on an action or on Reopen never sends the draft.
Pastes and the live screen under Act here keep theirs.
Bracketed paste never submits; committed text cannot impersonate shortcuts. The
editor keeps newlines, tabs and indentation, normalizes CRLF/CR to LF, rejects
invalid UTF-8 and strips other controls. Movement and deletion use pinned ANSI
grapheme boundaries. Ctrl+A/E/K/U/W/Y edit lines, kill and yank;
Ctrl+Z/Ctrl+Shift+Z undo and redo. Vertical movement shares the rendered wrapped
layout. Drafts default to 64 KiB (at most 1 MiB, 8192 lines); oversized edits
fail atomically. Undo keeps at most 64 snapshots/4 MiB. [1](#source-1)
[2](#source-2) [3](#source-3)

[FACT] A draft remains editable while pending. Confirmation clears it only if
its text and editor/reply revisions still match the submitted snapshot.
Rejection preserves it; uncertainty or disconnect prevents another send until a
receipt resolves the outcome or the person's Reopen connects again. The component never retries or reconnects automatically. A disconnected view
can explicitly reopen its stream without replacing the model. The draft and the
uncertain mark stay, and sending the same text again is a separate message.
[5](#source-5) A correlated full echo must also match the original text, and
only it confirms an uncertain message. Replay
overlap is deduplicated by message ID without counting as unread. Messages in
a rejoin's history after the last one the view held when continuity was lost
count like live ones; a first join's history counts none. [8](#source-8) When
disconnected, reconnecting, unjoined, deleted or resolving actions, empty draft
placeholders and the default footer truthfully display blocking status and draft
retention rather than advertising send, while local slash commands remain
executable. [1](#source-1) [4](#source-4)

[FACT] `/away [reason]` (default `away`) and `/back` control this human
connection, independently of the selected channel. Reasons are at most 200
UTF-8 bytes; `/back` refuses arguments. Pending/refused/uncertain commands keep
the draft; confirmation clears only the unchanged origin draft, even after a
channel switch. The composer's top line shows `you: away`, pending or unknown
right after the filter chips (For me), independently of the panel, and the top
bar no longer does. It is drawn whole or not at all, before the source view
label, and gives way like the chips to the jump and the count; with Your call
open there is no composer line, so no mark. Settings and the exact self roster
entry include its reason. Typing/sending never marks back. Offline is
unavailable; explicit reconnect starts back with no replay. [6](#source-6)
[7](#source-7)

## Sources

1. <a id="source-1"></a> [Model and integration types](../../internal/chatui/model.go#L41) — messages, `Options`, `Update`, `submit`, `delivery`, `incoming`, `append`, `evict`; `key` drops a repeated Enter (`held_enter_test.go`).
2. <a id="source-2"></a> [Editor](../../internal/chatui/editor.go#L67) — bounds, `cleanInput`, grapheme editing and undo.
3. <a id="source-3"></a> [Draft layout](../../internal/chatui/render.go#L159) — `draftLayout`, shared by cursor and composer.
4. <a id="source-4"></a> [Composer readiness](../../internal/chatui/view.go#L838-L1120) — `composerStatus`, `inputRow`, `footer`.
5. <a id="source-5"></a> [Disconnected reopen](../../internal/chatui/reopen.go#L13) — `reopenOffered`, `reopenKey`, `reopen`, `reopenFooter`; `connection` in model.go marks uncertain delivery before explicit reconnect. `reopen_test.go` covers draft/reply/history retention, input priority, errors, duplicate activation and telemetry/deleted-channel exclusion.
6. <a id="source-6"></a> [Own availability](../../internal/chatui/availability.go#L1) — `availabilityCommand`, `availability`, `availabilitySummary`; `controlDone` in channels.go preserves the original draft.
7. <a id="source-7"></a> [Away mark](../../internal/chatui/view.go#L697-L726) — `withChip` in `composerDivider`; `TestTheAwayMarkSitsBesideForMe` (120 to 28 columns), `TestTheAwayMarkGivesWayToTheJump`, `TestTheAwayMarkFollowsTheFilterAndPrecedesTheSourceLabel` `TestPendingAwayAndBackShowOnTheComposerLine` and `TestYourCallHidesTheAwayMarkUntilItCloses` in away_mark_test.go.
8. <a id="source-8"></a> [Join history](../../internal/chatui/latest_history.go#L55) — `applyLatestHistory`, `breakHistory` keeps `missedAfter`; `countArrival` in model.go; `TestMessagesMissedWhileDisconnectedAreUnread`.
