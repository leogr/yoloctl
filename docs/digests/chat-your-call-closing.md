# Your call: closing a question

Verification: `ba3df60a9d467a3c66d5ed2adf7fb42b4b1cd163` and accompanying changes (Your call S2); restyle part 5 re-read at `856a69a53ffc78fd88d89e7b3573ea4dd018b66d` and accompanying changes.

[FACT] An answer no longer removes a question. This account's confirmed
reply to it (loaded in either list, or its delivery receipt alone) moves it
to **In resolution**: a dimmed group after the open questions, whose second
row says what the person replied, with no answer buttons. Pending, rejected
and uncertain sends change nothing. [1](#source-1) [2](#source-2) [5](#source-5)

[FACT] A close mark (`markdownview.ParseStatus`) names the question it
closes by its `m:` reference: one line, `done` or `dismissed` and the
reference; without one it is no mark. A confirmed mark anywhere in the
question's channel (a reply or not) closes exactly that question, and it
leaves the list, when the mark's authenticated account (never its
nickname) is the question's author, this account, a human member, or listed
for that channel in
`YourCallOptions.OperatorsEver`. Nothing fills that list yet. A close is
final: the first allowed close counts (by server time, then by place in
the channel, never by message ID), later replies (the person's included)
are discussion and do not reopen it, and a later mark for the same
question stays plain code. A mark is never an answer, whatever it replies
to, and a message with an image or a file is never a mark (one check for
every path, `closeMarkOf`). A witnessed close lasts the open chat, also once the question and its
mark left both lists and the question is loaded again. Answers and closes are remembered while the question stays
loaded, also once the reply itself left both lists. In the transcript such a
mark shows its reason and a `✓ Done` or `— Dismissed` chip with the
closer's name; a mark naming another message, a question not loaded in that
channel, or one its author may not close stays an ordinary code block.
[1](#source-1) [2](#source-2) [5](#source-5)

[FACT] **Close** and **Dismiss as not needed** follow Write a reply. They
send a `done` or `dismissed` mark naming the question's reference, as a
reply to it, through the answer's send path, and the question closes on the
room's confirmation. They also send on a question this account already
answered (In resolution): a mark is not a second answer.
[2](#source-2) [5](#source-5)

[FACT] A question shown only in a paged-back window that neither joins the
live list nor reached the newest history is **Status not known**: its own
group, its rows keeping their question, counted apart from the open ones (the
panel row reads `N?`, never 0 while some are not known; its hint has "N · M in
resolution · K not known"), with no answers. **Load newer messages**, on the
group's heading or in a question's detail, scans every not-known question
one after another (the host admits one waiting history request:
`yourCallScanQueue`, `nextQueuedScan`), a failed one staying not known: each
reads the messages after its question with the window's own page request,
one page at a time and without changing the displayed window. The first allowed close
and this account's latest reply that it meets are kept with the scan, so
they still count after the question left both lists and was loaded again. A reply of this account it meets also enters the transcript's
answered-once record, so no second answer is offered there. After a disconnect each channel may have an unread gap, as a reconnect
replays only the newest messages. A question held before the disconnect,
in the live list or a window, is Status not known until its scan reaches a
message received on the new connection. A scan left short reads on from
where it stopped. A replayed message already held means there is no gap,
and a question that arrived after the reconnect is not affected
(`reconnectGap`, `yourCallArrival`). It ends at
the live list or at an empty page. A failed page keeps the question not
known, and a retry resumes after the last message read.
[1](#source-1) [3](#source-3) [5](#source-5)

[FACT] In the channel a closed question shows `closed`, then `✓ Done` or
`— Dismissed` and the closer, where its answers were (`questionClose`, by the
first allowed mark; `closed` alone when only a witnessed or scanned close is
known), and offers no answer. [1](#source-1) [6](#source-6)

[FACT] Nothing about Your call is kept on this computer: the earlier local
Dismiss and its `chat/dismissed/<room>.json` files are no longer read or
written (existing files are left in place). Your call keeps only its room
and person (`chatYourCall`). A reconnect for the same room and person
keeps what this run saw; another room starts afresh, and questions loaded
under the earlier room are no requests. [2](#source-2) [4](#source-4)

## Sources

1. <a id="source-1"></a> [State](../../internal/chatui/yourcall_state.go#L1) — `messageStatus`, `mayClose`, `closingMark`, `shownClose`, `statusChipRow`, `questionStage`, `noteClose`, `closeMarkText`, `evidenceScan`, `loadNewer`, `evidencePage`.
2. <a id="source-2"></a> [View](../../internal/chatui/yourcall.go#L26) — `YourCallOptions`, `noteOwnReply`, `yourCallQuestions`, `yourCallCounts`, `setYourCall`, `actions`, `yourCallHeading`, `runYourCall`, `replyFromYourCall`; the list groups in `yourCallList` (yourcall_layout.go).
3. <a id="source-3"></a> [Page routing](../../internal/chatui/model.go#L1007) — `WindowPageMsg` goes to `evidencePage` first.
4. <a id="source-4"></a> [Host scope](../../cmd/yoloctl/chat_yourcall.go#L15) — `chatYourCall`; regressions in chat_yourcall_test.go.
5. <a id="source-5"></a> [Regressions](../../internal/chatui/yourcall_state_test.go#L1) — authors, another channel's operator, stage order, a mark naming its question (two in one thread, outside the thread, a wrong or missing reference, another channel), a question in a closed thread, list groups, the transcript chip, own receipts, Status not known, Load newer messages (one window away, no close, close then reply, empty page, interrupted and resumed), a live question.
6. <a id="source-6"></a> [Closed question in the channel](../../internal/chatui/choices.go#L129) — `choiceRows`; `loadAllNewer` and `yourCallLoadAllKey` in yourcall_state.go, the heading in yourcall_layout.go `yourCallList`; `TestRestyleYourCallAfterAGap` and `TestRestyleClosedQuestionInTheChannel` in restyle_panel_test.go.
