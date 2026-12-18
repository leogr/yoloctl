# Chat posts for failed Activity operations

Verification: `821761474ff95a82204d8b18228a241663788f0d` with rc.6 stack tree `fe7f05e7ab32294b66d073f86b2c4d99146f34a4` and accompanying changes.

[FACT] The controller considers an ordinary command at live finalization. A
static method list covers box and space mutations and uses. A completed
operation with a nonzero effective exit qualifies, including a refusal before
effect permission. A live recovery that preserves a failed completion qualifies
too. The completion checkpoint supplies the effective exit when present.
Successful operations, interruptions with unknown results, known receipt-ID
collisions and internal image and trigger receipts stay silent. A known failure
retained in memory during a receipt storage error can qualify. Later receipt
writes, startup recovery and viewing history create no posts. [1](#source-1)
[2](#source-2) [3](#source-3) [6](#source-6) [7](#source-7)

[FACT] The list leaves out image preparation and `chat.stream`, which the
person's chat view and `chat export` use. The caller shows the outcome, so a
nick-held refusal or other stream failure adds no Activity line to channels.
[2](#source-2) [11](#source-11) [13](#source-13)

[FACT] For a box method the publisher needs the receipt's validated target or
one distinct box among the non-global written resources. A copy can read a
source box and name only its written destination. A space method uses the room's
active channels. A box method sends only the verified target's AIRC account.
At publication AIRC selects each active channel that account can read and has
joined on at least one registered connection. An unenrolled, revoked, missing
or replaced target, or the chat server itself, yields no box post. The caller
receives the original operation result. [2](#source-2) [4](#source-4)
[10](#source-10) [12](#source-12)

[FACT] Routing reads the validated room manifest and current box declarations.
An active member needs the same name and declaration ID as the box, and the
publisher derives its AIRC account from the member ID. Declaration read failures
other than absence drop the post. The sentence uses the registered method,
optional box name, exit, recovery marker when relevant, actor and elapsed time.
A verified operator has one mention, with its account used for reserved
`all` and `here` nicknames. A trigger child names its source box without a
mention. The fixed text and typed data exclude arguments, secrets, worker
errors and command output. [2](#source-2) [4](#source-4) [8](#source-8)
[11](#source-11) [12](#source-12)

[FACT] The last 256 ordinary command finishes are held in memory. A single
background publisher takes failures in finish order and resolves the audience
outside the controller lock. After resolution it checks again for collisions,
overwrites and sufficient history back to admission for the relevant box names.
Another effect-permitted identity change to a relevant name can drop the post,
even if that change failed. The check covers live and finished creates, copies,
destroys, enrolls and revokes, with a global or unknown footprint treated
conservatively. A host space failure needs no box-name history. [1](#source-1)
[2](#source-2) [3](#source-3) [6](#source-6)

[FACT] The sender checks verified live status before sending. Box posts require
`system-local-joined-account`, which the rc.5 daemon lacks. The sender warns
once per daemon incarnation when it skips a post for a missing feature. The
rc.6 actor confirms `NO_JOINED_CHANNELS` before storing anything when there are
no eligible joins. A confirmed empty audience skips quietly. The sender attempts
each eligible post once outside the controller lock. A refusal, unavailable room
or uncertain acknowledgment ends the attempt. The
original operation and controller drain do not wait for chat. Controller
shutdown discards unprocessed finishes. Quota readings stay in their existing
views. [2](#source-2) [5](#source-5) [9](#source-9) [10](#source-10)
[14](#source-14) [15](#source-15)

## Sources

1. <a id="source-1"></a> [Admission and live finalization](../../internal/controller/server.go#L270-L302) — `admitOperation` and `ServeConn` (L1112–L1164), including publication before the Activity handoff.
2. <a id="source-2"></a> [Failure selection and queue](../../internal/controller/chat_activity.go#L24-L273) — `ChatActivityMethod`, `activityTarget`, `activityFailure`, `activityIdentityChange`, `finishChatActivity`, `publishChatActivity` and `chatActivityStillBound`.
3. <a id="source-3"></a> [Receipt status](../../internal/controller/receipts.go#L17-L65) — `receiptLimit` and `Receipt.ExitStatus`; `interrupt` (L115–L142).
4. <a id="source-4"></a> [Audience and envelope](../../cmd/yoloctl/chat_activity_post.go#L18-L118) — `resolveChatActivity`, `chatActivityMember`, `buildChatActivity`.
5. <a id="source-5"></a> [Sender](../../cmd/yoloctl/chat_system_post.go#L20-L78) — `chatSystemPoster.post`, `chatSystemControl` (a room still on its old server box gets no post).
6. <a id="source-6"></a> [Controller regressions](../../internal/controller/chat_activity_test.go#L20-L303) — known outcomes and targets, name reuse, receipt loss, finish order and exact wire selector during a blocked post, and late storage.
7. <a id="source-7"></a> [Late publication](../../internal/controller/live_receipts.go#L84-L157) — `persistExecution` and `publishExecution`.
8. <a id="source-8"></a> [Member encoding and nicknames](../../internal/managedchat/render.go#L20-L74).
9. <a id="source-9"></a> [Controller setup](../../cmd/yoloctl/controller_internal.go#L561-L563) — `StartChatActivity` before listener setup.
10. <a id="source-10"></a> [AIRC rc.6 audience selection](https://github.com/leogr/airc/blob/6382886d29d110fcdb96e27811d96ce5a5854c2c/src/server/core/system.rs#L215-L276) — `LocalTarget::All` and `LocalTarget::JoinedAccount`.
11. <a id="source-11"></a> [Producer regressions](../../cmd/yoloctl/chat_activity_post_test.go#L20) — classification, routing and shared fixtures.
12. <a id="source-12"></a> [Real pair](../../internal/chatstream/airc_system_integration_test.go#L302-L395) — `TestRealAIRCActivityTargetsLiveJoinedAccount` checks live and cold rows and the empty audience after the final PART. In the same file, `TestRealAIRCLocalSystemRecordsCarryTheirOrigin` (L123) covers general selectors and `TestRealAIRCActivityMentionOnlyInJoinedChannel` (L397) covers mentions mode.
13. <a id="source-13"></a> [Nick-held stream refusal](../../internal/controller/chat_activity_stream_refusal_test.go#L17) — `TestChatActivityNickHeldStreamRefusalIsNotPosted`.
14. <a id="source-14"></a> [rc.5 features](https://github.com/leogr/airc/blob/47afbb80c6691a9d2e5e7bdf0f18c84febf907d2/src/lib.rs#L16-L51) — `FEATURES` at the rc.5 release revision.
15. <a id="source-15"></a> [rc.6 publish contract](https://github.com/leogr/airc/blob/6382886d29d110fcdb96e27811d96ce5a5854c2c/docs/operations.md#L171-L230) — audience selection, acknowledgments and feature checks.
