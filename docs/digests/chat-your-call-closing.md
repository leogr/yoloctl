# Your call: closing a question

Verification: `e1a17226ff4f92ed9f763d15d89321e6ee78cc3d` and accompanying changes (independent outcomes and verified channel operator history).

[FACT] An answer no longer removes a question. This account's confirmed
reply to it (loaded in either list, or its delivery receipt alone) moves it
to **In resolution**: a dimmed group after the open questions, whose second
row says what the person replied, with no answer buttons. Pending, rejected
and uncertain sends change nothing. [1](#source-1) [2](#source-2) [5](#source-5)

[FACT] `ParseChoiceOutcomes` returns the valid closed top-level fences in
source order. Each `choices:ack`, `choices:recorded`, `choices:done`,
`choices:dismissed` or `choices:invalid` names one exact question with an
`m:` reference. An optional second nonblank line gives a plain label.
Prose and other blocks may surround the marks, and one final question may
follow them. A message with a valid outcome does not count as an answer.
Files and images exclude both questions and outcomes. [1](#source-1)
[5](#source-5) [8](#source-8)

[FACT] A confirmed outcome closes its target in the same room and channel
incarnation when its authenticated sender is the asker, a human member, or
an account with verified operator history for that channel. The first
authorized close wins by server time and known channel order, with fence
order within one message. Shared messages establish order across overlapping
windows and history pages. An explicit scan carries its first confirmed
close across successive `AFTER` pages so a later overlap can establish
its place in the channel. The view retains its current winner when neither
publication is known to precede the other. Live and paged copies of the same
message and fence count once. A later authorized mark, including another fence in the
same message, shows **Question already closed**. [1](#source-1)
[7](#source-7) [9](#source-9) [11](#source-11) [12](#source-12)

[FACT] A recognized outcome shows its symbol and label (`✓ Recorded` for a
default Recorded) and a clipped link to the original question. Malformed or
unauthorized outcomes show literal text. A valid reference to an unloaded
question keeps an explicit jump. Top-level outcome fences have no fence
Copy action. A quoted example stays ordinary code. Whole-message Copy
retains the original Markdown. [6](#source-6)
[7](#source-7) [10](#source-10)

[FACT] **Close** sends `choices:ack` and **Dismiss as not needed** sends
`choices:dismissed`, as direct replies with the question's reference. An
existing draft and its attachments stay untouched. A confirmed own receipt
in the sending account and room can close every matching loaded question,
including outside a reply thread. The authenticated echo supplies the closer.
A witnessed close keeps the question closed while this room remains open. [1](#source-1) [2](#source-2) [5](#source-5)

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

[FACT] A closed question replaces its answer chips with `closed` plus the
winning outcome and closer once the sender is authenticated. The same
remembered close settles the transcript, Your call and history scans.
Newly verified operator history reopens affected scans for explicit
**Load newer messages**, retaining remembered answers and confirmed closes. [1](#source-1) [6](#source-6) [9](#source-9)

[FACT] Nothing about Your call is kept on this computer: the earlier local
Dismiss and its `chat/dismissed/<room>.json` files are no longer read or
written (existing files are left in place). Your call keeps only its room
and person (`chatYourCall`). A reconnect for the same room and person
keeps what this run saw; another room starts afresh, and questions loaded
under the earlier room are no requests. [2](#source-2) [4](#source-4)

## Sources

1. <a id="source-1"></a> [State](../../internal/chatui/yourcall_state.go#L1) — `messageOutcomes`, `mayClose`, `closingMark`, `questionStage`, `noteClose`, `closeMarkText`, `evidenceScan`, `loadNewer`, `evidencePage`.
2. <a id="source-2"></a> [View](../../internal/chatui/yourcall.go#L26) — `YourCallOptions`, `noteOwnReply`, `yourCallQuestions`, `yourCallCounts`, `setYourCall`, `actions`, `yourCallHeading`, `runYourCall`, `replyFromYourCall`; the list groups in `yourCallList` (yourcall_layout.go).
3. <a id="source-3"></a> [Page routing](../../internal/chatui/model.go#L1068) — `WindowPageMsg` goes to `evidencePage` first.
4. <a id="source-4"></a> [Host scope](../../cmd/yoloctl/chat_yourcall.go#L15) — `chatYourCall`; regressions in chat_yourcall_test.go.
5. <a id="source-5"></a> [Regressions](../../internal/chatui/yourcall_state_test.go#L1) — authors, another channel's operator, stage order, a mark naming its question (two in one thread, outside the thread, a wrong or missing reference, another channel), a question in a closed thread, list groups, the transcript chip, own receipts, Status not known, Load newer messages (one window away, no close, close then reply, empty page, interrupted and resumed), a live question.
6. <a id="source-6"></a> [Closed question in the channel](../../internal/chatui/choices.go#L139) — `choiceRows`; `loadAllNewer` and `yourCallLoadAllKey` in yourcall_state.go, the heading in yourcall_layout.go `yourCallList`; `TestRestyleYourCallAfterAGap` and `TestRestyleClosedQuestionInTheChannel` in restyle_panel_test.go.
7. <a id="source-7"></a> [Outcome rendering](../../internal/chatui/choice_outcomes.go#L1) — `outcomePresentations`, `outcomeLabel`, `outcomeRuns`, `outcomeLines`.

8. <a id="source-8"></a> [Outcome parser](../../internal/markdownview/choice_outcome.go#L35-L63) — `ParseChoiceOutcomes` counts recognized openers and interprets valid top-level fences.
9. <a id="source-9"></a> [Verified history](../../internal/chatui/choice_operators.go#L75-L135) — channel identity and refresh ordering; `reopenChoiceScans`.
10. <a id="source-10"></a> [Compound publication regression](../../internal/chatui/choice_outcomes_test.go#L267) — two targets, repeat, final question, command card, ordinary code, Copy and Quote.
11. <a id="source-11"></a> [Tied publication order](../../internal/chatui/yourcall_state.go#L172-L225) — overlapping page/window order and the fallback for incomparable publications.
12. <a id="source-12"></a> [Scan continuation](../../internal/chatui/yourcall_state.go#L419-L455) — the saved close precedes the next page; `TestChoiceOutcomeScanOrdersTiedClosesThroughOverlap` covers one page, split pages and disjoint scans.
