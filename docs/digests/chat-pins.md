# Shared message pins

Verification: `b52ff712a5766efd111a5df0ba6895fb58e2527b` and accompanying changes.

[FACT] The **Pinned** panel row opens pins across the human's readable channels
when the AIRC JSONL v2 ready object reports `channel_pin_reads`. The current
channel's group comes first and has a visible label and row accent. Other
nonempty groups follow in sidebar order. Viewing the list sends no JOIN.
A server that offers only `channel_pins` uses **Pinned in #name** for the
current joined channel and can retain that channel's revision-checked count
after closing. The all-channel total is available while the list is open after
all readable groups finish pagination. [1](#source-1) [6](#source-6) [7](#source-7)

A confirmed message whose scope has an affirmative pin observation shows the
mark `⊡` in orange at the end of its header, for everyone. The panel keeps
the keyboard's row in view. [10](#source-10) For a channel
operator, the pointer on any other confirmed message whose state is known
shows a blue `⊡` there; the message under the pointer is found again on each
frame, so rows that move under a still pointer take the mark with them. A click
on the mark, or a fresh press of Alt+T on the selected message (a held key acts
once), pins or unpins for an operator; anyone else's click on a pinned mark opens
**Pinned**. The bar under the composer says `Alt+T pin` or `unpin` and lists no
Pin or Unpin; the mark is never underlined. [2](#source-2) [11](#source-11)
The operator test uses the
current channel roster's account and nickname. The relay rechecks channel
access before forwarding each operation. AIRC determines actual authority
and acknowledges a mutation only after its effect. [1](#source-1) [2](#source-2)
[3](#source-3) [4](#source-4) [5](#source-5)

[FACT] The stream correlates queued pin requests with their server response
labels. A pin list or state snapshot reaches the model only as a complete
batch. A queued all-channel read can finish before its channel's self JOIN.
A broken mutation acknowledgement leaves the result uncertain, with
no automatic mutation replay. Pin updates and history observations apply
within the current chat link and joined channel. Invalidation clears older
states and the old list cursor, and prompts bounded state reads for
retained rows even with Pinned closed. If an older pending read fails, the
invalidation still gets its own refresh. A newer per-message observation
survives an older refresh. A ring gap clears pin state and pending replies
until membership is confirmed again. [3](#source-3) [6](#source-6)

[FACT] The list reads one 20-item page per candidate through the shared request
slot. A user's **More pins** uses only that channel's opaque cursor and takes
priority over unsent first pages. Groups appear as they arrive. A stale cursor
or invalidation refreshes its group. A transient failure offers a retry there.
A confirmed denial, kick, deletion or archive drops the affected data. A confirmed
join retries the first page of that channel after a denial. Closing the list
drops unsent pages. A group without live notices is observed as of its page
fetch and is read again on the next open. [3](#source-3) [6](#source-6)

[FACT] The native relay checks the current room, disk, authenticated human
and channel before forwarding each read. A verified channel denial completes
only the pending exchange and forwards zero bytes for that request. Loss of
stream identity still ends the stream. AIRC also checks its effective channel
read access on every page before producing a batch. [4](#source-4) [5](#source-5)
[12](#source-12) [13](#source-13)

[FACT] The rows show a sender, time and one-line snippet. Hidden format controls
are marked before clipping. Headings are outside the selectable rows. A pin
activates an exact channel and message lookup. An unjoined destination is
visited only on activation, and the visible channel changes after the exact
around-target page arrives. An expired target refreshes the group and keeps the
origin. Ordinary reference lookups, Back/Forward and drafts use the existing
chat view state. [7](#source-7) [8](#source-8) [9](#source-9)

## Sources

1. <a id="source-1"></a> [Channel stream readiness](../../internal/chatstream/channels_client.go#L111-L138).
2. <a id="source-2"></a> [Pin action, mark and operator check](../../internal/chatui/pins.go#L520-L609) — `pinnedMark`, `pinAction`, `pinMarkRuns`, `hoverPinMark`, `pinClick`, `changePin`.
3. <a id="source-3"></a> [Pin action admission and complete pages](../../internal/chatstream/pins.go#L130-L309).
4. <a id="source-4"></a> [Native channel grant at the relay](../../cmd/yoloctl/chat_stream.go#L127-L342) — `relayManagedChat`, `chatStreamOutput.refuseChannel`, `authorizeChatStreamChannel`.
5. <a id="source-5"></a> [Real AIRC channel read and revocation](../../internal/chatstream/pins_test.go#L232).
6. <a id="source-6"></a> [View scope, group scheduling and pin revisions](../../internal/chatui/pins.go#L123-L509).
7. <a id="source-7"></a> [List rendering and safe text](../../internal/chatui/overlay.go#L1218).
8. <a id="source-8"></a> [Activating a channel pin](../../internal/chatui/reference_lookup.go#L90-L145).
9. <a id="source-9"></a> [Expired entries](../../internal/chatui/reference_lookup.go#L285-L296).
10. <a id="source-10"></a> [Following the focused picker row](../../internal/chatui/overlay.go#L610-L617).
11. <a id="source-11"></a> [Drawing and clicking the mark](../../internal/chatui/transcript.go#L561) — `header`; `hoverRow` in hover.go; `pointerAt`, `transcriptAction`, `activate` in mouse.go; Alt+T and the bar's hint in model.go and view.go; tests in pins_mark_test.go and restyle_fable_review_test.go (held Alt+T, the mark after rows move, the back chip beside it).

12. <a id="source-12"></a> [Native pin refusal test](../../cmd/yoloctl/chat_stream_test.go#L152).
13. <a id="source-13"></a> [Per-request channel admission](../../internal/chatstream/protocol.go#L235) — `FilterChannelsWithPinRefusals`.
