# Chat message references

Verification: `88971b185d6b7e9a7e33c16325d90c48c477f33c` for the reference codec. Correlated history windows were checked at `1e70704ce` and accompanying changes. Keeping the exact reference within the history window verified on `ef57db875d05d2ce3c782e230946cad7d4497bc5` and accompanying changes.
Unloaded lookup verified at `0398f1f6638de276139c93675958ecade7782073` and accompanying changes.
Table-cell previews and the author hover verified at `7902b51f738497843021b1df3223424229044350` and accompanying changes.

[FACT] In prose, a shared reference is `m:` plus exactly 22 base64url
characters whose decoding is a server ID's 16 bytes in display order and
re-encodes to the same text, or `msgid:` followed by a lowercase canonical UUID
(the server's message ID form). Each must stand alone: neither follows a
nickname byte; `m:` is not followed by a base64url byte or `=`, and `msgid:`
not by a nickname byte. Padded, aliased, partial, uppercase or other-alphabet
forms stay plain. Inline code, fenced code and source mode leave references
inert. A matching explicit `m:` label and destination displays one token
with a message action in Chat and inert text in Follow. A descriptive label
keeps the target once in parentheses, with only the target actionable in Chat.
Reference-like aliases and malformed or control-tainted message links remain
inert. Message URIs never request file admission. Distinct explicit occurrences
keep distinct actions even for adjacent equal IDs. [16](#source-16) The strict
codec is shared with the choices outcome parser and passes the packaged AIRC
source's byte-identical vector file. [17](#source-17)
[1](#source-1) [5](#source-5) [8](#source-8)

[FACT] A click on a reference or a reply label selects the message with exactly
that ID among those loaded in the current channel view, leaves follow mode and
anchors it. Otherwise, when another open channel view has that ID loaded, the
click selects that channel as a person does (`selectChannel`: at once when
joined or deleted, else the ordinary typed join) and selects the message there.
When a join is needed, the message travels with that join intent and is shown
only by its own switch; a refused, uncertain, superseded or never-started join,
a part, a new stream or a move elsewhere before confirmation drops it, so a
later ordinary selection keeps that channel's reading position. A loaded target
a [message filter](chat-filter.md) hides first shows all messages. A deleted
channel's retained history still navigates, read-only.
[2](#source-2) [5](#source-5)

[FACT] A click on a message the chat does not hold tries the current joined
channel first, followed by the other channels joined at click time in catalog
order. Each gets one serialized `AROUND msgid=… 1` query through the existing
typed history stream. The first exact record from a completed, correlated batch
names the channel the jump then fetches its page from. The exact target
stays in the page when the window count or byte budget shortens it. Nothing
changes on screen before that page arrives. Hover is local. Each channel must
return a definite miss before the view reports absence in joined channels.
Refusal, a mismatched ID or transport failure stops the search. Opening another
panel cancels it. Switching or leaving the source channel or reconnecting also
discards its intent. The click preserves highlighted text.
[11](#source-11) [12](#source-12)

[FACT] A marked reference whose exact ID is held in this channel shows
in its place as one dimmed span, `↗ author: snippet…` (name cut to 16 cells,
the target's plain Markdown summary to 24 runes at grapheme boundaries); one loaded only in
another open channel shows as `↗ #channel · author: snippet…`. The span is the
reference's own click target. Both channels' held messages include the live
list behind an older page. Counts and edge IDs of those lists update the
visible previews. Visible references without a held target can also
preview one exact AIRC lookup, the same request used by `airc show --channel`.
The current channel is tried first. After a definite miss, the next joined
channel is checked only while the current painted frame shows the reference in uncovered cells. The result never
adds a transcript row or pages history. It preserves the verified attachment and
artifact display metadata for the same summary as the held message. [15](#source-15) A failed,
refused or pending lookup, a self-reference and source view keep the token.
A matching confirmed reply from the local account can disable the
[question's choices](chat-quick-replies.md) in the reply's channel.
Hover names a preview's author and channel. [9](#source-9) [13](#source-13) [14](#source-14)

[FACT] In a table cell a preview takes exactly the token's display width (24
cells for `m:`, 42 for `msgid:`), padded with spaces: `↗ name: message`. The
message keeps the cells it needs, up to 10. The name (another channel's name
for a cross-channel target) gets the rest and is cut in the middle, keeping
start and end, only when it would not fit. It shows only where the token is
drawn whole on one physical row of the table's layout with tokens: not split
over rows, not clipped by a closed row. It is an atomic replacement: the table
is measured and wrapped as if the token were there; padding at a short
preview's end offers no line break either. A table whose rows with previews
would still differ from its rows with tokens, or whose lines with previews
exceed its byte allowance (twice its source plus `TableSlack`, also when it
fits at its natural width), keeps its tokens. So a target that loads or leaves changes
only cell text, never the table's layout, widths, rows or row controls. Table
Quote yields the token. [9](#source-9) [13](#source-13)

[FACT] Previews in prose and cells share the cache rules that follow.
The target-independent lines stay cached; a substitution step records each
span's token, and the substituted lines are keyed on the previews they show,
so a target that loads, leaves or is renamed rebuilds that message on the
next frame, clearing a highlight with an end in it. Cell previews are also
rechecked when the width or the opened table rows change. A pointer inside a span,
also wrapped over rows, covers it whole; drag copy and Quote yield the token,
Alt+Y the original text. [9](#source-9) [10](#source-10)

[FACT] Nicknames start with a letter or `_`, so `@` followed only by digits is
not a mention. It is plain text: no style, hover hint, action or explanation;
it never opens a card or navigates. Named mentions and self-mention marking
resolve through the [mention identity resolver](chat-filter.md), which names no
one for `@N`. [1](#source-1) [3](#source-3) [6](#source-6) [5](#source-5)

[FACT] A selected message whose ID has the UUID form offers Copy reference. It
copies the ID's `m:` reference through the explicit Copy callback only when
`seams.clipboard` allows it. Pending messages and other ID forms have no such
action; running it explains why. [4](#source-4) [5](#source-5)

[FACT] The packaged AIRC named client names records, `reply=` targets and
confirmed sends by the same `m:` references; `--reply`/`show` take them or a
full server message ID and refuse local `@N`. Saved older records show the
reference or `unavailable`; saved pending batches and `read --again` keep their
bytes, so older numbers there stay plain text. Images built before this pin keep
`@N`. The native view's reference tokens use canonical IDs for copy and
navigation.
[7](#source-7) [8](#source-8)

## Sources

1. <a id="source-1"></a> [Body tokens](../../internal/chatui/body.go#L15) — `decorateTokens`, `refPrefix`, `compactRef`, `refID`, `msgidPrefix`, `messageID`, `nickByte`; shared `Linked` prevents overriding link targets.
2. <a id="source-2"></a> [Navigation](../../internal/chatui/mouse.go#L551-L676) — `activate`, `showMessage`, `selectLoaded`, `channelHolding`; channels.go `joinSwitch.ref` carries a deferred message with its join and `showJoined` shows it, `selectChannel` owns join admission.
3. <a id="source-3"></a> [Hover hints](../../internal/chatui/hover.go#L311-L319) — `actRef`; kinds in rows.go L5–L13.
4. <a id="source-4"></a> [Copy reference](../../internal/chatui/model.go#L1836-L2109) — `messageActions`, `runAction`; Help row in overlay.go L132.
5. <a id="source-5"></a> [Regressions](../../internal/chatui/reference_test.go#L22-L459) — `TestReferencesReachOtherOpenChannels`, `TestCrossChannelReferenceJoinsLeftChannel`, `TestCrossChannelReferenceEndsWithItsJoin`; shared vectors and unused bits, tokens, inert numbers, wrapped and missing targets, reply labels, copy, channels and deletion.
6. <a id="source-6"></a> [Nickname grammar](../../internal/managedchat/settings.go#L8-L20) — `ValidateNickname`; mirrored by `validNick` in chatui/overlay.go.
7. <a id="source-7"></a> [Packaged AIRC references](https://github.com/leogr/airc/blob/8a03beadfa18dfcc958711652547e1acdc3569c8/skills/airc/SKILL.md#L188-L196) — shared references, refused `@N`, full msgids; codec and saved-record presentation in `src/agent_session/reference.rs` and `state.rs` L319–593.
8. <a id="source-8"></a> [Shared vectors](../../internal/chatui/testdata/message-references.json#L1-L53) — byte-identical copy of AIRC `tests/data/message-references.json` (SHA-256 `ee5a9cc849c6c3b1a603fdc6aa390500b987876da734f9e79876969e0f47a0ed`); this component checks the canonical entries, AIRC also the opaque ones.
9. <a id="source-9"></a> [Previews](../../internal/chatui/preview.go#L23) — `previewLabel`, `previewLabelIn`, `loadedElsewhere`, `otherLoaded` (rebuild key in view.go), `previewKeys`, `substitute`, `refreshPreviews`; pure `ApplyReplacements`, `ReplacementBounds`, `ReplacementSourceMap` and `DisplayLine.CopyText` live in markdownview; transcript and selection remain chat-owned.
10. <a id="source-10"></a> [Preview regressions](../../internal/chatui/preview_test.go#L1-L160) — span, copy, click, Quote, loaded-only, table cell, source view, budget, later targets, rename, wrapped atomic span and hover; spans in `quoteFixtures`.
11. <a id="source-11"></a> [Unloaded reference search](../../internal/chatui/reference_lookup.go#L55-L190) — `lookupReference`, `nextReference`, `referenceResult`; cross-channel and invalidation tests in reference_lookup_test.go.
12. <a id="source-12"></a> [History lookup transport](../../internal/chatstream/channel_history.go#L95) — `wireRequest`, `finishHistory`, `historyRecord`; bounded batch controls in channel_lookup_test.go; chat_view.go maps the separate result.
13. <a id="source-13"></a> [Table-cell preview regressions](../../internal/chatui/preview_table_test.go#L1) — widths 30–140 open and closed with identical frames and preview only where the token is whole, the name rule, table Quote, cell ranges across load/evict/reload, the dropping guard, author hover; `previewCell`, `middleCut`, `keepTableShapes`, `baseRows`, `refAuthor` in preview.go.
14. <a id="source-14"></a> [Fetched previews](../../internal/chatui/reference_preview.go#L29-L214) — visible rows, correlated exact results, answer tracking, fallback and cache.
15. <a id="source-15"></a> [Exact lookup scheduling](../../internal/chatstream/channel_history.go#L35-L111) — one automatic lookup at a time, behind explicit history, same `AROUND msgid=… 1`.

16. <a id="source-16"></a> [Explicit message links](../../internal/chatui/file_links.go#L116) — `messageLinks` applies the existing destination denial before reference admission; `TestResumedMarkdownExplicitMessageReference`, `TestResumedMarkdownExplicitTargetsStayIntact`, `TestResumedMarkdownReferenceLabelAndOccurrences` in resumed_markdown_test.go; `TestTicketFollowSingleReference` in followview. Verified at `955262d06` and accompanying changes.

17. <a id="source-17"></a> [Shared reference codec](../../internal/msgref/msgref.go#L23) — `Decode`, `Encode`, `MessageID`; chat body.go and markdownview choice_outcome.go use it. Verified at `955262d06` and accompanying changes.
