# Your call: closing a question

Verification: `a5aee59742bfa7a3c3feb49f18c61194e5f94374` and accompanying changes (choice outcomes and direct replies).

[FACT] An answer no longer removes a question. This account's confirmed
reply to it (loaded in either list, or its delivery receipt alone) moves it
to **In resolution**: a dimmed group after the open questions, whose second
row says what the person replied, with no answer buttons. Pending, rejected
and uncertain sends change nothing. [1](#source-1) [2](#source-2) [5](#source-5)

[FACT] A close mark (`markdownview.ParseChoiceOutcome`) names one question by
its `m:` reference. The final closed top-level fence is `choices:ack`,
`choices:done`, `choices:dismissed` or `choices:invalid`. Its first nonblank line
holds the reference and an optional second nonblank line supplies a plain label.
A confirmed mark anywhere in the question's channel closes it when the
authenticated account is the asker, this account, a human member, or listed
in `YourCallOptions.OperatorsEver` for that channel. Nothing fills that last list
yet. A mark is never a second answer. Messages with files or images cannot
close questions. Old `status` fences are ordinary Markdown. [1](#source-1) [5](#source-5)

[FACT] The first allowed loaded publication supplies the outcome on both rows
(server time then order in the channel). A later publication shows
**Question already closed** and never reopens the question. Overlapping live and
paged copies of one server message are one publication. The outcome row shows
the default symbol and label or the supplied label, followed by a dim, clipped
question link. The original question shows **closed**, the same symbol and
label, and the closer's name. Malformed or unauthorized outcome fences are
ordinary text, with no fence Copy. An unloaded question leaves a literal
reference link for an explicit jump. Whole-message Copy retains the original
source. [1](#source-1) [5](#source-5) [6](#source-6) [7](#source-7)

[FACT] **Close** sends `choices:ack` and **Dismiss as not needed** sends
`choices:dismissed`, as direct replies with the question's reference. An
existing draft and its attachments stay untouched. A confirmed receipt may
close the question before the authenticated echo supplies the closer. A
witnessed close keeps the question closed while this room remains open, even
when only the question is loaded again. [1](#source-1) [2](#source-2) [5](#source-5)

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

[FACT] In the channel a closed question shows `closed`, then its outcome and closer,
where its answers were (`questionClose`, by the
first allowed mark; `closed` alone when only a witnessed or scanned close is
known), and offers no answer. [1](#source-1) [6](#source-6)

[FACT] Nothing about Your call is kept on this computer: the earlier local
Dismiss and its `chat/dismissed/<room>.json` files are no longer read or
written (existing files are left in place). Your call keeps only its room
and person (`chatYourCall`). A reconnect for the same room and person
keeps what this run saw; another room starts afresh, and questions loaded
under the earlier room are no requests. [2](#source-2) [4](#source-4)

## Sources

1. <a id="source-1"></a> [State](../../internal/chatui/yourcall_state.go#L1) — `messageStatus`, `mayClose`, `closingMark`, `questionStage`, `noteClose`, `closeMarkText`, `evidenceScan`, `loadNewer`, `evidencePage`.
2. <a id="source-2"></a> [View](../../internal/chatui/yourcall.go#L26) — `YourCallOptions`, `noteOwnReply`, `yourCallQuestions`, `yourCallCounts`, `setYourCall`, `actions`, `yourCallHeading`, `runYourCall`, `replyFromYourCall`; the list groups in `yourCallList` (yourcall_layout.go).
3. <a id="source-3"></a> [Page routing](../../internal/chatui/model.go#L1041) — `WindowPageMsg` goes to `evidencePage` first.
4. <a id="source-4"></a> [Host scope](../../cmd/yoloctl/chat_yourcall.go#L15) — `chatYourCall`; regressions in chat_yourcall_test.go.
5. <a id="source-5"></a> [Regressions](../../internal/chatui/yourcall_state_test.go#L1) — authors, another channel's operator, stage order, a mark naming its question (two in one thread, outside the thread, a wrong or missing reference, another channel), a question in a closed thread, list groups, the transcript chip, own receipts, Status not known, Load newer messages (one window away, no close, close then reply, empty page, interrupted and resumed), a live question.
6. <a id="source-6"></a> [Closed question in the channel](../../internal/chatui/choices.go#L129) — `choiceRows`; `loadAllNewer` and `yourCallLoadAllKey` in yourcall_state.go, the heading in yourcall_layout.go `yourCallList`; `TestRestyleYourCallAfterAGap` and `TestRestyleClosedQuestionInTheChannel` in restyle_panel_test.go.
7. <a id="source-7"></a> [Outcome rendering](../../internal/chatui/choice_outcomes.go#L1) — `outcomePresentation`, `outcomeLabel`, `outcomeRuns`, `outcomeLines`.
